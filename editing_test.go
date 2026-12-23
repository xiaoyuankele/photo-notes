package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"photo.local/notes/internal/photos"
)

type testEditor struct {
	dir                                             string
	opened                                          string
	missing, failOpen, failRender, saveDuringRender bool
}

func (p *testEditor) Available() error {
	if p.missing {
		return errors.New("未安装 PhotoCraft")
	}
	return nil
}
func (p *testEditor) check(path string) error {
	rel, err := filepath.Rel(p.dir, path)
	if err != nil || !filepath.IsLocal(rel) {
		return errors.New("received original path")
	}
	return nil
}
func (p *testEditor) Open(path string) error {
	if err := p.check(path); err != nil {
		return err
	}
	p.opened = path
	if p.failOpen {
		return errors.New("启动失败")
	}
	return nil
}
func (p *testEditor) Convert(ctx context.Context, in, out string) (string, error) {
	if err := p.check(in); err != nil {
		return "", err
	}
	if err := p.check(out); err != nil {
		return "", err
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		return "", errors.New("output already exists")
	}
	data, err := os.ReadFile(in)
	if err != nil {
		return "", err
	}
	if filepath.Ext(out) == ".pcraft" {
		// Verify a misbehaving program modifying its input still cannot
		// damage the original. Project bytes stand in for a native save.
		if err = os.WriteFile(in, []byte("modified copy"), 0600); err != nil {
			return "", err
		}
	} else {
		if p.failRender {
			return "", errors.New("export failed")
		}
		if p.saveDuringRender {
			_ = os.WriteFile(p.opened, append(data, 0), 0600)
		}
	}
	return "", os.WriteFile(out, data, 0600)
}
func synthPNG(t *testing.T, r uint8) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 11, 18))
	img.Set(2, 5, color.NRGBA{R: r, A: 255})
	var buf bytes.Buffer
	if e := png.Encode(&buf, img); e != nil {
		t.Fatal(e)
	}
	return buf.Bytes()
}
func editFixture(t *testing.T) (*Studio, *testEditor, string, string) {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, "private")
	s, e := openStudio(filepath.Join(root, "workspace"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.editing.stop(); s.db.Close() })
	if e = os.WriteFile(filepath.Join(root, projectFlag), []byte("photo-notes-v1"), 0600); e != nil {
		t.Fatal(e)
	}
	s.restore.root = s.data
	engine := &testEditor{dir: filepath.Join(root, "edits")}
	s.editing.store.Engine = engine
	orig := filepath.Join(base, "晴日 直出.PNG")
	if e = os.WriteFile(orig, synthPNG(t, 100), 0400); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = os.Chmod(orig, 0600) })
	scene, e := photos.Scan(s.db, base)
	if e != nil {
		t.Fatal(e)
	}
	list, e := s.Photos(scene.ID)
	if e != nil || len(list) != 1 {
		t.Fatal(e, len(list))
	}
	return s, engine, orig, list[0].ID
}
func TestEditWorkflow(t *testing.T) {
	s, pc, original, id := editFixture(t)
	before, _ := os.Stat(original)
	engineState, e := s.EditState(id)
	if e != nil || !engineState.Available || len(engineState.Versions) != 0 {
		t.Fatal(e, engineState)
	}
	if e = s.SetPick(id, "入选", "眼神"); e != nil {
		t.Fatal(e)
	}
	a, e := s.StartEdit(id, "")
	if e != nil || len(a.Versions) != 1 || a.Versions[0].SourceMismatch || a.Versions[0].Ready {
		t.Fatal(e, a)
	}
	draft := pc.opened
	if _, e = s.FinishEdit(id, a.Active); e == nil {
		t.Fatal("unsaved draft collected")
	}
	if st, e := s.StartEdit(id, a.Active); e != nil || st.Active != a.Active || pc.opened != draft {
		t.Fatal("resume", st, e)
	}
	edited := synthPNG(t, 170)
	if e = os.WriteFile(draft, edited, 0600); e != nil {
		t.Fatal(e)
	}
	pc.failRender = true
	if _, e = s.FinishEdit(id, a.Active); e == nil {
		t.Fatal("expected failed render")
	}
	pc.failRender = false
	pc.saveDuringRender = true
	if _, e = s.FinishEdit(id, a.Active); e == nil {
		t.Fatal("concurrent save not detected")
	}
	pc.saveDuringRender = false
	if e = os.WriteFile(draft, edited, 0600); e != nil {
		t.Fatal(e)
	}
	saved, e := s.FinishEdit(id, a.Active)
	if e != nil || !saved.Versions[0].Ready || !saved.Versions[0].Archived {
		t.Fatal(e, saved)
	}
	if _, e = s.FinishEdit(id, a.Active); e == nil {
		t.Fatal("overwrote collected result")
	}
	if e = os.WriteFile(draft, []byte("late save"), 0600); e != nil {
		t.Fatal(e)
	}
	b, e := s.StartEdit(id, a.Active)
	if e != nil || len(b.Versions) != 2 || b.Versions[0].Number != 2 || b.Active == a.Active {
		t.Fatal(e, b)
	}
	if data, e := os.ReadFile(pc.opened); e != nil || !bytes.Equal(data, edited) {
		t.Fatal("derived from mutable draft")
	}
	scene, e := s.Sessions()
	if e != nil || len(scene) != 1 {
		t.Fatal(scene, e)
	}
	if v, e := s.Rescan(scene[0].ID); e != nil || v.Count != 1 {
		t.Fatal("output reindexed", v, e)
	}
	if _, e = photos.ScanExcept(t.Context(), s.db, filepath.Dir(pc.opened), "", false, nil, pc.dir); e == nil {
		t.Fatal("scanned version tree")
	}
	list, e := s.Photos(scene[0].ID)
	if e != nil || list[0].Mark != "入选" || list[0].Reason != "眼神" {
		t.Fatal("pick changed", list, e)
	}
	after, e := os.Stat(original)
	if e != nil || !after.ModTime().Equal(before.ModTime()) || !os.SameFile(before, after) {
		t.Fatal("original modified", e)
	}
	data, e := os.ReadFile(original)
	if e != nil || !bytes.Equal(data, synthPNG(t, 100)) {
		t.Fatal("original bytes changed", e)
	}
	pc.missing = true
	counts, e := s.EditIndex()
	if e != nil || counts[id].Drafts != 1 || counts[id].Results != 1 {
		t.Fatal("incorrect edit counts", counts, e)
	}
	loaded, e := s.EditState(id)
	if e != nil || loaded.Available || !loaded.Versions[1].Ready || loaded.Active != b.Active {
		t.Fatal(loaded, e)
	}
	url := "/edits/" + id + "/" + a.Active + "/full"
	for path, want := range map[string]int{url: 200, url + "/draft.json": 404, strings.Replace(url, a.Active, b.Active, 1): 404, strings.Replace(url, "/full", "/project", 1): 404, strings.Replace(url, a.Active, "..", 1): 404} {
		res := httptest.NewRecorder()
		s.assets(http.NotFoundHandler()).ServeHTTP(res, httptest.NewRequest("GET", path, nil))
		if res.Code != want || want == 200 && (!bytes.Equal(res.Body.Bytes(), edited) || res.Header().Get("Content-Type") != "image/png") {
			t.Fatal(path, res.Code)
		}
	}
	res := httptest.NewRecorder()
	s.assets(http.NotFoundHandler()).ServeHTTP(res, httptest.NewRequest("PUT", url, nil))
	if res.Code != 405 {
		t.Fatal("accepted write")
	}
}

