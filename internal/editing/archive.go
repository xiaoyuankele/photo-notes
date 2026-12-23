package editing

import (
	"context"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func validOutput(path, ext string) bool {
	if !regular(path) {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	cfg, format, err := image.DecodeConfig(io.LimitReader(f, 4<<20))
	return err == nil && cfg.Width > 0 && cfg.Height > 0 && ((ext == ".jpg" && format == "jpeg") || (ext == ".png" && format == "png"))
}

// Snapshot first, render that exact snapshot, and publish the two together.
// A still-open PhotoCraft window only knows the draft and cannot write back
// into the archived copy. A failed render leaves the draft available.
func (s Store) Finish(ctx context.Context, item, id string) (State, error) {
	m, dir, e := s.lookup(item, id)
	if e != nil {
		return State{}, e
	}
	if m.Finished != "" {
		return State{}, errors.New("此版本已经收录，请从它新建版本")
	}
	if e = s.Engine.Available(); e != nil {
		return State{}, e
	}
	tmp, e := os.MkdirTemp(dir, ".collecting-")
	if e != nil {
		return State{}, e
	}
	defer os.RemoveAll(tmp)
	file := filepath.Join(tmp, m.stem()+".pcraft")
	hash, e := duplicate(ctx, file, func(ctx context.Context, w io.Writer) (string, error) { return projectHash(ctx, m.project(dir), w) })
	if e != nil {
		return State{}, e
	}
	if hash == m.Project {
		return State{}, errors.New("工程尚无已保存的修改，请先在 PhotoCraft 中编辑，选择「文件 → 保存」后重试")
	}
	out := filepath.Join(tmp, m.stem()+m.Ext)
	note, e := s.Engine.Convert(ctx, file, out)
	if e != nil {
		return State{}, e
	}
	if !validOutput(out, m.Ext) {
		return State{}, errors.New("PhotoCraft 未导出有效成片，草稿已保留，请重试")
	}
	// If a second save raced with rendering, let the user collect the newest one.
	if now, err := projectHash(ctx, m.project(dir), nil); err != nil || now != hash {
		return State{}, errors.New("导出期间工程发生变化，请等待保存完成后重新收录")
	}
	m.Finished = time.Now().UTC().Format(time.RFC3339)
	m.Project = hash
	if note != "" && note != m.Warning {
		m.Warning = strings.TrimSpace(m.Warning + " " + note)
	}
	if e = writeRecord(filepath.Join(tmp, "version.json"), m); e != nil {
		return State{}, e
	}
	if e = os.Rename(tmp, filepath.Join(dir, "saved")); e != nil {
		return State{}, e
	}
	state, e := s.State(item)
	state.Active = id
	state.Warning = m.Warning
	return state, e
}

func (s Store) Folder(item, id string) (string, error) {
	m, dir, e := s.lookup(item, id)
	if e != nil {
		return "", e
	}
	if m.Finished != "" {
		return filepath.Join(dir, "saved"), nil
	}
	return dir, nil
}

// Only the registered JPEG/PNG result is addressable. Do not expose projects,
// input copies, metadata, directory listings or file system paths to the WebView.
func (s Store) Serve(item, id string, w http.ResponseWriter, r *http.Request) {
	m, dir, e := s.lookup(item, id)
	if e != nil || m.Finished == "" || !regular(m.output(dir)) {
		http.NotFound(w, r)
		return
	}
	f, e := os.Open(m.output(dir))
	if e != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	if m.Ext == ".png" {
		w.Header().Set("Content-Type", "image/png")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	http.ServeContent(w, r, m.stem()+m.Ext, st.ModTime(), f)
}
