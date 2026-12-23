package main

import (
	"archive/zip"
	"crypto/rand"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"photo.local/notes/internal/photos"
)

func TestWorkspaceBackupAndRestore(t *testing.T) {
	tmp := t.TempDir()
	source := filepath.Join(tmp, "样片")
	dir := filepath.Join(tmp, "工作区")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(source, "大理.png")
	f, err := os.Create(input)
	if err != nil {
		t.Fatal(err)
	}
	sample := image.NewRGBA(image.Rect(0, 0, 52, 76))
	sample.Set(0, 0, color.White)
	if err = png.Encode(f, sample); err != nil {
		t.Fatal(err)
	}
	f.Close()
	s, err := openStudio(dir)
	if err != nil {
		t.Fatal(err)
	}
	initial, err := s.Records()
	if err != nil || len(initial) < 1 {
		t.Fatal("Missing seed", err)
	}
	r := initial[0]
	r.Why = "人物与环境"
	r.Cover = rand.Text() + ".jpg"
	if err := photos.MakeThumb(input, filepath.Join(dir, "covers", r.Cover)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(r); err != nil {
		t.Fatal(err)
	}
	sess, err := photos.Scan(s.db, source)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetReference(sess.ID, r.ID); err != nil {
		t.Fatal(err)
	}
	items, err := s.Photos(sess.ID)
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	if err := s.SetPick(items[0].ID, "入选", "原片保留"); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(tmp, "测试.zip")
	if _, err = s.snapshot(name); err != nil {
		t.Fatal(err)
	}
	if _, err = s.snapshot(name); err == nil {
		t.Fatal("overwrote backup")
	}
	if err = s.db.Close(); err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(name)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != 2 {
		t.Fatal("unexpected files in backup", z.File)
	}
	dest := filepath.Join(tmp, "恢复")
	for _, file := range z.File {
		if file.Name != "studio.sqlite" && file.Name != "covers/"+r.Cover {
			t.Fatal(file.Name)
		}
		path := filepath.Join(dest, file.Name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		in, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(in)
		in.Close()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	restored, err := openStudio(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.db.Close()
	ref, err := restored.GetReference(sess.ID)
	if err != nil || ref == nil || ref.Why != r.Why || ref.Cover != r.Cover {
		t.Fatal(ref, err)
	}
	picks, err := restored.Photos(sess.ID)
	if err != nil || len(picks) != 1 || picks[0].Mark != "入选" || picks[0].Reason != "原片保留" {
		t.Fatal(picks, err)
	}
	for _, link := range []string{"/covers/" + r.Cover, "/media/" + picks[0].ID + "/thumb", "/media/" + picks[0].ID + "/full"} {
		resp := httptest.NewRecorder()
		restored.assets(http.NotFoundHandler()).ServeHTTP(resp, httptest.NewRequest("GET", link, nil))
		if resp.Code != 200 || resp.Body.Len() == 0 {
			t.Fatal(link, resp.Code)
		}
	}
	if err := restored.SetReference(sess.ID, ""); err != nil {
		t.Fatal(err)
	}
	if ref, err = restored.GetReference(sess.ID); err != nil || ref != nil {
		t.Fatal(ref, err)
	}
}

func TestUpgradeArchiveOnlyOnce(t *testing.T) {
	dir := t.TempDir()
	s, err := openStudio(dir)
	if err != nil {
		t.Fatal(err)
	}
	original, err := s.Records()
	if err != nil {
		t.Fatal(err)
	}
	original[0].Why = "保留旧版实际选择"
	if _, err = s.Save(original[0]); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("DROP TABLE boards; DROP TABLE photo_anchors; DROP TABLE photo_unlinked"); err != nil {
		t.Fatal(err)
	}
	s.db.Close()
	for range 2 {
		current, err := openStudio(dir)
		if err != nil {
			t.Fatal(err)
		}
		files, err := filepath.Glob(filepath.Join(dir, "升级前-0.2-*.zip"))
		if err != nil || len(files) != 1 {
			t.Fatal(files, err)
		}
		rows, err := current.Records()
		if err != nil || rows[0].Why != original[0].Why {
			t.Fatal(err)
		}
		stats, err := current.prepareRestore(files[0])
		if err != nil || stats.Records != len(rows) {
			t.Fatal(err)
		}
		current.CancelRestore(stats.Token)
		current.db.Close()
	}
}

func TestPhotoNotesWorkspaceSelection(t *testing.T) {
	base := t.TempDir()
	old := filepath.Join(base, "DarkroomNotes")
	fresh := filepath.Join(base, "PhotoNotes")
	assertHome := func(want string) {
		t.Helper()
		got, err := workspaceHome(base)
		if err != nil || got != want {
			t.Fatalf("workspace = %q, want %q, err = %v", got, want, err)
		}
	}
	assertHome(fresh)
	if err := os.MkdirAll(old, 0700); err != nil {
		t.Fatal(err)
	}
	assertHome(fresh)
	if err := os.WriteFile(filepath.Join(old, activePointer), []byte("workspace-123"), 0600); err != nil {
		t.Fatal(err)
	}
	assertHome(old)
	if err := os.Remove(filepath.Join(old, activePointer)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "studio.sqlite"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	assertHome(old)
	if err := os.MkdirAll(fresh, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fresh, "studio.sqlite"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	assertHome(fresh)
	t.Setenv("DARKROOM_HOME", old)
	t.Setenv("PHOTO_NOTES_HOME", fresh)
	if path, err := dataDir(); err != nil || path != fresh {
		t.Fatal(path, err)
	}
}
