package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"photo.local/notes/internal/catalog"
)

// Fixtures are generated in memory. No native dialogs, personal folders or
// existing workspace are involved in these desktop service tests.
func clipSample(t *testing.T, asJPEG bool) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 96, 142))
	for y := range img.Rect.Dy() {
		for x := range img.Rect.Dx() {
			img.SetRGBA(x, y, color.RGBA{uint8(x), uint8(y), 123, 255})
		}
	}
	var b bytes.Buffer
	var err error
	if asJPEG {
		err = jpeg.Encode(&b, img, nil)
	} else {
		err = png.Encode(&b, img)
	}
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

func assertMediaHTTP(t *testing.T, s *Studio, key string, expected int) []byte {
	t.Helper()
	w := httptest.NewRecorder()
	s.assets(http.NotFoundHandler()).ServeHTTP(w, httptest.NewRequest("GET", "/covers/"+key, nil))
	if w.Code != expected {
		t.Fatalf("preview %s: got HTTP %d, want %d", key, w.Code, expected)
	}
	if expected == http.StatusOK {
		if _, err := jpeg.Decode(bytes.NewReader(w.Body.Bytes())); err != nil {
			t.Fatal("unreadable local preview", err)
		}
	}
	return w.Body.Bytes()
}

func TestMediaDraftCancellation(t *testing.T) {
	s, err := openStudio(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	for _, bad := range []string{"", "***", base64.StdEncoding.EncodeToString([]byte("no image"))} {
		if key, err := s.PasteImage(bad); err == nil || key != "" {
			t.Fatalf("invalid clipboard data produced key %q, err %v", key, err)
		}
	}
	before, err := s.Records()
	if err != nil {
		t.Fatal(err)
	}
	key, err := s.PasteImage(clipSample(t, false))
	if err != nil {
		t.Fatal(err)
	}
	assertMediaHTTP(t, s, key, http.StatusOK)
	if _, err = s.Save(catalog.Record{Type: "作品", Author: "作者", Images: []string{key}}); err == nil {
		t.Fatal("accepted a draft with a missing title")
	}
	if _, err := os.Stat(filepath.Join(s.data, "covers", key)); !os.IsNotExist(err) {
		t.Fatalf("failed record creation published a preview: %v", err)
	}
	assertMediaHTTP(t, s, key, http.StatusOK)
	if err := s.DiscardImages([]string{key}); err != nil {
		t.Fatal(err)
	}
	assertMediaHTTP(t, s, key, http.StatusNotFound)
	if _, err := s.Save(catalog.Record{Type: "作品", Author: "作者", Title: "草稿已取消", Images: []string{key}}); err == nil {
		t.Fatal("discarded previews cannot be referenced by new records")
	}
	after, err := s.Records()
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("cancel or failed paste mutated the catalogue", err)
	}
}

func TestGalleryAndBoardBackup(t *testing.T) {
	tmp := t.TempDir()
	s, err := openStudio(filepath.Join(tmp, "图库"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	keys := make([]string, 0, 2)
	previews := map[string][]byte{}
	for _, jpegInput := range []bool{false, true} {
		key, err := s.PasteImage(clipSample(t, jpegInput))
		if err != nil {
			t.Fatal(err)
		}
		previews[key] = assertMediaHTTP(t, s, key, http.StatusOK)
		keys = append(keys, key)
	}
	if len(previews) != 2 {
		t.Fatal("independent local images need distinct keys")
	}
	work, err := s.Save(catalog.Record{Type: "作品", Author: "示例作者", Title: "双图对照", Images: keys})
	if err != nil || work.Cover != keys[0] || !slices.Equal(work.Images, keys) {
		t.Fatal("gallery save", work, err)
	}
	for _, key := range keys {
		if _, err := os.Stat(filepath.Join(s.stage, key)); !os.IsNotExist(err) {
			t.Fatalf("committed preview left in staging: %s %v", key, err)
		}
	}
	// A later cancellation carrying stale UI state must never remove committed files.
	if err := s.DiscardImages(keys); err != nil {
		t.Fatal(err)
	}
	if err := s.DiscardImages([]string{"../covers/" + keys[0]}); err == nil {
		t.Fatal("cancellation accepted a path outside staging")
	}
	slices.Reverse(keys)
	work.Images = keys
	work, err = s.Save(work)
	if err != nil || work.Cover != keys[0] || !slices.Equal(work.Images, keys) {
		t.Fatal("gallery reorder", work, err)
	}
	second, err := s.Save(catalog.Record{Type: "作品", Author: "示例作者", Title: "另一组"})
	if err != nil {
		t.Fatal(err)
	}
	board, err := s.SaveBoard(catalog.Board{Name: "测试收藏夹", Entries: []string{work.ID, second.ID}})
	if err != nil {
		t.Fatal(err)
	}
	// An unfinished third preview must not be copied into the backup.
	draft, err := s.PasteImage(clipSample(t, false))
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(tmp, "收藏与预览.zip")
	if _, err := s.snapshot(name); err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(name)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != 3 {
		t.Fatalf("expected the database and two previews, got %d files", len(z.File))
	}
	if _, err := fs.Stat(&z.Reader, "covers/"+draft); !os.IsNotExist(err) {
		t.Fatalf("draft present in snapshot: %v", err)
	}
	dest := filepath.Join(tmp, "副本")
	if err := os.MkdirAll(filepath.Join(dest, "covers"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, member := range []string{"studio.sqlite", "covers/" + keys[0], "covers/" + keys[1]} {
		data, err := fs.ReadFile(&z.Reader, member)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dest, member), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	restored, err := openStudio(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.db.Close()
	got, err := restored.Records()
	if err != nil || len(got) < 2 || !reflect.DeepEqual(got[:2], []catalog.Record{second, work}) {
		t.Fatal("catalogue or gallery ordering changed after restore", err)
	}
	groups, err := catalog.Boards(restored.db)
	if err != nil || !reflect.DeepEqual(groups, []catalog.Board{board}) {
		t.Fatal("board entries changed", groups, err)
	}
	for key, expected := range previews {
		for _, studio := range []*Studio{s, restored} {
			if !bytes.Equal(assertMediaHTTP(t, studio, key, http.StatusOK), expected) {
				t.Fatalf("preview changed: %s", key)
			}
		}
	}
}
