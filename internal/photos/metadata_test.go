package photos

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func smallJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	check(t, jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)), nil))
	return b.Bytes()
}

// Build a TIFF parent directory and a nested photographic EXIF directory,
// optionally referencing a camera JPEG. All buffers are synthetic.
func syntheticTIFF(embedded []byte) []byte {
	b := make([]byte, 320)
	order := binary.LittleEndian
	short := func(i, n int) { order.PutUint16(b[i:], uint16(n)) }
	long := func(i, n int) { order.PutUint32(b[i:], uint32(n)) }
	entry := func(i, tag, kind, count, val int) {
		short(i, tag)
		short(i+2, kind)
		long(i+4, count)
		long(i+8, val)
	}
	copy(b, "II")
	short(2, 42)
	long(4, 8)
	short(8, 6)
	entry(10, 0x10f, 2, 6, 192)
	copy(b[192:], "Canon")
	entry(22, 0x110, 2, 9, 200)
	copy(b[200:], "Canon A2")
	entry(34, 0x112, 3, 1, 6)
	entry(46, 0x201, 4, 1, len(b))
	entry(58, 0x202, 4, 1, len(embedded))
	entry(70, 0x8769, 4, 1, 92)
	short(92, 7)
	entry(94, 0x829a, 5, 1, 212)
	long(212, 1)
	long(216, 250)
	entry(106, 0x829d, 5, 1, 220)
	long(220, 28)
	long(224, 10)
	entry(118, 0x8827, 3, 1, 320)
	entry(130, 0x9003, 2, 20, 228)
	copy(b[228:], "2025:04:06 13:02:08")
	entry(142, 0x920a, 5, 1, 248)
	long(248, 850)
	long(252, 10)
	entry(154, 0xa434, 2, 11, 256)
	copy(b[256:], "EF 85mm US")
	entry(166, 0xa431, 2, 11, 280)
	copy(b[280:], "secret-tag")
	return append(b, embedded...)
}

func withExif(t *testing.T, data []byte) []byte {
	t.Helper()
	tiff := syntheticTIFF(nil)
	block := []byte{0xff, 0xe1, 0, 0, 'E', 'x', 'i', 'f', 0, 0}
	binary.BigEndian.PutUint16(block[2:], uint16(len(tiff)+8))
	return bytes.Join([][]byte{data[:2], block, tiff, data[2:]}, nil)
}

func TestMetadataEXIF(t *testing.T) {
	root, err := directory(t.TempDir())
	check(t, err)
	relative := "图像.jpg"
	data := withExif(t, smallJPEG(t, 15, 27))
	check(t, os.WriteFile(filepath.Join(root, relative), data, 0600))
	got := inspectFile(t.Context(), root, relative)
	expected := Metadata{Captured: "2025-04-06 13:02:08", Camera: "Canon A2", Lens: "EF 85mm US", Focal: "85 mm", Aperture: "f/2.8", Shutter: "1/250 s", ISO: "320", Preview: "image"}
	if got != expected {
		t.Fatalf("EXIF fields got %+v want %+v", got, expected)
	}
	encoded, err := json.Marshal(got)
	check(t, err)
	if bytes.Contains(encoded, []byte("secret-tag")) {
		t.Fatal("private camera fields persisted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if m := inspectFile(ctx, root, relative); m.Preview == "image" {
		t.Fatal("canceled read")
	}
	plain := filepath.Join(root, "plain.jpg")
	picture(t, plain, false)
	if m := inspectFile(t.Context(), root, "plain.jpg"); m != (Metadata{Preview: "image"}) {
		t.Fatalf("missing tags invented: %+v", m)
	}
	check(t, os.WriteFile(plain, []byte("bad"), 0600))
	if m := inspectFile(t.Context(), root, "plain.jpg"); m.Preview != "invalid" {
		t.Fatal(m)
	}
}

func TestRawEmbedAndOrientation(t *testing.T) {
	db := testDB(t)
	cache := t.TempDir()
	dir, err := directory(t.TempDir())
	check(t, err)
	relative := "照片.ARW"
	source := syntheticTIFF(smallJPEG(t, 120, 60))
	file := filepath.Join(dir, relative)
	check(t, os.WriteFile(file, source, 0600))
	m := inspectFile(t.Context(), dir, relative)
	if m.Camera != "Canon A2" || m.Preview != "embedded" || m.ISO != "320" {
		t.Fatalf("%+v", m)
	}
	session, e := Scan(db, dir)
	check(t, e)
	items, e := List(db, session.ID)
	check(t, e)
	if len(items) != 1 {
		t.Fatal(items)
	}
	url := "/media/" + items[0].ID
	full := request(db, cache, "GET", url+"/full")
	if full.Code != http.StatusOK || full.Header().Get("Content-Type") != "image/jpeg" || bytes.Contains(full.Body.Bytes(), []byte("secret-tag")) {
		t.Fatal("did not isolate embedded JPEG", full.Code)
	}
	if _, e := jpeg.Decode(full.Body); e != nil {
		t.Fatal(e)
	}
	thumb := request(db, cache, "GET", url+"/thumb")
	cfg, e := jpeg.DecodeConfig(thumb.Body)
	check(t, e)
	if cfg.Width != 60 || cfg.Height != 120 {
		t.Fatalf("orientation lost %+v", cfg)
	}
	got, e := os.ReadFile(file)
	check(t, e)
	if !bytes.Equal(got, source) {
		t.Fatal("changed RAW")
	}
}

func TestEXIFPNGAndTIFFStrips(t *testing.T) {
	dir, err := directory(t.TempDir())
	check(t, err)
	var buf bytes.Buffer
	check(t, png.Encode(&buf, image.NewGray(image.Rect(0, 0, 50, 60))))
	tiff := syntheticTIFF(nil)
	chunk := append([]byte{0, 0, 0, 0, 'e', 'X', 'I', 'f'}, tiff...)
	binary.BigEndian.PutUint32(chunk, uint32(len(tiff)))
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	// Insert a standard eXIf chunk after IHDR.
	b := bytes.Join([][]byte{buf.Bytes()[:33], chunk, buf.Bytes()[33:]}, nil)
	check(t, os.WriteFile(filepath.Join(dir, "p.png"), b, 0600))
	m := inspectFile(t.Context(), dir, "p.png")
	if m.Preview != "image" || m.ISO != "320" || m.Shutter != "1/250 s" {
		t.Fatal(m)
	}

	raw := syntheticTIFF(smallJPEG(t, 30, 22))
	binary.LittleEndian.PutUint16(raw[46:], 0x0111)
	binary.LittleEndian.PutUint16(raw[58:], 0x0117)
	check(t, os.WriteFile(filepath.Join(dir, "s.dng"), raw, 0600))
	m = inspectFile(t.Context(), dir, "s.dng")
	if m.Preview != "embedded" || m.Camera != "Canon A2" {
		t.Fatal(m)
	}
}

func box(name string, payload []byte) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint32(b, uint32(len(payload)+8))
	copy(b[4:], name)
	return append(b, payload...)
}

