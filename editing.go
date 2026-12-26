package main

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"photo.local/notes/internal/editing"
	"photo.local/notes/internal/photos"
)

type editService struct {
	once          sync.Once
	active        sync.Mutex
	ctx           context.Context
	cancel        context.CancelFunc
	store         editing.Store
	backupPreview []editing.BackupFile
	planned       map[collectKey]CollectItem
}

// The original workspace retains its existing paths, including project mode.
// Restores share the installation but never edits, scratch, or control sessions.
func (s *Studio) editorInstallation() string {
	root := s.restore.root
	if root == "" {
		root = s.data
	}
	if private, ok := projectPrivate(root); ok {
		return private
	}
	return root
}
func (s *Studio) editRoot() string {
	// Existing workspace-<digits> restores used the shared legacy tree.
	// Keep it reachable; only newly restored workspaces own a separate tree.
	if s.data != s.restore.root && strings.HasPrefix(filepath.Base(s.data), isolatedPrefix) {
		return s.data
	}
	return s.editorInstallation()
}
func (s *Studio) editDir() string { return filepath.Join(s.editRoot(), "edits") }

func (s *Studio) editor() *editService {
	service := &s.editing
	service.once.Do(func() {
		root := s.editRoot()
		service.ctx, service.cancel = context.WithCancel(context.Background())
		service.store.Dir = filepath.Join(root, "edits")
		if service.store.Engine == nil {
			service.store.Engine = editing.NewPhotoCraftWithInstall(root, s.editorInstallation())
		}
	})
	return service
}

// Lock order is always editor.active, then restore.Mutex. In particular,
// confirmation takes a rollback snapshot without acquiring active twice.
func (s *Studio) beginEditOperation() (*editService, error) {
	return s.lockWorkspace(false)
}

func (s *Studio) lockWorkspace(restoring bool) (*editService, error) {
	editor := s.editor()
	if !editor.active.TryLock() {
		return nil, errors.New("正在处理编辑、收录、备份或恢复，请稍后再试")
	}
	if err := editor.ctx.Err(); err != nil {
		editor.active.Unlock()
		return nil, err
	}
	s.restore.Lock()
	switched, pending := s.restore.switched, s.restore.preview != ""
	s.restore.Unlock()
	if switched {
		editor.active.Unlock()
		return nil, errors.New("已选择新工作区，请重启应用后再操作")
	}
	if pending && !restoring {
		editor.active.Unlock()
		return nil, errors.New("请先确认或取消恢复预览")
	}
	return editor, nil
}
func (e *editService) stop() {
	e.once.Do(func() { e.ctx, e.cancel = context.WithCancel(context.Background()) })
	e.cancel()
	e.active.Lock()
	e.active.Unlock()
}

func (s *Studio) EditIndex() (map[string]editing.Summary, error) {
	return s.editor().store.Index()
}

func (s *Studio) EditState(id string) (editing.State, error) {
	src, e := photos.ForEdit(s.db, id)
	if e != nil {
		return editing.State{}, e
	}
	editor := s.editor()
	state, err := editor.store.State(id)
	state.CheckSource(editor.ctx, src.Copy)
	return state, err
}
func (s *Studio) changeVersion(id, base string, action string, revision int) (editing.State, error) {
	editor, err := s.beginEditOperation()
	if err != nil {
		return editing.State{}, err
	}
	defer editor.active.Unlock()
	src, err := photos.ForEdit(s.db, id)
	if err != nil {
		return editing.State{}, err
	}
	var state editing.State
	if action == "selected" {
		prev, e := editor.store.State(id)
		if e != nil {
			return editing.State{}, e
		}
		if !prev.Available {
			return editing.State{}, errors.New(prev.Message)
		}
		if prev.Active != "" {
			prev.CheckSource(editor.ctx, src.Copy)
			for _, v := range prev.Versions {
				if v.ID == prev.Active && v.SourceMismatch {
					return editing.State{}, errors.New("原片与工程的来源不符，请先核对版本")
				}
			}
			action, base = "resume", prev.Active
		} else {
			action = "start"
		}
	}
	switch action {
	case "finish":
		state, err = editor.store.Finish(editor.ctx, id, base, revision)
	case "resume":
		state, err = editor.store.Resume(editor.ctx, id, base)
	case "start":
		state, err = editor.store.Start(editor.ctx, id, base, src.Extension, src.Name, src.Copy, revision)
	default:
		return state, errors.New("无法识别编辑操作")
	}
	state.CheckSource(editor.ctx, src.Copy)
	return state, err
}
func (s *Studio) StartEdit(id, baseVersion string) (editing.State, error) {
	return s.changeVersion(id, baseVersion, "start", 0)
}
func (s *Studio) EditSelected(id string) (editing.State, error) {
	return s.changeVersion(id, "", "selected", 0)
}
func (s *Studio) ResumeEdit(id, version string) (editing.State, error) {
	return s.changeVersion(id, version, "resume", 0)
}
func (s *Studio) ForkRevision(id, version string, n int) (editing.State, error) {
	if n < 1 {
		return editing.State{}, errors.New("请选择历史记录")
	}
	return s.changeVersion(id, version, "start", n)
}
func (s *Studio) FinishEdit(id, version string) (editing.State, error) {
	return s.changeVersion(id, version, "finish", 0)
}
func (s *Studio) UpdateEdit(id, version string, revision int) (editing.State, error) {
	if revision < 1 {
		return editing.State{}, errors.New("请先收录成片")
	}
	return s.changeVersion(id, version, "finish", revision)
}

func (s *Studio) OpenEditFolder(id, version string) error {
	return s.OpenRevisionFolder(id, version, 0)
}
func (s *Studio) OpenRevisionFolder(id, version string, n int) error {
	if _, err := photos.ForEdit(s.db, id); err != nil {
		return err
	}
	path, e := s.editor().store.Folder(id, version, n)
	if e != nil {
		return e
	}
	return s.app.Env.OpenFileManager(path, false)
}

func (s *Studio) serveEdit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "仅允许查看成片", http.StatusMethodNotAllowed)
		return
	}
	parts := strings.Split(r.URL.Path, "/")
	if len(parts) != 5 || parts[4] != "full" || r.URL.EscapedPath() != r.URL.Path {
		http.NotFound(w, r)
		return
	}
	if _, err := photos.ForEdit(s.db, parts[2]); err != nil {
		http.NotFound(w, r)
		return
	}
	rev := 0
	if raw := r.URL.Query().Get("revision"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n <= 0 || n > 1000000 {
			http.NotFound(w, r)
			return
		}
		rev = n
	}
	s.editor().store.Serve(parts[2], parts[3], rev, w, r)
}
