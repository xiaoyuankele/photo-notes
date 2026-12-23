package photos

import (
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/bep/imagemeta"
)

// Metadata is deliberately an allowlist. Position, camera serial numbers,
// raw maker notes and embedded thumbnails do not enter the database.
type Metadata struct {
	Captured   string `json:"captured"`
	Camera     string `json:"camera"`
	Lens       string `json:"lens"`
	Focal      string `json:"focal"`
	Aperture   string `json:"aperture"`
	Shutter    string `json:"shutter"`
	ISO        string `json:"iso"`
	Preview    string `json:"preview"`
	RW2Version int    `json:"rw2Version,omitempty"`
}

func isRaw(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".arw", ".dng", ".cr2", ".cr3", ".nef", ".nrw", ".orf", ".pef", ".raf", ".rw2", ".sr2", ".srf", ".raw":
		return true
	}
	return false
}

func inspectFile(ctx context.Context, dir, relative string) Metadata {
	invalid := Metadata{Preview: "invalid"}
	if strings.EqualFold(filepath.Ext(relative), ".rw2") {
		invalid.RW2Version = rw2Version
	}
	if ctx.Err() != nil {
		return invalid
	}
	f, err := (source{dir: dir, relative: relative}).open()
	if err != nil {
		return invalid
	}
	defer f.Close()
	if isRaw(relative) {
		m, _ := inspectRaw(ctx, f)
		m.RW2Version = invalid.RW2Version
		return m
	}
	cfg, format, err := image.DecodeConfig(io.LimitReader(f, 4<<20))
	if err != nil || !saneDimensions(cfg) {
		return invalid
	}
	var kind imagemeta.ImageFormat
	switch format {
	case "jpeg":
		kind = imagemeta.JPEG
	case "png":
		kind = imagemeta.PNG
	default:
		return invalid
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return invalid
	}
	fields := exifFields{}
	fields.read(ctx, f, kind, nil)
	return fields.metadata("image")
}

func saneDimensions(cfg image.Config) bool {
	return cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= 120_000_000/cfg.Height
}

// Limit cumulative metadata reads rather than offsets: a TIFF directory may
// legitimately point to an EXIF block well beyond a large image strip.
type headerReader struct {
	io.ReadSeeker
	ctx  context.Context
	left int
}

func (r *headerReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.left <= 0 {
		return 0, io.EOF
	}
	n, err := r.ReadSeeker.Read(b[:min(len(b), r.left)])
	r.left -= n
	return n, err
}

type exifFields map[string]any
type jpegSpan struct{ start, length int64 }
type spans map[string]jpegSpan

// For a RAW container retain candidate JPEG offset/length pairs by IFD;
// a primary image, thumbnail, and SubIFD preview may all be present.
func (f exifFields) read(ctx context.Context, r io.ReadSeeker, format imagemeta.ImageFormat, previews spans) {
	_, _ = imagemeta.Decode(imagemeta.Options{
		R: &headerReader{r, ctx, 2 << 20}, ImageFormat: format, Sources: imagemeta.EXIF,
		LimitNumTags: 2500, LimitTagSize: 2048,
		ShouldHandleTag: func(t imagemeta.TagInfo) bool {
			switch t.Tag {
			case "StripOffsets", "StripByteCounts", "ThumbnailOffset", "ThumbnailLength":
				return previews != nil
			case "Make", "Model", "LensModel", "DateTimeOriginal", "CreateDate", "FNumber", "ApertureValue", "ExposureTime", "ShutterSpeedValue", "FocalLength", "ISO", "ISOSpeed", "Orientation":
				return t.Namespace == "IFD0" || strings.HasPrefix(t.Namespace, "IFD0/ExifIFD")
			}
			return false
		},
		HandleTag: func(t imagemeta.TagInfo) error {
			if ctx.Err() != nil {
				return imagemeta.ErrStopWalking
			}
			switch t.Tag {
			case "StripOffsets", "StripByteCounts", "ThumbnailOffset", "ThumbnailLength":
				// A fragmented TIFF strip is not a single seekable JPEG.
				if previews == nil || len(previews) > 64 {
					return nil
				}
				key := t.Namespace
				if strings.HasPrefix(t.Tag, "Strip") {
					key += "/strip"
				}
				span := previews[key]
				switch t.Tag {
				case "StripOffsets", "ThumbnailOffset":
					span.start = int64(number(t.Value))
				default:
					span.length = int64(number(t.Value))
				}
				previews[key] = span
			default:
				if _, ok := f[t.Tag]; !ok {
					f[t.Tag] = t.Value
				}
			}
			return nil
		},
	})
}

