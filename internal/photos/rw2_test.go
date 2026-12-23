package photos

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func rw2Tag(b []byte, pos, id, kind, count, value int) {
	le := binary.LittleEndian
	le.PutUint16(b[pos:], uint16(id))
	le.PutUint16(b[pos+2:], uint16(kind))
	le.PutUint32(b[pos+4:], uint32(count))
	le.PutUint32(b[pos+8:], uint32(value))
}

// Camera-independent fixture. A wrong thumbnail or a scan for SOI would
// expose the decoy JPEG instead of the declared JpgFromRaw.
func rw2Fixture(t *testing.T, pic []byte) []byte {
	t.Helper()
	b := make([]byte, 1536)
	order := binary.LittleEndian
	copy(b, "IIU\x00")
	order.PutUint32(b[4:], 24)
	order.PutUint16(b[24:], 7)
	rw2Tag(b, 26, 0x0017, 3, 1, 640)
	rw2Tag(b, 38, 0x002e, 7, len(pic), len(b))
	rw2Tag(b, 50, 0x010f, 2, 10, 256)
	rw2Tag(b, 62, 0x0110, 2, 6, 275)
	rw2Tag(b, 74, 0x0112, 3, 1, 6)
	rw2Tag(b, 86, 0x8769, 4, 1, 128)
	rw2Tag(b, 98, 0x8825, 4, 1, 400)
	copy(b[256:], "Panasonic")
	copy(b[275:], "DC-S5")
	order.PutUint16(b[128:], 5)
	rw2Tag(b, 130, 0x829a, 5, 1, 288)
	rw2Tag(b, 142, 0x829d, 5, 1, 296)
	rw2Tag(b, 154, 0x9003, 2, 20, 320)
	rw2Tag(b, 166, 0x920a, 5, 1, 304)
	rw2Tag(b, 178, 0xa431, 2, 16, 365)
	copy(b[365:], "private-serial")
	copy(b[400:], "private-location")
	for i, n := range []uint32{1, 125, 18, 10, 500, 10} {
		order.PutUint32(b[288+i*4:], n)
	}
	copy(b[320:], "2025:06:12 11:22:33")
	copy(b[512:], smallJPEG(t, 10, 5))
	return append(b, pic...)
}

func TestRW2PreviewAndParameters(t *testing.T) {
	dir, e := directory(t.TempDir())
	check(t, e)
	name := "相机.RW2"
	pic := smallJPEG(t, 120, 60)
	src := rw2Fixture(t, pic)
	path := filepath.Join(dir, name)
	check(t, os.WriteFile(path, src, 0600))
	got := inspectFile(t.Context(), dir, name)
	want := Metadata{RW2Version: rw2Version, Camera: "Panasonic DC-S5", ISO: "640", Focal: "50 mm", Aperture: "f/1.8", Shutter: "1/125 s", Captured: "2025-06-12 11:22:33", Preview: "embedded"}
	if got != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
	db, cache := testDB(t), t.TempDir()
	session, e := Scan(db, dir)
	check(t, e)
	items, e := List(db, session.ID)
	check(t, e)
	if len(items) != 1 || items[0].Metadata != want {
		t.Fatal(items)
	}
	url := "/media/" + items[0].ID
	full := request(db, cache, "GET", url+"/full")
	if full.Code != http.StatusOK || !bytes.HasSuffix(full.Body.Bytes(), pic[2:]) || bytes.Contains(full.Body.Bytes(), []byte("private-")) {
		t.Fatal("full preview returned wrong payload")
	}
	preview, e := jpeg.Decode(full.Body)
	check(t, e)
	if preview.Bounds().Dx() != 120 || preview.Bounds().Dy() != 60 {
		t.Fatal(preview.Bounds())
	}
	thumb := request(db, cache, "GET", url+"/thumb")
	cfg, e := jpeg.DecodeConfig(thumb.Body)
	check(t, e)
	if cfg.Width != 60 || cfg.Height != 120 {
		t.Fatalf("orientation lost %+v", cfg)
	}
	unchanged, e := os.ReadFile(path)
	check(t, e)
	if !bytes.Equal(unchanged, src) {
		t.Fatal("raw changed")
	}
}

