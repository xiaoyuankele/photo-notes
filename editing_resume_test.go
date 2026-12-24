package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type guardedEditor struct {
	*testEditor
	dirty bool
}

func (g *guardedEditor) Unsaved(path string) (bool, error) { return g.dirty && path == g.opened, nil }

func TestResumeLegacyArchive(t *testing.T) {
	s, pc, orig, id := editFixture(t)
	guard := &guardedEditor{testEditor: pc}
	s.editing.store.Engine = guard
	state, err := s.EditSelected(id)
	if err != nil || state.OpenFailed {
		t.Fatal(state, err)
	}
	vid := state.Active
	if !strings.Contains(filepath.Base(pc.opened), "晴日_直出_V01-") {
		t.Fatal("new editor tab missing source label")
	}
	dir := filepath.Dir(pc.opened)
	first := synthPNG(t, 144)
	if err = os.WriteFile(pc.opened, first, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.FinishEdit(id, vid); err != nil {
		t.Fatal(err)
	}
	// Reproduce the complete layout created by v0.5.0 and v0.5.1, including
	// the original V01-draft.pcraft filename and no revision or label fields.
	for _, file := range []string{filepath.Join(dir, "draft.json"), filepath.Join(dir, "saved", "version.json")} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err = json.Unmarshal(data, &m); err != nil {
			t.Fatal(err)
		}
		delete(m, "revision")
		delete(m, "label")
		data, err = json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	old := filepath.Join(dir, "V01-draft.pcraft")
	if err = os.Rename(pc.opened, old); err != nil {
		t.Fatal(err)
	}
	initial := filepath.Join(dir, "saved", "V01.pcraft")
	checkBytes := func(path string, want []byte) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(data, want) {
			t.Fatal("unexpected file change", filepath.Base(path), err)
		}
	}
	v, err := s.ResumeEdit(id, vid)
	if err != nil || v.OpenFailed || v.Active != vid || len(v.Versions) != 1 || v.Versions[0].Revision != 1 || old != pc.opened {
		t.Fatal(err, v)
	}
	if _, err = s.UpdateEdit(id, vid, 1); err == nil {
		t.Fatal("unchanged archive was collected twice")
	}
	newer := synthPNG(t, 213)
	if err = os.WriteFile(old, newer, 0600); err != nil {
		t.Fatal(err)
	}
	guard.dirty = true
	if _, err = s.UpdateEdit(id, vid, 1); err == nil {
		t.Fatal("published a project with unsaved changes")
	}
	guard.dirty = false
	pc.failRender = true
	if _, err = s.UpdateEdit(id, vid, 1); err == nil {
		t.Fatal("unexpected success")
	}
	checkBytes(initial, first)
	pc.failRender = false
	v, err = s.EditSelected(id)
	if err != nil || v.Active != vid || pc.opened != old || len(v.Versions) != 1 {
		t.Fatal(err, v)
	}
	checkBytes(old, newer)
	v, err = s.UpdateEdit(id, vid, 1)
	if err != nil || v.Active != vid || len(v.Versions) != 1 {
		t.Fatal(err, v)
	}
	ver := v.Versions[0]
	if ver.Number != 1 || ver.Revision != 2 || !ver.Ready || len(ver.History) != 1 || ver.History[0].Revision != 1 {
		t.Fatal(ver)
	}
	if _, err = s.UpdateEdit(id, vid, 1); err == nil {
		t.Fatal("stale update succeeded")
	}
	for rev, want := range map[int][]byte{0: newer, 1: first, 2: newer, 3: nil, -1: nil} {
		path := "/edits/" + id + "/" + vid + "/full?revision=" + strconv.Itoa(rev)
		if rev == 0 {
			path = "/edits/" + id + "/" + vid + "/full"
		}
		res := httptest.NewRecorder()
		s.assets(http.NotFoundHandler()).ServeHTTP(res, httptest.NewRequest("GET", path, nil))
		if want == nil && res.Code != 404 || want != nil && (res.Code != 200 || !bytes.Equal(want, res.Body.Bytes())) {
			t.Fatal("revision mix-up", rev, res.Code)
		}
	}
	checkBytes(initial, first)
	if err = os.Remove(old); err != nil {
		t.Fatal(err)
	}
	v, err = s.ResumeEdit(id, vid)
	if err != nil || v.OpenFailed || pc.opened != old {
		t.Fatal(v, err)
	}
	checkBytes(old, newer)
	if err = os.WriteFile(old, []byte("third save"), 0600); err != nil {
		t.Fatal(err)
	}
	checkBytes(filepath.Join(dir, "saved-000002", "V01.pcraft"), newer)
	v, err = s.ForkRevision(id, vid, 1)
	if err != nil || v.Active == vid || len(v.Versions) != 2 || v.Versions[0].Number != 2 {
		t.Fatal(v, err)
	}
	checkBytes(pc.opened, first)
	checkBytes(initial, first)
	checkBytes(orig, synthPNG(t, 100))
}

func TestEditSelectedRetriesOnlyOriginalDraft(t *testing.T) {
	s, pc, orig, id := editFixture(t)
	pc.failOpen = true
	v, err := s.EditSelected(id)
	if err != nil || !v.OpenFailed || v.Warning == "" || len(v.Versions) != 1 {
		t.Fatal(v, err)
	}
	draft := pc.opened
	pc.failOpen = false
	next, err := s.EditSelected(id)
	if err != nil || next.OpenFailed || len(next.Versions) != 1 || next.Active != v.Active || pc.opened != draft {
		t.Fatal(next, err)
	}
	if err = os.Chmod(orig, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(orig, []byte("different"), 0600); err != nil {
		t.Fatal(err)
	}
	pc.opened = ""
	if _, err = s.EditSelected(id); err == nil || pc.opened != "" {
		t.Fatal("unexpected automatic reuse after source changed")
	}
}
