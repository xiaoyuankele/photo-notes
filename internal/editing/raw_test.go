package editing

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRawDiagnostics(t *testing.T) {
	const developed = "warning: RW2 from Panasonic DC-S5 developed with default settings (ahd demosaic, as-shot white balance) into 16-bit ProPhoto RGB (ROMM primaries, D50, gamma 1.8)\r\n"
	const camera = "warning: some raw correction opcodes are not applied by PhotoCraft\r\nwarning: no colour calibration for this camera; camera colours are treated as sRGB primaries\r\n"
	note, e := rawDiagnostics(developed + camera)
	if e != nil || !strings.Contains(note, "校正") || !strings.Contains(note, "色彩校准") {
		t.Fatal(note, e)
	}
	if note, e = rawDiagnostics(developed); e != nil || note != "" {
		t.Fatal(note, e)
	}
	if note, e = rawDiagnostics(developed + "warning: raw white level not recorded in a documented tag; assumed full sample range\nwarning: private/file-name"); e != nil || !strings.Contains(note, "电平") || strings.Contains(note, "private") {
		t.Fatal(note, e)
	}
	const fallback = "warning: RW2: Panasonic raw format 99 with 14-bit samples is not supported yet; opened the camera's embedded 1600x1066 JPEG preview instead (8-bit, not the raw sensor data)"
	for _, line := range []string{"", camera, fallback, developed + fallback, strings.Replace(developed, "RW2", "DNG", 1), strings.Replace(developed, "16-bit", "8-bit", 1)} {
		if _, err := rawDiagnostics(line); err == nil {
			t.Fatal("accepted unverified development")
		}
	}
}

func TestVerifyRW2Project(t *testing.T) {
	const good = `{"format_version":1,"document":{"size":{"width":5328,"height":4000},"mode":"Rgb","depth":"U16"}}`
	path := filepath.Join(t.TempDir(), "sample.pcraft")
	write := func(parts ...string) {
		t.Helper()
		var buf bytes.Buffer
		z := zip.NewWriter(&buf)
		for _, part := range parts {
			f, err := z.Create("manifest.json")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.Write([]byte(part)); err != nil {
				t.Fatal(err)
			}
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(good)
	if w, h, err := VerifyRW2Project(t.Context(), path); err != nil || w != 5328 || h != 4000 {
		t.Fatal(w, h, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := VerifyRW2Project(ctx, path); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, parts := range [][]string{
		nil, {good, good}, {"not json"}, {good + "{}"},
		{strings.Replace(good, "U16", "U8", 1)},
		{strings.Replace(good, "Rgb", "Gray", 1)},
		{strings.Replace(good, "5328", "0", 1)},
		{strings.Replace(good, "4000", "-2", 1)},
		{strings.Replace(good, "5328", "40000000", 1)},
		{good + strings.Repeat(" ", 8<<20)},
	} {
		write(parts...)
		if _, _, err := VerifyRW2Project(t.Context(), path); err == nil {
			t.Fatal("unverified raw project accepted")
		}
	}
	if err := os.WriteFile(path, []byte("not a zip"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := VerifyRW2Project(t.Context(), path); err == nil {
		t.Fatal("broken bundle accepted")
	}
}

// A minimal packed RW2 (format 7) with a deliberately different-sized preview.
// A format ID the decoder cannot handle exercises its successful JPEG fallback.
func syntheticPackedRW2(t *testing.T, format uint16) []byte {
	t.Helper()
	const width, height = 180, 120
	var preview bytes.Buffer
	if err := jpeg.Encode(&preview, image.NewGray(image.Rect(0, 0, 48, 32)), nil); err != nil {
		t.Fatal(err)
	}
	const previewStart = 512
	start := (previewStart + preview.Len() + 15) &^ 15
	b := make([]byte, start+width*height/9*16)
	le := binary.LittleEndian
	copy(b, "IIU\x00")
	le.PutUint32(b[4:], 24)
	tags := [][2]uint16{{2, width}, {3, height}, {9, 1}, {10, 14}, {0x1c, 300}, {0x1d, 300}, {0x1e, 300}, {0x24, 512}, {0x25, 256}, {0x26, 384}, {0x2d, format}}
	le.PutUint16(b[24:], uint16(len(tags)+2))
	off := 26
	put := func(tag, typ uint16, count, value uint32) {
		le.PutUint16(b[off:], tag)
		le.PutUint16(b[off+2:], typ)
		le.PutUint32(b[off+4:], count)
		le.PutUint32(b[off+8:], value)
		off += 12
	}
	for _, entry := range tags {
		put(entry[0], 3, 1, uint32(entry[1]))
	}
	put(0x2e, 7, uint32(preview.Len()), previewStart)
	put(0x118, 4, 1, uint32(start))
	copy(b[previewStart:], preview.Bytes())
	for i := start; i < len(b); i++ {
		b[i] = byte(i)
	}
	return b
}

func TestOfficialPhotoCraftRW2(t *testing.T) {
	if os.Getenv("PHOTO_NOTES_RUN_EDITOR_TESTS") != "1" || !filepath.IsAbs(os.Getenv("PHOTO_NOTES_PHOTOCRAFT_DIR")) {
		t.Skip("requires verified PhotoCraft CLI and explicit opt-in")
	}
	root := t.TempDir()
	pc := NewPhotoCraft(root)
	dir := filepath.Join(root, "edits", "模拟 RW2")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(dir, "packed.rw2")
	project := filepath.Join(dir, "packed.pcraft")
	src := syntheticPackedRW2(t, 7)
	if err := os.WriteFile(in, src, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := pc.Convert(t.Context(), in, project); err != nil {
		t.Fatal(err)
	}
	if w, h, err := VerifyRW2Project(t.Context(), project); err != nil || w != 180 || h != 120 {
		t.Fatal(w, h, err)
	}
	flat := filepath.Join(dir, "result.png")
	if _, err := pc.Convert(t.Context(), project, flat); err != nil {
		t.Fatal(err)
	}
	// Byte 24 is the bit depth in PNG's mandatory IHDR chunk.
	img, err := os.ReadFile(flat)
	if err != nil || len(img) < 33 || string(img[12:16]) != "IHDR" || img[24] != 16 {
		t.Fatal("lost 16-bit samples exporting the developed project", err)
	}
	if after, err := os.ReadFile(in); err != nil || !bytes.Equal(after, src) {
		t.Fatal("modified input", err)
	}
	if err := os.WriteFile(in, syntheticPackedRW2(t, 99), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := pc.Convert(t.Context(), in, filepath.Join(dir, "unsupported.pcraft")); err == nil {
		t.Fatal("silently developed the embedded JPEG")
	}
}
