package main

import (
	"archive/zip"
	"crypto/rand"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"photo.local/notes/internal/catalog"
	"photo.local/notes/internal/photos"
)

func restoreStudio(t *testing.T, dir string) *Studio {
	t.Helper()
	s, e := openStudio(dir)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.restore.cleanup(); s.db.Close() })
	return s
}

func TestRestoreNextLaunch(t *testing.T) {
	tmp := t.TempDir()
	original := restoreStudio(t, filepath.Join(tmp, "备份来源 #1"))
	root := filepath.Join(tmp, "本机 工作区 #2")
	local := restoreStudio(t, root)
	if path, e := activeWorkspace(root); e != nil || path != root {
		t.Fatal(path, e)
	}
	shoot := filepath.Join(tmp, "场次")
	if e := os.Mkdir(shoot, 0700); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(shoot, "画面.jpg")
	img, e := os.Create(file)
	if e != nil {
		t.Fatal(e)
	}
	if e = jpeg.Encode(img, image.NewRGBA(image.Rect(0, 0, 10, 20)), nil); e != nil {
		t.Fatal(e)
	}
	img.Close()
	sess, e := photos.Scan(original.db, shoot)
	if e != nil {
		t.Fatal(e)
	}
	items, e := original.Photos(sess.ID)
	if e != nil || len(items) != 1 {
		t.Fatal(items, e)
	}
	if e = original.SetPick(items[0].ID, "入选", "人物刚好回头"); e != nil {
		t.Fatal(e)
	}
	keys := []string{rand.Text() + ".jpg", rand.Text() + ".jpg"}
	for _, key := range keys {
		if e = photos.MakeThumb(file, filepath.Join(original.data, "covers", key)); e != nil {
			t.Fatal(e)
		}
	}
	r, e := original.Save(catalog.Record{Type: "作品", Title: "街头", Author: "甲", Cover: keys[0], Images: keys})
	if e != nil {
		t.Fatal(e)
	}
	_, e = catalog.SaveBoard(original.db, catalog.Board{Name: "灵感", Entries: []string{r.ID}})
	if e != nil {
		t.Fatal(e)
	}
	if e = original.SetReference(sess.ID, r.ID); e != nil {
		t.Fatal(e)
	}
	imported, e := original.snapshot(filepath.Join(tmp, "原始备份.zip"))
	if e != nil {
		t.Fatal(e)
	}
	initial, e := local.Records()
	if e != nil {
		t.Fatal(e)
	}
	p, e := local.prepareRestore(imported)
	if e != nil {
		t.Fatal(e)
	}
	if p.Covers != 2 || p.Records != len(initial)+1 || p.Photos != 1 || p.Sessions != 1 || p.Boards != 1 {
		t.Fatal(p)
	}
	first := local.restore.preview
	local.CancelRestore(p.Token)
	if _, e = os.Stat(first); !os.IsNotExist(e) {
		t.Fatal("canceled preview still exists", e)
	}
	if _, e = local.ConfirmRestore(p.Token); e == nil {
		t.Fatal("accepted canceled preview")
	}
	next, e := local.prepareRestore(imported)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = local.ConfirmRestore(p.Token); e == nil {
		t.Fatal("accepted stale token")
	}
	if e = os.Remove(imported); e != nil {
		t.Fatal(e)
	}
	// Use the validated preview even if the source ZIP was moved.
	backup, e := local.ConfirmRestore(next.Token)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(backup); e != nil {
		t.Fatal(e)
	}
	if _, e = local.ConfirmRestore(next.Token); e == nil {
		t.Fatal("token could be reused")
	}
	if rows, e := local.Records(); e != nil || len(rows) != len(initial) {
		t.Fatal("running instance was changed")
	}
	local.restore.cleanup()
	dir, e := activeWorkspace(root)
	if e != nil || dir == root {
		t.Fatal(dir, e)
	}
	restored := restoreStudio(t, dir)
	restored.restore.root = root
	ref, e := restored.GetReference(sess.ID)
	if e != nil || ref == nil || ref.Cover != keys[0] || len(ref.Images) != 2 {
		t.Fatal(ref, e)
	}
	sessions, e := restored.Sessions()
	if e != nil || len(sessions) != 1 || !sessions[0].Offline {
		t.Fatal("backup silently accessed the original folder", sessions, e)
	}
	picks, e := restored.Photos(sess.ID)
	if e != nil || len(picks) != 1 || picks[0].Reason != "人物刚好回头" {
		t.Fatal(picks, e)
	}
	if _, e = photos.Rescan(restored.db, sess.ID); e == nil {
		t.Fatal("restored folder location bypassed confirmation")
	}
	if _, e = photos.Relocate(restored.db, sess.ID, shoot); e != nil {
		t.Fatal("restore and relink", e)
	}
	if items, e = restored.Photos(sess.ID); e != nil || len(items) != 1 || items[0].Mark != "入选" || items[0].ID != picks[0].ID {
		t.Fatal("relink lost the restored decision", e)
	}
	for _, key := range keys {
		if _, e = os.Stat(filepath.Join(dir, "covers", key)); e != nil {
			t.Fatal(e)
		}
	}
	again, e := restored.prepareRestore(backup)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = restored.ConfirmRestore(again.Token); e != nil {
		t.Fatal(e)
	}
	path, e := activeWorkspace(root)
	if e != nil || path == dir {
		t.Fatal("rollback failed", e)
	}
	if rows, e := restoreStudio(t, path).Records(); e != nil || len(rows) != len(initial) {
		t.Fatal("wrong backup", rows, e)
	}
}

