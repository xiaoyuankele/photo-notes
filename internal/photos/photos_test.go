package photos

import (
	"bytes"
	"database/sql"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	check(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	check(t, Init(db))
	check(t, Init(db))
	return db
}

func picture(t *testing.T, path string, asPNG bool) []byte {
	t.Helper()
	check(t, os.MkdirAll(filepath.Dir(path), 0700))
	buf := new(bytes.Buffer)
	img := image.NewGray(image.Rect(0, 0, 1200, 600))
	if asPNG {
		check(t, png.Encode(buf, img))
	} else {
		check(t, jpeg.Encode(buf, img, nil))
	}
	check(t, os.WriteFile(path, buf.Bytes(), 0600))
	return buf.Bytes()
}

func TestIndexRetainsPicksAndHistory(t *testing.T) {
	db := testDB(t)
	base := t.TempDir()
	dir := filepath.Join(base, "场次 一")
	first := filepath.Join(dir, "a", "同名.JpG")
	second := filepath.Join(dir, "b", "同名.JpG")
	picture(t, first, false)
	picture(t, second, false)
	picture(t, filepath.Join(dir, "1.JPEG"), false)
	picture(t, filepath.Join(dir, "c.PNG"), true)
	check(t, os.WriteFile(filepath.Join(dir, "1.xmp"), []byte("keep"), 0600))
	s, err := Scan(db, dir)
	check(t, err)
	items, err := List(db, s.ID)
	check(t, err)
	if s.Count != 4 || len(items) != 4 || s.Name != "场次 一" || s.Offline ||
		items[1].Path != "a/同名.JpG" || items[2].Path != "b/同名.JpG" ||
		items[1].ID == items[2].ID || items[1].Mark != "未选" {
		t.Fatalf("unexpected index %+v, %+v", s, items)
	}
	id := items[1].ID
	for _, mark := range []string{"备选", "暂缓", "未选", "入选"} {
		check(t, SetPick(db, id, mark, "眼神自然"))
	}
	if SetPick(db, id, "删除", "") == nil || SetPick(db, "unknown", "入选", "") == nil {
		t.Fatal("invalid pick accepted")
	}
	check(t, os.Remove(first))
	s2, err := Scan(db, dir)
	check(t, err)
	if s != s2 {
		t.Fatalf("history changed on rescan: %+v", s2)
	}
	check(t, os.Rename(dir, filepath.Join(base, "移走")))
	if _, err := Scan(db, dir); err == nil {
		t.Fatal("missing directory should report an error")
	}
	sessions, err := Sessions(db)
	check(t, err)
	if len(sessions) != 1 || !sessions[0].Offline || sessions[0].Count != 4 {
		t.Fatalf("lost offline session: %+v", sessions)
	}
	items, err = List(db, s.ID)
	check(t, err)
	if items[1].ID != id || items[1].Mark != "入选" || items[1].Reason != "眼神自然" || items[2].Mark != "未选" {
		t.Fatalf("lost pick or applied to wrong file: %+v", items)
	}
}

func request(db *sql.DB, cache, method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	Serve(db, cache, w, httptest.NewRequest(method, path, nil))
	return w
}

func TestMedia(t *testing.T) {
	db := testDB(t)
	dir, cache := t.TempDir(), t.TempDir()
	path := filepath.Join(dir, "一.png")
	original := picture(t, path, true)
	s, err := Scan(db, dir)
	check(t, err)
	items, err := List(db, s.ID)
	check(t, err)
	id := items[0].ID
	url := "/media/" + id
	for _, invalid := range []string{"/media/../full", "/media/%2e%2e/full", "/media/00000000000000000000000000000000/full",
		url + "/other", url + "/thumb/..", url + "%2ffull", "/image/" + id + "/full"} {
		if w := request(db, cache, "GET", invalid); w.Code != 404 {
			t.Errorf("accepted %s: %d", invalid, w.Code)
		}
	}
	if w := request(db, cache, "POST", url+"/full"); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST returned %d", w.Code)
	}
	if w := request(db, cache, "GET", url+"/full"); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), original) || w.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("full preview changed or unreadable: %d", w.Code)
	}
	var group sync.WaitGroup
	for range 10 {
		group.Go(func() {
			w := request(db, cache, "GET", url+"/thumb")
			cfg, err := jpeg.DecodeConfig(w.Body)
			if w.Code != 200 || err != nil || cfg.Width != 700 || cfg.Height != 350 {
				t.Errorf("thumbnail: %d %+v %v", w.Code, cfg, err)
			}
		})
	}
	group.Wait()
	files, err := os.ReadDir(cache)
	check(t, err)
	if len(files) != 1 {
		t.Fatalf("expected one cached file, got %d", len(files))
	}
	actual, err := os.ReadFile(path)
	check(t, err)
	if !bytes.Equal(actual, original) {
		t.Fatal("original changed")
	}
	check(t, os.Remove(path))
	if w := request(db, cache, "GET", url+"/full"); w.Code != 404 {
		t.Fatal("missing original is still served")
	}
	if w := request(db, cache, "GET", url+"/thumb"); w.Code != 200 {
		t.Fatal("cached thumbnail unavailable when source missing")
	}
}

