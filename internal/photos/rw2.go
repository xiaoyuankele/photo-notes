package photos

import (
	"encoding/binary"
	"io"
	"strings"
)

// Increment when changing the set of metadata or previews we can extract.
const rw2Version = 1

// Panasonic RW2 has little-endian TIFF directories with magic 85. Offsets in
// a preview's EXIF (including its MakerNote) are relative to the APP1 TIFF
// header instead. Keep each reader confined to its own coordinate system.
type rw2Entry struct {
	kind         uint16
	count, value uint32
}

func rw2IFD(r io.ReaderAt, at, end int64) map[uint16]rw2Entry {
	var count [2]byte
	if at < 8 || at > end-2 {
		return nil
	}
	if _, err := r.ReadAt(count[:], at); err != nil {
		return nil
	}
	order := binary.LittleEndian
	n := int64(order.Uint16(count[:]))
	if n == 0 || n > 1024 || n*12 > end-at-2 {
		return nil
	}
	buf := make([]byte, n*12)
	if _, err := r.ReadAt(buf, at+2); err != nil {
		return nil
	}
	tags := make(map[uint16]rw2Entry, n)
	for ; len(buf) >= 12; buf = buf[12:] {
		id := order.Uint16(buf)
		tags[id] = rw2Entry{order.Uint16(buf[2:]), order.Uint32(buf[4:]), order.Uint32(buf[8:])}
	}
	return tags
}

func (e rw2Entry) pointer() int64 {
	if e.kind != 4 || e.count != 1 {
		return 0
	}
	return int64(e.value)
}

func (e rw2Entry) short() uint16 {
	if e.kind != 3 || e.count != 1 {
		return 0
	}
	return uint16(e.value)
}

func (e rw2Entry) text(r io.ReaderAt, start, end int64) string {
	if e.kind != 2 || e.count == 0 || e.count > 256 {
		return ""
	}
	buf := make([]byte, max(4, e.count))
	if e.count <= 4 {
		binary.LittleEndian.PutUint32(buf, e.value)
	} else {
		pos := int64(e.value)
		if pos < start || pos > end-int64(e.count) {
			return ""
		}
		if _, err := r.ReadAt(buf, pos); err != nil {
			return ""
		}
	}
	s, _, _ := strings.Cut(string(buf[:e.count]), "\x00")
	for _, ch := range s {
		if ch < 32 || ch > 126 {
			return ""
		}
	}
	return strings.TrimSpace(s)
}

func (e rw2Entry) rational(r io.ReaderAt, size int64) float64 {
	var buf [8]byte
	pos := int64(e.value)
	if e.kind != 5 || e.count != 1 || pos < 8 || pos > size-8 {
		return 0
	}
	if _, err := r.ReadAt(buf[:], pos); err != nil {
		return 0
	}
	num, den := binary.LittleEndian.Uint32(buf[:]), binary.LittleEndian.Uint32(buf[4:])
	if den == 0 {
		return 0
	}
	return float64(num) / float64(den)
}

// Only follow IFD0 and the photographic EXIF pointer, never the sensor strips,
// GPS directory or serial number tags. The existing RAW reader validates the
// declared JPEG extent and fills any missing fields from the JPEG's own EXIF.
func rw2Tags(r io.ReaderAt, size, at int64, fields exifFields, previews spans) {
	root := rw2IFD(r, at, size)
	if e := root[0x002e]; e.kind == 7 && e.count > 4 { // UNDEFINED, JpgFromRaw
		previews["rw2"] = jpegSpan{int64(e.value), int64(e.count)}
	}
	if o := root[0x0112].short(); o >= 1 && o <= 8 {
		fields["Orientation"] = o
	}
	exif := rw2IFD(r, root[0x8769].pointer(), size)
	iso := exif[0x8827].short()
	if iso == 0 || iso == 65535 {
		iso = root[0x0017].short()
	}
	if iso != 0 && iso != 65535 {
		fields["ISO"] = iso
	}
	for name, e := range map[string]rw2Entry{
		"Make": root[0x010f], "Model": root[0x0110], "LensModel": exif[0xa434],
		"DateTimeOriginal": exif[0x9003], "CreateDate": exif[0x9004],
	} {
		if s := e.text(r, 8, size); s != "" {
			fields[name] = s
		}
	}
	for name, tag := range map[string]uint16{
		"ExposureTime": 0x829a, "FNumber": 0x829d, "FocalLength": 0x920a,
	} {
		if v := exif[tag].rational(r, size); v > 0 {
			fields[name] = v
		}
	}
}

// Panasonic bodies such as the DC-S5 may store the lens name only in tag
// 0x0051 of the preview's MakerNote. Skip JPEG segments by length up to SOS.
// Read just the directory and lens text, not the other MakerNote values.
func rw2Lens(jpg *io.SectionReader) string {
	pos := int64(2) // after SOI, already validated by jpeg.DecodeConfig
	for range 32 {
		var head [4]byte
		if _, err := jpg.ReadAt(head[:], pos); err != nil || head[0] != 0xff || head[1] == 0xda || head[1] == 0xd9 {
			return ""
		}
		length := int64(binary.BigEndian.Uint16(head[2:]))
		if length < 2 || pos+2+length > jpg.Size() {
			return ""
		}
		pos += 2 + length
		if head[1] != 0xe1 || length < 16 {
			continue
		}
		// Length includes its own two bytes, then six bytes of "Exif\0\0".
		var header [14]byte
		if _, err := jpg.ReadAt(header[:], pos-length+2); err != nil || string(header[:10]) != "Exif\x00\x00II*\x00" {
			continue
		}
		tiff := io.NewSectionReader(jpg, pos-length+8, length-8)
		at := int64(binary.LittleEndian.Uint32(header[10:]))
		root := rw2IFD(tiff, at, tiff.Size())
		exif := rw2IFD(tiff, root[0x8769].pointer(), tiff.Size())
		maker := exif[0x927c]
		start := int64(maker.value)
		end := start + int64(maker.count)
		if maker.kind != 7 || maker.count < 14 || start < 8 || end > tiff.Size() {
			return ""
		}
		var magic [12]byte
		if _, err := tiff.ReadAt(magic[:], start); err != nil || string(magic[:]) != "Panasonic\x00\x00\x00" {
			return ""
		}
		lens := rw2IFD(tiff, start+12, end)[0x0051]
		return lens.text(tiff, start+12, end)
	}
	return ""
}
