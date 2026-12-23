package main

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"photo.local/notes/internal/editing"
	"photo.local/notes/internal/photos"
)

type editService struct {
	once   sync.Once
	active sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	store  editing.Store
}

func (s *Studio) editRoot() string {
	root := s.restore.root
	if root == "" {
		root = s.data
	}
	if private, ok := projectPrivate(root); ok {
		return private
	}
	return root
}
func (s *Studio) editDir() string { return filepath.Join(s.editRoot(), "edits") }

func (s *Studio) editor() *editService {
	service := &s.editing
	service.once.Do(func() {
		root := s.editRoot()
		service.ctx, service.cancel = context.WithCancel(context.Background())
		service.store.Dir = filepath.Join(root, "edits")
		if service.store.Engine == nil {
			service.store.Engine = editing.NewPhotoCraft(root)
		}
	})
	return service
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
func (s *Studio) changeVersion(id, base string, finish bool) (editing.State, error) {
	editor := s.editor()
	if !editor.active.TryLock() {
		return editing.State{}, errors.New("正在处理其他版本，请稍后再试")
	}
	defer editor.active.Unlock()
	if err := editor.ctx.Err(); err != nil {
		return editing.State{}, err
	}
	src, err := photos.ForEdit(s.db, id)
	if err != nil {
		return editing.State{}, err
	}
	var state editing.State
	if finish {
		state, err = editor.store.Finish(editor.ctx, id, base)
	} else {
		state, err = editor.store.Start(editor.ctx, id, base, src.Extension, src.Copy)
	}
	state.CheckSource(editor.ctx, src.Copy)
	return state, err
}
func (s *Studio) StartEdit(id, baseVersion string) (editing.State, error) {
	return s.changeVersion(id, baseVersion, false)
}
func (s *Studio) FinishEdit(id, version string) (editing.State, error) {
	return s.changeVersion(id, version, true)
}

func (s *Studio) OpenEditFolder(id, version string) error {
	if _, err := photos.ForEdit(s.db, id); err != nil {
		return err
	}
	path, e := s.editor().store.Folder(id, version)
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
	s.editor().store.Serve(parts[2], parts[3], w, r)
}