func TestThumbnailOrientationAndExclusiveWrite(t *testing.T) {
	src, dest := filepath.Join(t.TempDir(), "相机.jpg"), filepath.Join(t.TempDir(), "cover.jpg")
	data := picture(t, src, false)
	// APP1 with a single little-endian EXIF Orientation tag set to 6.
	exif := []byte{0xff, 0xe1, 0, 34, 'E', 'x', 'i', 'f', 0, 0, 'I', 'I', 42, 0, 8, 0, 0, 0,
		1, 0, 0x12, 1, 3, 0, 1, 0, 0, 0, 6, 0, 0, 0, 0, 0, 0, 0}
	data = bytes.Join([][]byte{data[:2], exif, data[2:]}, nil)
	check(t, os.WriteFile(src, data, 0600))
	check(t, MakeThumb(src, dest))
	preview, err := os.ReadFile(dest)
	check(t, err)
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(preview))
	check(t, err)
	if cfg.Width != 350 || cfg.Height != 700 {
		t.Fatalf("wrong orientation: %+v", cfg)
	}
	for _, existing := range []string{src, dest} {
		if err := MakeThumb(src, existing); !errors.Is(err, fs.ErrExist) {
			t.Fatalf("expected exclusive creation error, got %v", err)
		}
	}
	got, err := os.ReadFile(src)
	check(t, err)
	if !bytes.Equal(got, data) {
		t.Fatal("original was modified")
	}
	bad := filepath.Join(t.TempDir(), "bad.jpg")
	check(t, os.WriteFile(bad, []byte("no image"), 0600))
	if err := MakeThumb(bad, bad+".thumb"); err == nil {
		t.Fatal("accepted corrupt photo")
	}
}

func TestRescanRefreshesPreviewAndArchivesPriorPick(t *testing.T) {
	db := testDB(t)
	dir, cache := t.TempDir(), t.TempDir()
	path := filepath.Join(dir, "photo.png")
	picture(t, path, true)
	s, err := Scan(db, dir)
	check(t, err)
	items, err := List(db, s.ID)
	check(t, err)
	id := items[0].ID
	check(t, SetPick(db, id, "备选", "窗口侧光"))
	url := "/media/" + id + "/thumb"
	w := request(db, cache, "GET", url)
	if w.Code != 200 {
		t.Fatalf("initial thumbnail failed: %d", w.Code)
	}
	buf := new(bytes.Buffer)
	check(t, png.Encode(buf, image.NewGray(image.Rect(0, 0, 22, 33))))
	check(t, os.WriteFile(path, buf.Bytes(), 0600))
	_, err = Scan(db, dir)
	check(t, err)
	items, err = List(db, s.ID)
	check(t, err)
	if len(items) != 1 || items[0].Bytes != int64(buf.Len()) || items[0].ID != id ||
		items[0].Mark != "未选" || items[0].Reason != "" || !items[0].Changed ||
		items[0].PreviousMark != "备选" || items[0].PreviousReason != "窗口侧光" {
		t.Fatalf("unexpected result after rescan: %+v", items)
	}
	r := httptest.NewRequest("GET", url, nil)
	r.Header.Set("If-None-Match", w.Header().Get("ETag"))
	next := httptest.NewRecorder()
	Serve(db, cache, next, r)
	cfg, err := jpeg.DecodeConfig(next.Body)
	check(t, err)
	if next.Code != 200 || cfg.Width != 22 || cfg.Height != 33 {
		t.Fatalf("stale or upscaled preview: %d %+v", next.Code, cfg)
	}
}

