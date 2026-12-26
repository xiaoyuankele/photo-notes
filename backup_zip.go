package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"photo.local/notes/internal/editing"
)

const (
	manifestName    = "manifest.json"
	backupFormat    = "photo-notes-full-v1"
	maxManifest     = 80 << 20
	maxPreviewFiles = 100000
	maxEntryCount   = maxPreviewFiles + editing.MaxBackupFiles + 2
)

// Check the shape before creating any files. After extraction BackupFiles
// reconstructs the exact list from the records, including labels and numbers.
var editEntryName = regexp.MustCompile(`^edits/[0-9a-f]{32}/[0-9a-f]{32}/(draft\.json|(V[0-9]{2,7}-draft|[\pL\p{Nd}_-]{1,36}_V[0-9]{2,7}-[0-9a-f]{6})\.pcraft|saved(-[0-9]{6,7})?/(version\.json|V[0-9]{2,7}\.(pcraft|jpg|png)))$`)

type backupLimits struct {
	previews, edits    int
	baseSize, editSize int64
}

func (b *backupLimits) accept(name string, size int64) error {
	limit := int64(0)
	switch {
	case name == manifestName:
		limit = maxManifest
	case name == "studio.sqlite":
		limit = 500 << 20
		b.baseSize += size
	case strings.HasPrefix(name, "covers/") && coverName.MatchString(name[len("covers/"):]):
		limit = 32 << 20
		b.previews++
		b.baseSize += size
	case len(name) <= 256 && editEntryName.MatchString(name):
		limit = editing.MaxBackupFileSize
		if strings.HasSuffix(name, ".json") {
			limit = editing.MaxBackupMetadata
		}
		b.edits++
		b.editSize += size
	default:
		return errors.New("备份包含不支持的文件或路径")
	}
	if size <= 0 || size > limit || b.previews > maxPreviewFiles || b.edits > editing.MaxBackupFiles ||
		b.baseSize > 8<<30 || b.editSize > editing.MaxBackupBytes {
		return errors.New("备份超出限制或文件为空。资料和图片上限 8 GiB，编辑文件最多 10 万份、总共 128 GiB、单个工程或成片 16 GiB")
	}
	return nil
}

type backupEntry struct {
	Name     string `json:"path"`
	Size     int64  `json:"size"`
	Hash     string `json:"sha256"`
	Modified int64  `json:"mtime,omitempty"`
}

type backupManifest struct {
	Format string        `json:"format"`
	Files  []backupEntry `json:"files"`
}

// Bound both the read and the memory used by a copy. Also observe shutdown
// between chunks, including when a large file is still being written.
type backupReader struct {
	ctx context.Context
	r   io.Reader
}

func (r backupReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}

func copyDigest(ctx context.Context, dst io.Writer, src io.Reader, size int64) (string, error) {
	h := sha256.New()
	if dst == nil {
		dst = io.Discard
	}
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(backupReader{ctx, src}, size+1))
	if err != nil {
		return "", err
	}
	if n != size {
		return "", errors.New("备份文件长度不符，可能仍在保存或已损坏")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type snapshotWriter struct {
	z        *zip.Writer
	ctx      context.Context
	limits   backupLimits
	manifest *backupManifest
}

var errBackupChanged = errors.New("备份期间文件已变动，请等待保存完成后重新预览并备份")

// Only open an explicitly listed regular file below an existing, trusted
// directory. Never follow a link into the original shoot or an editor session.
func (w *snapshotWriter) add(dir, rel, name string, expected *editing.BackupFile) error {
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return errors.New("备份源目录缺失或为链接")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	path, err := filepath.Localize(rel)
	if err != nil {
		return err
	}
	for p := filepath.Dir(path); p != "."; p = filepath.Dir(p) {
		if st, e := root.Lstat(p); e != nil || !st.IsDir() {
			return errors.New("备份源目录有链接或已变动")
		}
	}
	info, err := root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("备份文件缺失或为链接")
	}
	if err := w.limits.accept(name, info.Size()); err != nil {
		return err
	}
	f, err := root.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := editing.CheckBackupFile(f); err != nil {
		return err
	}
	if opened, e := f.Stat(); e != nil || !os.SameFile(info, opened) {
		return errBackupChanged
	}
	if w.manifest != nil && strings.HasPrefix(name, "covers/") {
		if err := checkJPEGPreview(f); err != nil {
			return err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}
	entry := backupEntry{Name: name, Size: info.Size()}
	method := uint16(zip.Deflate)
	if expected != nil {
		entry.Modified = info.ModTime().UnixNano()
		if entry.Modified != expected.ModTime || entry.Size != expected.Size {
			return errBackupChanged
		}
		if expected.Kind != "metadata" {
			method = zip.Store
		}
	}
	dst, err := w.z.CreateHeader(&zip.FileHeader{Name: name, Method: method})
	if err != nil {
		return err
	}
	entry.Hash, err = copyDigest(w.ctx, dst, f, entry.Size)
	if err != nil {
		return err
	}
	if expected != nil && entry.Hash != expected.SHA256 {
		return errBackupChanged
	}
	after, err := root.Lstat(path)
	if err != nil || !os.SameFile(info, after) || info.Size() != after.Size() || !info.ModTime().Equal(after.ModTime()) {
		return errBackupChanged
	}
	if w.manifest != nil {
		w.manifest.Files = append(w.manifest.Files, entry)
	}
	return nil
}

func (w *snapshotWriter) finish() error {
	if w.manifest != nil {
		out, err := w.z.Create(manifestName)
		if err != nil {
			return err
		}
		if err := json.NewEncoder(out).Encode(w.manifest); err != nil {
			return err
		}
	}
	return w.z.Close()
}
