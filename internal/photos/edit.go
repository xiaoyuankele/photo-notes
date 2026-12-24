package photos

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// EditInput exposes the identity and a verified byte stream, never the path of
// a photographer's original to a process that can write to its input.
type EditInput struct {
	Extension string
	Name      string
	source    source
	expected  string
	unlinked  bool
}

func ForEdit(db *sql.DB, id string) (EditInput, error) {
	d, err := readDecision(db, id)
	if err != nil {
		return EditInput{}, err
	}
	ext := strings.ToLower(filepath.Ext(d.relative))
	if jpegFile(d.relative) {
		ext = ".jpg"
	}
	if ext != ".jpg" && ext != ".png" && ext != ".rw2" {
		return EditInput{}, errors.New("目前可编辑 JPEG、PNG 和松下 RW2。其他 RAW 请切换到配对 JPEG")
	}
	return EditInput{ext, filepath.Base(d.relative), d.source, d.digest, d.unlinked}, nil
}

// Copy checks the indexed revision before and after reading. An existing
// selection digest also detects replacements with unchanged size and mtime.
func (src EditInput) Copy(ctx context.Context, dst io.Writer) (string, error) {
	if src.unlinked {
		return "", errors.New("请先重新定位原片文件夹")
	}
	f, err := src.source.open()
	if err != nil {
		return "", errors.New("无法读取原片，请检查磁盘或重新定位拍摄场次")
	}
	defer f.Close()
	same := func() bool {
		st, e := f.Stat()
		return e == nil && st.Mode().IsRegular() && st.Size() == src.source.size && st.ModTime().UnixNano() == src.source.mtime
	}
	changed := errors.New("原片已变动，请重新扫描并核对照片")
	if !same() {
		return "", changed
	}
	if src.Extension == ".rw2" {
		var magic [4]byte
		if _, err := f.ReadAt(magic[:], 0); err != nil || string(magic[:]) != "IIU\x00" {
			return "", errors.New("未识别松下 RW2 文件头，无法显影")
		}
	} else {
		_, kind, err := imageInfo(f)
		if err != nil || (kind == "image/png") != (src.Extension == ".png") {
			return "", errors.New("文件与 JPEG 或 PNG 格式不符，请检查原片")
		}
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), cancelReader{ctx, f})
	if err != nil {
		return "", err
	}
	digest := hex.EncodeToString(h.Sum(nil))
	if !same() || n != src.source.size || (src.expected != "" && src.expected != digest) {
		return "", changed
	}
	return digest, nil
}

// Avoid importing working copies when the parent of a managed folder is scanned.
func editSubtree(scene, managed string) (string, error) {
	if managed == "" {
		return "", nil
	}
	if real, err := filepath.EvalSymlinks(managed); err == nil {
		managed = real
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if rel, err := filepath.Rel(managed, scene); err == nil && filepath.IsLocal(rel) {
		return "", errors.New("这是摄影手记的编辑目录，请选择拍摄原片文件夹")
	}
	if rel, err := filepath.Rel(scene, managed); err == nil && filepath.IsLocal(rel) {
		return filepath.ToSlash(rel), nil
	}
	return "", nil
}