func TestPickReview(t *testing.T) {
	db := testDB(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "a.png")
	// Uncompressed PNGs let us change pixels while holding file size fixed.
	img := image.NewGray(image.Rect(0, 0, 48, 48))
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	write := func(value byte) {
		t.Helper()
		for i := range img.Pix {
			img.Pix[i] = value
		}
		buf := new(bytes.Buffer)
		check(t, encoder.Encode(buf, img))
		check(t, os.WriteFile(path, buf.Bytes(), 0600))
	}
	write(0)
	scan := func() Item {
		t.Helper()
		s, err := Scan(db, dir)
		check(t, err)
		items, err := List(db, s.ID)
		check(t, err)
		if len(items) != 1 {
			t.Fatalf("unexpected count: %+v", items)
		}
		return items[0]
	}
	first := scan()
	id := first.ID
	check(t, SetPick(db, id, "入选", "眼神自然"))
	stamp := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	check(t, os.Chtimes(path, stamp, stamp))
	if item := scan(); item.Changed || item.Mark != "入选" || item.Reason != "眼神自然" {
		t.Fatalf("a timestamp-only change should not block an identical photo: %+v", item)
	}
	write(255)
	check(t, os.Chtimes(path, stamp.Add(time.Hour), stamp.Add(time.Hour)))
	for range 2 {
		item := scan()
		if item.Bytes != first.Bytes || !item.Changed || item.Mark != "未选" || item.PreviousMark != "入选" || item.PreviousReason != "眼神自然" {
			t.Fatalf("lost conflict after replacement or repeat scan: %+v", item)
		}
	}
	check(t, SetPick(db, id, "未选", "只有理由"))
	if item := scan(); item.Changed || item.PreviousMark != "入选" || item.Reason != "只有理由" {
		t.Fatalf("review did not retain both decisions: %+v", item)
	}
	write(0)
	if item := scan(); !item.Changed || item.PreviousReason != "只有理由" || item.Reason != "" {
		t.Fatalf("lost reason-only pick: %+v", item)
	}
	var n int
	check(t, db.QueryRow("SELECT COUNT(*) FROM photo_pick_history WHERE item_id=? AND mark='入选'", id).Scan(&n))
	if n != 1 {
		t.Fatal("prior pick discarded or duplicated")
	}
}

func TestExistingDatabaseAndOfflinePick(t *testing.T) {
	db := testDB(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "a.png")
	data := picture(t, path, true)
	s, err := Scan(db, dir)
	check(t, err)
	items, err := List(db, s.ID)
	check(t, err)
	id := items[0].ID
	// Reproduce the old schema with a pick but no stored digest or history.
	_, err = db.Exec(`DROP TABLE photo_pick_hashes; DROP TABLE photo_pick_history;
		UPDATE photo_items SET mark='暂缓', reason='旧记录'`)
	check(t, err)
	check(t, Init(db))
	_, err = Scan(db, dir)
	check(t, err)
	items, err = List(db, s.ID)
	check(t, err)
	if items[0].Changed || items[0].Mark != "暂缓" {
		t.Fatal("migration modified an old pick")
	}
	stamp := time.Unix(1_600_000_000, 0)
	check(t, os.Chtimes(path, stamp, stamp))
	_, err = Scan(db, dir)
	check(t, err)
	items, err = List(db, s.ID)
	check(t, err)
	if !items[0].Changed || items[0].PreviousReason != "旧记录" {
		t.Fatal("unverifiable legacy pick silently transferred")
	}
	check(t, os.Remove(path))
	check(t, SetPick(db, id, "备选", "离线"))
	check(t, os.WriteFile(path, data, 0600))
	_, err = Scan(db, dir)
	check(t, err)
	items, err = List(db, s.ID)
	check(t, err)
	if !items[0].Changed || items[0].PreviousReason != "离线" {
		t.Fatal("missing offline decision")
	}
}

func TestSkipLinksAndRecheckOnOpen(t *testing.T) {
	db := testDB(t)
	dir, outside := t.TempDir(), t.TempDir()
	picture(t, filepath.Join(outside, "a.jpg"), false)
	link := filepath.Join(dir, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("cannot create a symlink on this machine: %v", err)
	}
	sub := filepath.Join(dir, "sub")
	picture(t, filepath.Join(sub, "a.jpg"), false)
	s, err := Scan(db, dir)
	check(t, err)
	if s.Count != 1 {
		t.Fatal("followed directory link")
	}
	items, err := List(db, s.ID)
	check(t, err)
	check(t, os.Rename(sub, filepath.Join(dir, "renamed")))
	check(t, os.Symlink(outside, sub))
	for _, kind := range []string{"full", "thumb"} {
		if w := request(db, t.TempDir(), "GET", "/media/"+items[0].ID+"/"+kind); w.Code != 404 {
			t.Fatalf("followed link to external file for %s", kind)
		}
	}
}