func number(value any) float64 {
	var v float64
	switch x := value.(type) {
	case interface{ Float64() float64 }:
		v = x.Float64()
	case float64:
		v = x
	case uint16:
		v = float64(x)
	case uint32:
		v = float64(x)
	case uint8:
		v = float64(x)
	}
	if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) || v > math.MaxUint32 {
		return 0
	}
	return v
}

func decimal(value float64, digits int) string {
	s := strconv.FormatFloat(value, 'f', digits, 64)
	return strings.TrimRight(strings.TrimRight(s, "0"), ".")
}

func (f exifFields) metadata(preview string) Metadata {
	text := func(key string) string { s, _ := f[key].(string); return strings.Join(strings.Fields(s), " ") }
	makeName, model := text("Make"), text("Model")
	brand, _, _ := strings.Cut(makeName, " ")
	if strings.HasPrefix(strings.ToUpper(model), strings.ToUpper(brand)) {
		makeName = ""
	}
	m := Metadata{Preview: preview, Camera: strings.TrimSpace(makeName + " " + model), Lens: text("LensModel")}
	for _, tag := range []string{"DateTimeOriginal", "CreateDate"} {
		if t, err := time.Parse("2006:01:02 15:04:05", text(tag)); err == nil && t.Year() > 0 {
			m.Captured = t.Format(time.DateTime)
			break
		}
	}
	if focal := number(f["FocalLength"]); focal > 0 {
		m.Focal = decimal(focal, 2) + " mm"
	}
	a := number(f["FNumber"])
	if a == 0 {
		a = number(f["ApertureValue"])
	}
	if a > 0 {
		m.Aperture = "f/" + decimal(a, 1)
	}
	exposure := number(f["ExposureTime"])
	if exposure == 0 {
		exposure = number(f["ShutterSpeedValue"])
	}
	if exposure > 0 {
		inverse := 1 / exposure
		if inverse >= 2 && math.Abs(math.Round(inverse)-inverse) < 0.01 {
			m.Shutter = fmt.Sprintf("1/%.0f s", inverse)
		} else {
			m.Shutter = decimal(exposure, 6) + " s"
		}
	}
	iso := number(f["ISO"])
	if iso == 0 || iso == 65535 {
		iso = number(f["ISOSpeed"])
	}
	if iso > 0 {
		m.ISO = strconv.FormatUint(uint64(iso), 10)
	}
	return m
}

// inspectRaw reads only metadata and validates JPEG headers inside known
// container regions. It never scans or develops raw sensor data.
func inspectRaw(ctx context.Context, f *os.File) (Metadata, io.ReadSeeker) {
	fields := exifFields{}
	previews := spans{}
	result := Metadata{Preview: "none"}
	st, e := f.Stat()
	if e != nil || ctx.Err() != nil {
		return result, nil
	}
	size := st.Size()
	var hdr [92]byte
	n, _ := f.ReadAt(hdr[:], 0)
	panasonic := n >= 8 && string(hdr[:4]) == "IIU\x00"
	switch {
	case panasonic:
		rw2Tags(f, size, int64(binary.LittleEndian.Uint32(hdr[4:])), fields, previews)
	case n >= 92 && string(hdr[:16]) == "FUJIFILMCCD-RAW ":
		previews["raf"] = jpegSpan{int64(binary.BigEndian.Uint32(hdr[84:])), int64(binary.BigEndian.Uint32(hdr[88:]))}
	case n >= 12 && string(hdr[4:8]) == "ftyp" && string(hdr[8:12]) == "crx ":
		canonBoxes(ctx, f, size, fields, previews)
	case n >= 8 && (string(hdr[:2]) == "II" || string(hdr[:2]) == "MM"):
		// The library shares one TIFF/EP reader for DNG, ARW, NEF, CR2 and PEF.
		fields.read(ctx, io.NewSectionReader(f, 0, size), imagemeta.DNG, previews)
	default:
		return result, nil
	}
	// Prefer the largest independently readable JPEG, not an arbitrary SOI
	// marker or the first (often thumbnail-size) image in the RAW.
	best := jpegSpan{}
	bestPixels := 0
	for _, span := range previews {
		if ctx.Err() != nil {
			return result, nil
		}
		if span.start <= 0 || span.length < 4 || span.length > 64<<20 || span.start > size-span.length {
			continue
		}
		section := io.NewSectionReader(f, span.start, span.length)
		cfg, err := jpeg.DecodeConfig(io.LimitReader(section, 1<<20))
		if err != nil || !saneDimensions(cfg) || cfg.Width*cfg.Height <= bestPixels {
			continue
		}
		// Some cameras pad the JPEG with zero bytes up to a block boundary.
		var end [512]byte
		count := min(int64(len(end)), span.length)
		if _, e := section.ReadAt(end[:count], span.length-count); e != nil {
			continue
		}
		for count > 2 && end[count-1] == 0 {
			count--
			span.length--
		}
		if end[count-2] != 0xff || end[count-1] != 0xd9 {
			continue
		}
		best, bestPixels = span, cfg.Width*cfg.Height
	}
	if bestPixels == 0 {
		return fields.metadata("none"), nil
	}
	embedded := exifFields{}
	embedded.read(ctx, io.NewSectionReader(f, best.start, best.length), imagemeta.JPEG, nil)
	for k, v := range embedded {
		if _, ok := fields[k]; !ok {
			fields[k] = v
		}
	}
	view := io.NewSectionReader(f, best.start, best.length)
	if lens, _ := fields["LensModel"].(string); panasonic && ctx.Err() == nil && strings.TrimSpace(lens) == "" {
		fields["LensModel"] = rw2Lens(view)
	}
	// DSLR previews frequently have no EXIF of their own. Convey the container
	// orientation without re-encoding pixels or modifying any camera files.
	orientation := int(number(fields["Orientation"]))
	if number(embedded["Orientation"]) == 0 && orientation >= 2 && orientation <= 8 {
		return fields.metadata("embedded"), withOrientation(view, byte(orientation))
	}
	return fields.metadata("embedded"), view
}