func TestVendorRawPreviews(t *testing.T) {
	dir, err := directory(t.TempDir())
	check(t, err)
	pic := withExif(t, smallJPEG(t, 200, 102))
	raf := make([]byte, 100)
	copy(raf, "FUJIFILMCCD-RAW ")
	binary.BigEndian.PutUint32(raf[84:], uint32(len(raf)))
	binary.BigEndian.PutUint32(raf[88:], uint32(len(pic)))
	raf = append(raf, pic...)
	prvw := make([]byte, 16)
	binary.BigEndian.PutUint32(prvw[12:], uint32(len(pic)))
	uuid := []byte{0xea, 0xf4, 0x2b, 0x5e, 0x1c, 0x98, 0x4b, 0x88, 0xb9, 0xfb, 0xb7, 0xdc, 0x40, 0x6e, 0x4d, 0x16}
	uuid = append(uuid, make([]byte, 8)...)
	cr3 := append(box("ftyp", []byte("crx ")), box("uuid", append(uuid, box("PRVW", append(prvw, pic...))...))...)
	for ext, raw := range map[string][]byte{"CR3": cr3, "raf": raf, "DNG": syntheticTIFF(pic)} {
		rel := "test." + ext
		check(t, os.WriteFile(filepath.Join(dir, rel), raw, 0600))
		m := inspectFile(t.Context(), dir, rel)
		if m.Preview != "embedded" || m.Captured != "2025-04-06 13:02:08" {
			t.Errorf("%s: %+v", ext, m)
		}
		file, err := os.Open(filepath.Join(dir, rel))
		check(t, err)
		_, view := inspectRaw(t.Context(), file)
		if view != nil {
			var read bytes.Buffer
			_, err = read.ReadFrom(view)
			check(t, err)
			if !bytes.Equal(read.Bytes(), pic) {
				t.Error("JPEG should not be recoded", ext)
			}
		}
		file.Close()
		check(t, os.WriteFile(filepath.Join(dir, rel), raw[:len(raw)-2], 0600))
		if x := inspectFile(t.Context(), dir, rel); x.Preview != "none" {
			t.Fatalf("%s: truncated image accepted", ext)
		}
	}
}

func TestMissingRawPreview(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	db := testDB(t)
	data := syntheticTIFF(nil)
	check(t, os.WriteFile(filepath.Join(dir, "no-preview.cr2"), data, 0600))
	session, err := Scan(db, dir)
	check(t, err)
	items, err := List(db, session.ID)
	check(t, err)
	if len(items) != 1 || items[0].Preview != "none" || items[0].Camera != "Canon A2" {
		t.Fatal(items)
	}
	res := request(db, cache, "GET", "/media/"+items[0].ID+"/full")
	if res.Code != http.StatusUnsupportedMediaType || bytes.Contains(res.Body.Bytes(), data) {
		t.Fatal("exposed a RAW without a JPEG", res.Code)
	}
}
