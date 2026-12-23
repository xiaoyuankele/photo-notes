package photos

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/disintegration/imaging"
)

var (
	requests = make(chan struct{}, 8)
	decoders = make(chan struct{}, 2)
	// Prevent two requests for one preview reading a partially written JPEG.
	previewLocks [64]sync.Mutex
)

func imageInfo(f io.ReadSeeker) (image.Config, string, error) {
	cfg, format, err := image.DecodeConfig(io.LimitReader(f, 4<<20))
	if err != nil || !saneDimensions(cfg) || (format != "jpeg" && format != "png") {
		return image.Config{}, "", errors.New("无法读取 JPEG 或 PNG 图像")
	}
	_, err = f.Seek(0, io.SeekStart)
	return cfg, "image/" + format, err
}

// MakeThumb writes a new JPEG without overwriting an original or an old cover.
// It accepts a local JPEG or PNG. The destination need not have a .jpg suffix.
func MakeThumb(src, dest string) error {
	return makeSizedPreview(src, dest, 700)
}

// Reference works are compared side by side, so preserve more detail than a grid tile.
func MakeReference(src, dest string) error {
	return makeSizedPreview(src, dest, 1800)
}

func makeSizedPreview(src, dest string, size int) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("请选择本地图片文件")
	}
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	return writePreview(f, dest, size)
}

func writeThumb(f io.ReadSeeker, dest string) error {
	return writePreview(f, dest, 700)
}

func writePreview(f io.ReadSeeker, dest string, size int) error {
	decoders <- struct{}{}
	defer func() { <-decoders }()
	_, _, err := imageInfo(f)
	if err != nil {
		return err
	}
	src, err := imaging.Decode(f, imaging.AutoOrientation(true))
	if err != nil {
		return err
	}
	preview := imaging.Fit(src, size, size, imaging.Lanczos)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, preview, &jpeg.Options{Quality: 86}); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return err
	}
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := buf.WriteTo(out)
	if err := errors.Join(writeErr, out.Close()); err != nil {
		_ = os.Remove(dest)
		return err
	}
	return nil
}

type source struct {
	dir, relative string
	size, mtime   int64
}

func (s source) open() (*os.File, error) {
	if !fs.ValidPath(s.relative) || !supported(s.relative) {
		return nil, fs.ErrInvalid
	}
	name, err := filepath.Localize(s.relative)
	if err != nil {
		return nil, err
	}
	dir, err := directory(s.dir)
	if err != nil || dir != s.dir {
		return nil, fs.ErrNotExist
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	// A subdirectory may have become a link since indexing. Check each entry
	// and use a rooted open to confine the final read to the indexed directory.
	for p := name; p != "."; p = filepath.Dir(p) {
		info, err := root.Lstat(p)
		if err != nil {
			return nil, err
		}
		if (p == name && !info.Mode().IsRegular()) || (p != name && !info.IsDir()) {
			return nil, fs.ErrInvalid
		}
	}
	return root.Open(name)
}

func (s source) image(ctx context.Context, f *os.File) io.ReadSeeker {
	if isRaw(s.relative) {
		_, preview := inspectRaw(ctx, f)
		return preview
	}
	return f
}

func (s source) thumb(ctx context.Context, cacheDir, id string, shard byte) (*os.File, error) {
	if cacheDir == "" {
		return nil, fs.ErrInvalid
	}
	lock := &previewLocks[int(shard)%len(previewLocks)]
	lock.Lock()
	defer lock.Unlock()
	// The cache key comes entirely from indexed metadata. Using a non-photo
	// suffix also prevents a scan of the app directory from importing previews.
	path := filepath.Join(cacheDir, fmt.Sprintf("%s-%d-%d.thumb", id, s.size, s.mtime))
	if info, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		src, err := s.open()
		if err != nil {
			return nil, err
		}
		defer src.Close()
		view := s.image(ctx, src)
		if view == nil {
			return nil, fs.ErrNotExist
		}
		if err := writeThumb(view, path); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	return os.Open(path)
}

// Serve accepts only /media/{itemID}/thumb and /media/{itemID}/full.
func Serve(db *sql.DB, cacheDir string, w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "不支持该操作", http.StatusMethodNotAllowed)
		return
	}
	parts := strings.Split(r.URL.Path, "/")
	if len(parts) != 4 || parts[0] != "" || parts[1] != "media" || len(parts[2]) != 32 ||
		(parts[3] != "thumb" && parts[3] != "full") || r.URL.Path != r.URL.EscapedPath() {
		http.NotFound(w, r)
		return
	}
	id := parts[2]
	key, err := hex.DecodeString(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	select {
	case requests <- struct{}{}:
		defer func() { <-requests }()
	case <-r.Context().Done():
		return
	}
	var s source
	err = db.QueryRowContext(r.Context(), `SELECT s.path,i.path,i.bytes,i.mtime
		FROM photo_items i JOIN photo_sessions s ON s.id=i.session_id WHERE i.id=?
		AND NOT EXISTS (SELECT 1 FROM photo_unlinked WHERE session_id=s.id)`, id).
		Scan(&s.dir, &s.relative, &s.size, &s.mtime)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var f *os.File
	if parts[3] == "thumb" {
		f, err = s.thumb(r.Context(), cacheDir, id, key[0])
	} else {
		f, err = s.open()
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	var view io.ReadSeeker = f
	if parts[3] == "full" {
		view = s.image(r.Context(), f)
		if view == nil {
			http.Error(w, "找不到可读的 RAW 内嵌预览", http.StatusUnsupportedMediaType)
			return
		}
	}
	_, mime, err := imageInfo(view)
	if err != nil {
		http.Error(w, "无法预览图片", http.StatusUnsupportedMediaType)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("ETag", fmt.Sprintf(`"%s-%d-%d"`, id, info.Size(), info.ModTime().UnixNano()))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", info.ModTime(), view)
}