func TestEditSourceAndDraftProtection(t *testing.T) {
	s, pc, path, id := editFixture(t)
	if _, err := s.StartEdit(id, "../"); err == nil {
		t.Fatal("invalid ID")
	}
	pc.failOpen = true
	v, e := s.StartEdit(id, "")
	if e != nil || v.Warning == "" || !v.Versions[0].Project {
		t.Fatal(e, v)
	}
	pc.failOpen = false
	if e = os.Chmod(path, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, append(synthPNG(t, 11), 0), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = s.StartEdit(id, ""); e == nil {
		t.Fatal("copied stale source")
	}
	scenes, _ := s.Sessions()
	if _, e = s.Rescan(scenes[0].ID); e != nil {
		t.Fatal(e)
	}
	state, e := s.EditState(id)
	if e != nil || !state.Versions[0].SourceMismatch {
		t.Fatal("same path, other content", state, e)
	}
	if e = os.Remove(path); e != nil {
		t.Fatal(e)
	}
	state, e = s.StartEdit(id, v.Active)
	if e != nil || !state.Versions[0].SourceMismatch {
		t.Fatal("resume offline", state, e)
	}
	if e = os.Remove(pc.opened); e != nil {
		t.Fatal(e)
	}
	if _, e = s.FinishEdit(id, v.Active); e == nil {
		t.Fatal("collected a missing project")
	}
	if _, e = s.StartEdit(id, v.Active); e == nil {
		t.Fatal("opened a missing project")
	}
}

func TestEditRefusesLinks(t *testing.T) {
	s, pc, path, id := editFixture(t)
	if e := os.Symlink(filepath.Dir(path), pc.dir); e != nil {
		t.Skip(e)
	}
	if _, e := s.StartEdit(id, ""); e == nil {
		t.Fatal("followed linked edits folder")
	}
}