func rw2MakerJPEG(t *testing.T) []byte {
	t.Helper()
	tiff := append(syntheticTIFF(nil), make([]byte, 176)...)
	rw2Tag(tiff, 154, 0x927c, 7, 128, 320)
	copy(tiff[320:], "Panasonic\x00\x00\x00")
	binary.LittleEndian.PutUint16(tiff[332:], 2)
	rw2Tag(tiff, 334, 0x0051, 2, 38, 384)
	rw2Tag(tiff, 346, 0x0052, 2, 16, 424)
	copy(tiff[384:], "LUMIX S 50/F1.8")
	copy(tiff[424:], "private-serial")
	jpg := smallJPEG(t, 53, 41)
	// An APP0 segment before the APP1 EXIF segment is allowed.
	header := []byte{0xff, 0xd8, 0xff, 0xe0, 0, 4, 0, 0, 0xff, 0xe1, 0, 0, 'E', 'x', 'i', 'f', 0, 0}
	binary.BigEndian.PutUint16(header[10:], uint16(len(tiff)+8))
	return bytes.Join([][]byte{header, tiff, jpg[2:]}, nil)
}

func TestRW2EmbeddedEXIF(t *testing.T) {
	dir, e := directory(t.TempDir())
	check(t, e)
	pic := rw2MakerJPEG(t)
	raw := rw2Fixture(t, pic)
	// Container has no EXIF pointer or ISO. Use the JPEG's original tags.
	clear(raw[26:38])
	clear(raw[86:98])
	path := filepath.Join(dir, "下雨.rw2")
	check(t, os.WriteFile(path, raw, 0600))
	got := inspectFile(t.Context(), dir, filepath.Base(path))
	want := Metadata{RW2Version: rw2Version, Camera: "Panasonic DC-S5", ISO: "320", Focal: "85 mm", Aperture: "f/2.8", Shutter: "1/250 s", Captured: "2025-04-06 13:02:08", Lens: "LUMIX S 50/F1.8", Preview: "embedded"}
	if got != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
	body, e := json.Marshal(got)
	check(t, e)
	if bytes.Contains(body, []byte("private-")) {
		t.Fatal("stored private tag")
	}
	file, e := os.Open(path)
	check(t, e)
	defer file.Close()
	_, view := inspectRaw(t.Context(), file)
	if view == nil {
		t.Fatal("missing preview")
	}
	data, e := io.ReadAll(view)
	check(t, e)
	if !bytes.Equal(data, pic) {
		t.Fatal("already oriented JPEG was altered")
	}
	// A MakerNote offset outside the declared MakerNote must be ignored,
	// even though those bytes are still inside EXIF.
	copy(pic[18+460:], "private-data")
	rw2Tag(pic[18:], 334, 0x0051, 2, 15, 460)
	if lens := rw2Lens(io.NewSectionReader(bytes.NewReader(pic), 0, int64(len(pic)))); lens != "" {
		t.Fatal("invalid lens offset accepted")
	}
}

func TestRW2RejectedPreview(t *testing.T) {
	dir, e := directory(t.TempDir())
	check(t, e)
	file := filepath.Join(dir, "bad.Rw2")
	pic := smallJPEG(t, 22, 16)
	src := rw2Fixture(t, pic)
	le := binary.LittleEndian
	for _, v := range []struct {
		name  string
		alter func([]byte) []byte
	}{
		{"short header", func(b []byte) []byte { return b[:7] }},
		{"short IFD", func(b []byte) []byte { return b[:52] }},
		{"short JPEG", func(b []byte) []byte { return b[:len(b)-1] }},
		{"long IFD", func(b []byte) []byte { le.PutUint16(b[24:], 65535); return b }},
		{"bad pointer", func(b []byte) []byte { le.PutUint32(b[4:], 0xffffffff); return b }},
		{"wrong type", func(b []byte) []byte { le.PutUint16(b[40:], 4); return b }},
		{"missing tag", func(b []byte) []byte { clear(b[38:50]); return b }},
		{"huge size", func(b []byte) []byte { le.PutUint32(b[42:], 0xffffffff); return b }},
		{"wrong offset", func(b []byte) []byte { le.PutUint32(b[46:], 0xffffffff); return b }},
		{"missing EOI", func(b []byte) []byte { b[len(b)-1] = 0; return b }},
	} {
		t.Run(v.name, func(t *testing.T) {
			check(t, os.WriteFile(file, v.alter(bytes.Clone(src)), 0600))
			got := inspectFile(t.Context(), dir, filepath.Base(file))
			if got.Preview != "none" || got.RW2Version != rw2Version {
				t.Fatal(got)
			}
		})
	}
	check(t, os.WriteFile(file, rw2Fixture(t, nil), 0600))
	if got := inspectFile(t.Context(), dir, filepath.Base(file)); got.Preview != "none" || got.ISO != "640" || got.Captured == "" {
		t.Fatal(got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := inspectFile(ctx, dir, filepath.Base(file)); got.RW2Version != rw2Version || got.Preview == "embedded" {
		t.Fatal(got)
	}
}