type prefixedJPEG struct {
	prefix []byte
	body   *io.SectionReader
}

func (p prefixedJPEG) ReadAt(buf []byte, off int64) (int, error) {
	if off < 0 {
		return 0, io.EOF
	}
	n := 0
	if off < int64(len(p.prefix)) {
		n = copy(buf, p.prefix[off:])
		off += int64(n)
	}
	if n == len(buf) {
		return n, nil
	}
	m, err := p.body.ReadAt(buf[n:], off-int64(len(p.prefix))+2)
	return n + m, err
}

func withOrientation(view *io.SectionReader, orientation byte) io.ReadSeeker {
	header := []byte{0xff, 0xd8, 0xff, 0xe1, 0, 34, 'E', 'x', 'i', 'f', 0, 0, 'I', 'I', 42, 0, 8, 0, 0, 0,
		1, 0, 0x12, 1, 3, 0, 1, 0, 0, 0, orientation, 0, 0, 0, 0, 0, 0, 0}
	return io.NewSectionReader(prefixedJPEG{header, view}, 0, int64(len(header))-2+view.Size())
}

// Canon CR3 stores TIFF metadata in CMT1/2 and the JPEG inside PRVW/THMB.
// Skip media payloads by box length. Limit nesting and box count to bound
// work on malformed containers. See github.com/lclevy/canon_cr3.
func canonBoxes(ctx context.Context, f *os.File, size int64, fields exifFields, previews spans) {
	left := 512
	read := map[string]bool{}
	var walk func(start, end int64, depth int)
	walk = func(start, end int64, depth int) {
		if depth > 4 {
			return
		}
		for pos := start; pos <= end-8 && left > 0 && ctx.Err() == nil; {
			left--
			var b [16]byte
			if _, e := f.ReadAt(b[:8], pos); e != nil {
				return
			}
			tag := string(b[4:8])
			length := int64(binary.BigEndian.Uint32(b[:]))
			body := pos + 8
			if length == 1 {
				if _, e := f.ReadAt(b[:8], body); e != nil {
					return
				}
				length = int64(binary.BigEndian.Uint64(b[:]))
				body += 8
			}
			if length < body-pos || length > end-pos {
				return
			}
			next := pos + length
			switch tag {
			case "moov":
				walk(body, next, depth+1)
			case "uuid":
				if next-body >= 16 {
					if _, e := f.ReadAt(b[:], body); e != nil {
						return
					}
					switch fmt.Sprintf("%x", b) {
					case "85c0b687820f11e08111f4ce462b6a48":
						walk(body+16, next, depth+1)
					case "eaf42b5e1c984b88b9fbb7dc406e4d16":
						walk(body+24, next, depth+1)
					}
				}
			case "CMT1", "CMT2":
				if !read[tag] {
					read[tag] = true
					fields.read(ctx, io.NewSectionReader(f, body, next-body), imagemeta.TIFF, nil)
				}
			case "PRVW", "THMB":
				if next-body >= 16 {
					if _, e := f.ReadAt(b[:], body); e != nil {
						return
					}
					at := 12
					if tag == "THMB" {
						at = 8
					}
					n := int64(binary.BigEndian.Uint32(b[at:]))
					if n <= next-body-16 {
						previews[tag] = jpegSpan{body + 16, n}
					}
				}
			}
			pos = next
		}
	}
	walk(0, size, 0)
}
