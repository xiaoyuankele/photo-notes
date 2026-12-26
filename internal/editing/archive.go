package editing

import (
	"context"
	"errors"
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
	st, err := f.Stat()
	return err == nil && CheckBackupFile(f) == nil && resultFormat(f, st.Size(), ext)
}

var (
	errStaleRevision = errors.New("收录记录已经更新，请刷新版本列表后再试")
	errUnchanged     = errors.New("工程尚无已保存的修改，请先在 PhotoCraft 中编辑，选择「文件 → 保存」后重试")
	errDraftChanged  = errors.New("导出期间工程发生变化，请等待保存完成后重新收录")
)

func (m record) unchanged(hash string) bool {
	// A camera RAW already has a new rendered result after development.
	return hash == m.Project && (m.RawWidth == 0 || m.Revision != 0 || m.Parent != "")
}

// A stopped editor leaves no reliable evidence that the user saved the
// most recent changes. Disk-only backups have a separate policy for this.
func (s Store) checkCollectSaved(path string) error {
	err := s.checkSaved(path)
	if errors.Is(err, ErrPhotoCraftNotRunning) {
		return errors.New("PhotoCraft 已退出，请从摄影手记重新打开工程，核对并保存后再收录")
	}
	return err
}

func (s Store) Finish(ctx context.Context, item, id string, expected int) (State, error) {
	m, dir, e := s.lookup(item, id)
	if e != nil {
		return State{}, e
	}
	if m.Revision != expected {
		return State{}, errStaleRevision
	}
	if e = s.Engine.Available(); e != nil {
		return State{}, e
	}
	if e = s.checkCollectSaved(m.draft(dir)); e != nil {
		return State{}, e
	}
	m, e = s.publish(ctx, m, dir, "", nil)
	if e != nil {
		return State{}, e
	}
	state, e := s.State(item)
	state.Active = id
	state.Warning = m.Warning
	return state, e
}

// Snapshot first, render that exact snapshot, and publish the two together.
// A still-open PhotoCraft window only knows the draft and cannot write back
// into the archived copy. A failed render leaves the draft available.
func (s Store) publish(ctx context.Context, m record, dir, expectedHash string, verifyBatch func() error) (record, error) {
	work := m.draft(dir)
	tmp, e := os.MkdirTemp(dir, ".collecting-")
	if e != nil {
		return record{}, e
	}
	defer os.RemoveAll(tmp)
	file := filepath.Join(tmp, m.stem()+".pcraft")
	hash, e := duplicate(ctx, file, func(ctx context.Context, w io.Writer) (string, error) { return projectHash(ctx, work, w) })
	if e != nil {
		return record{}, e
	}
	if expectedHash != "" && hash != expectedHash {
		return record{}, errDraftChanged
	}
	if m.unchanged(hash) {
		return record{}, errUnchanged
	}
	out := filepath.Join(tmp, m.stem()+m.Ext)
	note, e := s.Engine.Convert(ctx, file, out)
	if e != nil {
		return record{}, e
	}
	if !validOutput(out, m.Ext) {
		return record{}, errors.New("PhotoCraft 未导出有效成片，草稿已保留，请重试")
	}
	result, e := projectHash(ctx, out, nil)
	if e != nil {
		return record{}, e
	}
	if e = ctx.Err(); e != nil {
		return record{}, e
	}
	// Revalidate the batch's frozen history, not just its revision counter.
	// A file may have been replaced while an external renderer was running.
	if verifyBatch != nil {
		if e = verifyBatch(); e != nil {
			return record{}, e
		}
	} else if current, _, err := s.lookup(m.Item, m.ID); err != nil || current != m {
		return record{}, errStaleRevision
	}
	if now, err := projectHash(ctx, file, nil); err != nil || now != hash {
		return record{}, errDraftChanged
	}
	// If a second save raced with rendering, let the user collect the newest one.
	if e = s.checkCollectSaved(work); e != nil {
		return record{}, e
	}
	if now, err := projectHash(ctx, work, nil); err != nil || now != hash {
		return record{}, errDraftChanged
	}
	m.Finished = time.Now().UTC().Format(time.RFC3339Nano)
	m.Revision++
	m.Project = hash
	m.Result = result
	if note != "" && note != m.Warning {
		m.Warning = strings.TrimSpace(m.Warning + " " + note)
	}
	if e = writeRecord(filepath.Join(tmp, "version.json"), m); e != nil {
		return record{}, e
	}
	if e = ctx.Err(); e != nil {
		return record{}, e
	}
	if e = os.Rename(tmp, snapshotDir(dir, m.Revision)); e != nil {
		return record{}, e
	}
	return m, nil
}

func (s Store) Folder(item, id string, n int) (string, error) {
	m, dir, e := s.atRevision(item, id, n)
	if e != nil {
		return "", e
	}
	if m.Finished != "" {
		return snapshotDir(dir, m.Revision), nil
	}
	return dir, nil
}

// Only the registered JPEG/PNG result is addressable. Do not expose projects,
// input copies, metadata, directory listings or file system paths to the WebView.
func (s Store) Serve(item, id string, n int, w http.ResponseWriter, r *http.Request) {
	m, dir, e := s.atRevision(item, id, n)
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