func TestLegacyRestoreAndFailedSnapshot(t *testing.T) {
	tmp := t.TempDir()
	live := restoreStudio(t, filepath.Join(tmp, "live"))
	before := restoreStudio(t, filepath.Join(tmp, "legacy"))
	if _, e := before.db.Exec("DROP TABLE boards; DROP TABLE photo_anchors; DROP TABLE photo_unlinked"); e != nil {
		t.Fatal(e)
	}
	backup, e := before.snapshot(filepath.Join(tmp, "legacy.zip"))
	if e != nil {
		t.Fatal(e)
	}
	preview, e := live.prepareRestore(backup)
	if e != nil {
		t.Fatal(e)
	}
	if preview.Boards != 0 || preview.Records == 0 {
		t.Fatal(preview)
	}
	if e = live.db.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e = live.ConfirmRestore(preview.Token); e == nil {
		t.Fatal("switched without rollback archive")
	}
	if dir, e := activeWorkspace(live.data); e != nil || dir != live.data {
		t.Fatal("active workspace changed", dir, e)
	}
}

func TestInvalidRestoreIsolated(t *testing.T) {
	root := t.TempDir()
	src := restoreStudio(t, filepath.Join(root, "src"))
	live := restoreStudio(t, filepath.Join(root, "live"))
	badKey := rand.Text() + ".jpg"
	for _, name := range []string{"../outside", "/absolute", "covers/../bad", "covers/bad.png", "covers/" + badKey, "studio.sqlite"} {
		path := filepath.Join(root, rand.Text()+".zip")
		out, e := os.Create(path)
		if e != nil {
			t.Fatal(e)
		}
		z := zip.NewWriter(out)
		for _, part := range []string{"studio.sqlite", name} {
			w, e := z.Create(part)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = w.Write([]byte("wrong data")); e != nil {
				t.Fatal(e)
			}
		}
		if e = z.Close(); e != nil {
			t.Fatal(e)
		}
		out.Close()
		if _, e = live.prepareRestore(path); e == nil {
			t.Fatal("bad backup accepted", name)
		}
	}
	if _, e := os.Stat(filepath.Join(live.data, "outside")); !os.IsNotExist(e) {
		t.Fatal("file escaped workspace")
	}
	if _, e := src.db.Exec("CREATE VIEW unexpected AS SELECT 1"); e != nil {
		t.Fatal(e)
	}
	altered, e := src.snapshot(filepath.Join(root, "altered.zip"))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = live.prepareRestore(altered); e == nil {
		t.Fatal("unexpected view accepted")
	}
	if dir, e := activeWorkspace(live.data); e != nil || dir != live.data {
		t.Fatal("failed restore changed active workspace", e)
	}
	if e = os.WriteFile(filepath.Join(live.data, activePointer), []byte("../src"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = activeWorkspace(live.data); e == nil {
		t.Fatal("followed pointer outside root")
	}
}
