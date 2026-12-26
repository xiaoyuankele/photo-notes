package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"photo.local/notes/internal/editing"
	"photo.local/notes/internal/photos"
)

type collectEditor struct {
	*testEditor
	dirty, unknown string
	exited         bool
	rendered       int
	afterRender    func(input, output string)
}

func (p *collectEditor) Unsaved(path string) (bool, error) {
	if p.exited {
		return false, editing.ErrPhotoCraftNotRunning
	}
	if path == p.unknown {
		return false, errors.New("无法确认保存状态")
	}
	return path == p.dirty, nil
}

func (p *collectEditor) Convert(ctx context.Context, input, output string) (string, error) {
	note, err := p.testEditor.Convert(ctx, input, output)
	if filepath.Ext(output) != ".pcraft" {
		p.rendered++
		if p.afterRender != nil {
			p.afterRender(input, output)
		}
	}
	return note, err
}

func collectDraft(t *testing.T, s *Studio, pc *collectEditor, id string, color uint8) (string, string) {
	t.Helper()
	st, err := s.StartEdit(id, "")
	if err != nil || st.OpenFailed {
		t.Fatal(err, st)
	}
	if err = os.WriteFile(pc.opened, synthPNG(t, color), 0600); err != nil {
		t.Fatal(err)
	}
	return st.Active, pc.opened
}

func checkCollect(t *testing.T, s *Studio, item, version string, rev int, want string) CollectItem {
	t.Helper()
	got, err := s.CollectOne(item, version, rev)
	if err != nil || got.Status != want || got.ItemID != item || got.VersionID != version || got.Message == "" {
		t.Fatalf("wanted %s, got %+v, %v", want, got, err)
	}
	return got
}

func checkCollectFile(t *testing.T, path string, want []byte) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, want) {
		t.Fatal("unexpected contents", filepath.Base(path), err)
	}
}

func planVersion(t *testing.T, s *Studio, item, version, want string) CollectItem {
	t.Helper()
	rows, err := s.PlanCollect([]string{item})
	if err == nil {
		for _, row := range rows {
			if row.VersionID == version && row.Status == want {
				return row
			}
		}
	}
	t.Fatalf("expected %s in preview, got %+v, %v", want, rows, err)
	return CollectItem{}
}

func TestCollectMixedSelectionAndRetry(t *testing.T) {
	s, engine, original, a := editFixture(t)
	pc := &collectEditor{testEditor: engine}
	s.editing.store.Engine = pc
	if err := photos.Review(s.db, a, "入选", "眼神", 4); err != nil {
		t.Fatal(err)
	}
	scenes, err := s.Sessions()
	if err != nil || len(scenes) != 1 {
		t.Fatal(err, scenes)
	}
	dir := t.TempDir()
	for _, name := range []string{filepath.Base(original), "no-project.png", "unsupported.NEF", "unselected.png"} {
		if err = os.WriteFile(filepath.Join(dir, name), synthPNG(t, 30), 0600); err != nil {
			t.Fatal(err)
		}
	}
	scene, err := photos.Scan(s.db, dir)
	if err != nil {
		t.Fatal(err)
	}
	items, err := s.Photos(scene.ID)
	if err != nil || len(items) != 4 {
		t.Fatal(err, items)
	}
	ids := map[string]string{}
	for _, item := range items {
		ids[item.Path] = item.ID
	}
	b, c := ids[filepath.Base(original)], ids["unselected.png"]
	va, da := collectDraft(t, s, pc, a, 80)
	vb, db := collectDraft(t, s, pc, b, 90)
	vc, dc := collectDraft(t, s, pc, c, 125)
	checkCollect(t, s, b, vb, 0, "conflict") // no preview yet
	planVersion(t, s, c, vc, "ready")
	pc.dirty = da
	selection := []string{a, b, a, ids["no-project.png"], ids["unsupported.NEF"], "../"}
	rows, err := s.PlanCollect(selection)
	if err != nil || len(rows) != 5 {
		t.Fatal(err, rows)
	}
	for i, want := range []string{"unsaved", "ready", "missing", "unsupported", "missing"} {
		if rows[i].Status != want || rows[i].ItemID == c {
			t.Fatal(rows)
		}
	}
	if rows[1].VersionID != vb || rows[1].Number != 1 || rows[1].Revision != 0 || pc.rendered != 0 {
		t.Fatal(rows, pc.rendered)
	}
	pc.dirty = ""
	checkCollect(t, s, a, va, 0, "conflict") // was dirty at preview
	checkCollect(t, s, c, vc, 0, "conflict") // previous selection only
	checkCollect(t, s, b, va, 0, "conflict")
	checkCollect(t, s, a, "../", 0, "conflict")
	checkCollect(t, s, a, va, -1, "conflict")
	rows, err = s.PlanCollect([]string{a, b})
	if err != nil || len(rows) != 2 || rows[0].Status != "ready" || rows[1].Status != "ready" {
		t.Fatal(rows, err)
	}
	pc.unknown = da
	checkCollect(t, s, a, va, 0, "failed")
	pc.unknown = ""
	if pc.rendered != 0 {
		t.Fatal("rendered unverified draft")
	}
	if got := checkCollect(t, s, b, vb, 0, "saved"); got.Revision != 1 {
		t.Fatal(got)
	}
	pc.failRender = true
	checkCollect(t, s, a, va, 0, "failed")
	checkCollectFile(t, da, synthPNG(t, 80))
	pc.failRender = false
	rows, err = s.PlanCollect([]string{a, b})
	if err != nil || len(rows) != 2 || rows[0].Status != "ready" || rows[1].Status != "unchanged" {
		t.Fatal(err, rows)
	}
	checkCollect(t, s, b, vb, 0, "conflict")
	if rows[1].Message != "已与上次收录一致，本次跳过" {
		t.Fatal(rows[1])
	}
	checkCollect(t, s, b, vb, 1, "conflict")
	checkCollect(t, s, a, va, 0, "saved")
	if pc.rendered != 3 {
		t.Fatal("success was replayed", pc.rendered)
	}
	checkCollectFile(t, filepath.Join(filepath.Dir(da), "saved", "V01.png"), synthPNG(t, 80))
	checkCollectFile(t, filepath.Join(filepath.Dir(db), "saved", "V01.png"), synthPNG(t, 90))
	if _, err := os.Stat(filepath.Join(filepath.Dir(dc), "saved")); !os.IsNotExist(err) {
		t.Fatal("unselected draft touched")
	}
	checkCollectFile(t, original, synthPNG(t, 100))
	checkCollectFile(t, filepath.Join(dir, filepath.Base(original)), synthPNG(t, 30))
	picks, err := s.Photos(scenes[0].ID)
	if err != nil || len(picks) != 1 || picks[0].Mark != "入选" || picks[0].Reason != "眼神" || picks[0].Stars != 4 {
		t.Fatal("pick changed", err, picks)
	}
}

func TestCollectLegacyAndMultipleVersions(t *testing.T) {
	s, engine, _, id := editFixture(t)
	pc := &collectEditor{testEditor: engine}
	s.editing.store.Engine = pc
	v1, draft := collectDraft(t, s, pc, id, 81)
	dir := filepath.Dir(draft)
	planVersion(t, s, id, v1, "ready")
	checkCollect(t, s, id, v1, 0, "saved")
	// Reproduce v0.5.0, before draft labels and revision numbers.
	for _, path := range []string{filepath.Join(dir, "draft.json"), filepath.Join(dir, "saved", "version.json")} {
		b, err := os.ReadFile(path)
		var m map[string]any
		if err != nil || json.Unmarshal(b, &m) != nil {
			t.Fatal("bad fixture", err)
		}
		delete(m, "label")
		delete(m, "revision")
		b, err = json.Marshal(m)
		if err != nil || os.WriteFile(path, b, 0600) != nil {
			t.Fatal("legacy fixture failed", err)
		}
	}
	legacy := filepath.Join(dir, "V01-draft.pcraft")
	if err := os.Rename(draft, legacy); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, synthPNG(t, 82), 0600); err != nil {
		t.Fatal(err)
	}
	st, err := s.ForkRevision(id, v1, 1)
	if err != nil {
		t.Fatal(err)
	}
	v2 := st.Active
	rows, err := s.PlanCollect([]string{id})
	if err != nil || len(rows) != 2 || rows[0].VersionID != v2 || rows[0].Status != "unchanged" ||
		rows[1].VersionID != v1 || rows[1].Status != "ready" || rows[1].Revision != 1 {
		t.Fatal(err, rows)
	}
	if rows[0].Message != "与初始工程一致，本次跳过" {
		t.Fatal(rows[0])
	}
	if err := os.WriteFile(pc.opened, synthPNG(t, 83), 0600); err != nil {
		t.Fatal(err)
	}
	checkCollect(t, s, id, v2, 0, "conflict") // unchanged at preview
	planVersion(t, s, id, v2, "ready")
	checkCollect(t, s, id, v2, 0, "saved")
	checkCollect(t, s, id, v1, 1, "saved")
	checkCollect(t, s, id, v1, 1, "conflict")
	checkCollectFile(t, filepath.Join(dir, "saved", "V01.png"), synthPNG(t, 81))
	checkCollectFile(t, filepath.Join(dir, "saved-000002", "V01.png"), synthPNG(t, 82))
	checkCollectFile(t, filepath.Join(filepath.Dir(pc.opened), "saved", "V02.png"), synthPNG(t, 83))
	if err = os.WriteFile(filepath.Join(dir, "saved", "V01.pcraft"), synthPNG(t, 84), 0600); err != nil {
		t.Fatal(err)
	}
	planVersion(t, s, id, v1, "conflict")
	if err = os.Remove(pc.opened); err != nil {
		t.Fatal(err)
	}
	planVersion(t, s, id, v2, "missing")
}

func TestCollectInterruptedRenderAndRestart(t *testing.T) {
	s, engine, _, id := editFixture(t)
	pc := &collectEditor{testEditor: engine}
	s.editing.store.Engine = pc
	v, draft := collectDraft(t, s, pc, id, 117)
	planVersion(t, s, id, v, "ready")
	pc.afterRender = func(_, _ string) {
		if _, err := s.EditBackupInfo(); err == nil {
			t.Fatal("backup overlapped collection")
		}
		if _, err := s.CollectOne(id, v, 0); err == nil {
			t.Fatal("two simultaneous attempts")
		}
		if _, err := s.prepareRestore("missing.zip"); err == nil || !strings.Contains(err.Error(), "正在处理") {
			t.Fatal("restore entered collection", err)
		}
		s.editing.cancel()
	}
	checkCollect(t, s, id, v, 0, "failed")
	checkCollectFile(t, draft, synthPNG(t, 117))
	files, err := os.ReadDir(filepath.Dir(draft))
	if err != nil || len(files) != 2 {
		t.Fatal("partial result left behind", err, files)
	}
	if err = s.db.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := openStudio(s.data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { next.editing.stop(); next.db.Close() })
	next.restore.root = s.restore.root
	next.editing.store.Engine = pc
	pc.afterRender = nil
	checkCollect(t, next, id, v, 0, "conflict") // a preview cannot survive restart
	planVersion(t, next, id, v, "ready")
	checkCollect(t, next, id, v, 0, "saved")
	checkCollect(t, next, id, v, 0, "conflict")
	checkCollectFile(t, filepath.Join(filepath.Dir(draft), "saved", "V01.png"), synthPNG(t, 117))
}

func TestCollectRechecksDraftAndSource(t *testing.T) {
	s, engine, original, id := editFixture(t)
	pc := &collectEditor{testEditor: engine}
	s.editing.store.Engine = pc
	v, draft := collectDraft(t, s, pc, id, 61)
	planVersion(t, s, id, v, "ready")
	pc.afterRender = func(_, _ string) { pc.dirty = draft }
	checkCollect(t, s, id, v, 0, "unsaved")
	pc.dirty, pc.afterRender = "", nil
	pc.saveDuringRender = true
	planVersion(t, s, id, v, "ready")
	checkCollect(t, s, id, v, 0, "conflict")
	pc.saveDuringRender = false
	checkCollectFile(t, draft, append(synthPNG(t, 61), 0))
	if err := os.WriteFile(draft, synthPNG(t, 62), 0600); err != nil {
		t.Fatal(err)
	}
	planVersion(t, s, id, v, "ready")
	// Simulate an external replacement of this synthetic source during export.
	pc.afterRender = func(_, _ string) {
		if err := os.Chmod(original, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(original, synthPNG(t, 120), 0600); err != nil {
			t.Fatal(err)
		}
	}
	checkCollect(t, s, id, v, 0, "conflict")
	checkCollect(t, s, id, v, 0, "conflict")
	rows, err := s.PlanCollect([]string{id})
	if err != nil || len(rows) != 1 || rows[0].Status != "conflict" || pc.rendered != 3 {
		t.Fatal(err, rows, pc.rendered)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(draft), "saved")); !os.IsNotExist(err) {
		t.Fatal("unsafe publication", err)
	}
}

func TestCollectEditorExitAndInvalidRender(t *testing.T) {
	s, engine, _, id := editFixture(t)
	pc := &collectEditor{testEditor: engine}
	s.editing.store.Engine = pc
	v, draft := collectDraft(t, s, pc, id, 128)
	pc.exited = true
	rows, err := s.PlanCollect([]string{id})
	if err != nil || len(rows) != 1 || rows[0].Status != "failed" || !strings.Contains(rows[0].Message, "从摄影手记") {
		t.Fatal(err, rows)
	}
	checkCollect(t, s, id, v, 0, "conflict")
	if _, err = s.FinishEdit(id, v); err == nil || !strings.Contains(err.Error(), "从摄影手记") || pc.rendered != 0 {
		t.Fatal("editor exit was not blocked", err, pc.rendered)
	}
	pc.exited = false
	planVersion(t, s, id, v, "ready")
	pc.afterRender = func(_, _ string) { pc.exited = true }
	checkCollect(t, s, id, v, 0, "failed")
	pc.exited = false
	pc.afterRender = func(_, output string) {
		if err := os.Truncate(output, int64(len(synthPNG(t, 128)))-1); err != nil {
			t.Fatal(err)
		}
	}
	checkCollect(t, s, id, v, 0, "failed")
	pc.afterRender = func(input, _ string) {
		if err := os.WriteFile(input, synthPNG(t, 129), 0600); err != nil {
			t.Fatal(err)
		}
	}
	checkCollect(t, s, id, v, 0, "conflict")
	checkCollectFile(t, draft, synthPNG(t, 128))
	pc.afterRender = nil
	planVersion(t, s, id, v, "ready")
	checkCollect(t, s, id, v, 0, "saved")
}

func TestCollectRejectsDraftAlias(t *testing.T) {
	s, engine, _, id := editFixture(t)
	pc := &collectEditor{testEditor: engine}
	s.editing.store.Engine = pc
	v, draft := collectDraft(t, s, pc, id, 142)
	planVersion(t, s, id, v, "ready")
	alias := filepath.Join(filepath.Dir(draft), "other.pcraft")
	if err := os.Link(draft, alias); err != nil {
		t.Skip(err)
	}
	checkCollect(t, s, id, v, 0, "failed")
	checkCollectFile(t, alias, synthPNG(t, 142))
	if pc.rendered != 0 {
		t.Fatal("rendered a hard link")
	}
}

func TestCollectHistoryChangedDuringRender(t *testing.T) {
	s, engine, _, id := editFixture(t)
	pc := &collectEditor{testEditor: engine}
	s.editing.store.Engine = pc
	v, draft := collectDraft(t, s, pc, id, 151)
	planVersion(t, s, id, v, "ready")
	checkCollect(t, s, id, v, 0, "saved")
	if err := os.WriteFile(draft, synthPNG(t, 152), 0600); err != nil {
		t.Fatal(err)
	}
	planVersion(t, s, id, v, "ready")
	dir := filepath.Dir(draft)
	pc.afterRender = func(_, _ string) {
		if err := os.WriteFile(filepath.Join(dir, "saved", "V01.pcraft"), synthPNG(t, 153), 0600); err != nil {
			t.Fatal(err)
		}
	}
	checkCollect(t, s, id, v, 1, "conflict")
	checkCollectFile(t, draft, synthPNG(t, 152))
	checkCollectFile(t, filepath.Join(dir, "saved", "V01.png"), synthPNG(t, 151))
	if _, err := os.Stat(filepath.Join(dir, "saved-000002")); !os.IsNotExist(err) {
		t.Fatal("published over damaged history", err)
	}
}

func TestCollectRejectsReplacedDraftAndResult(t *testing.T) {
	s, engine, _, id := editFixture(t)
	pc := &collectEditor{testEditor: engine}
	s.editing.store.Engine = pc
	v, work := collectDraft(t, s, pc, id, 131)
	preview := func() {
		t.Helper()
		rows, err := s.PlanCollect([]string{id})
		if err != nil || len(rows) != 1 || rows[0].Status != "ready" {
			t.Fatal(rows, err)
		}
	}
	preview()
	pc.failRender = true
	checkCollect(t, s, id, v, 0, "failed")
	pc.failRender = false
	if err := os.WriteFile(work, synthPNG(t, 132), 0600); err != nil {
		t.Fatal(err)
	}
	checkCollect(t, s, id, v, 0, "conflict")
	if pc.rendered != 1 {
		t.Fatal("retried using a different draft")
	}
	preview()
	checkCollect(t, s, id, v, 0, "saved")
	output := filepath.Join(filepath.Dir(work), "saved", "V01.png")
	if err := os.WriteFile(output, synthPNG(t, 133), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EditBackupInfo(); err == nil {
		t.Fatal("backed up a substituted result")
	}
	planVersion(t, s, id, v, "conflict")
	checkCollectFile(t, work, synthPNG(t, 132))
}

func TestCollectOnlyCurrentReadyPreviewCanPublish(t *testing.T) {
	s, engine, _, id := editFixture(t)
	pc := &collectEditor{testEditor: engine}
	s.editing.store.Engine = pc
	v, work := collectDraft(t, s, pc, id, 160)
	planVersion(t, s, id, v, "ready")
	if _, err := s.PlanCollect(nil); err != nil {
		t.Fatal(err)
	}
	checkCollect(t, s, id, v, 0, "conflict")
	planVersion(t, s, id, v, "ready")
	checkCollect(t, s, id, v, 1, "conflict")
	// A valid but changed record under the same IDs, revision and draft
	// digest is no longer the history approved by this preview.
	path := filepath.Join(filepath.Dir(work), "draft.json")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString("\n")
	if err = errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
	checkCollect(t, s, id, v, 0, "conflict")
	if pc.rendered != 0 {
		t.Fatal("out-of-scope render")
	}
	planVersion(t, s, id, v, "ready")
	pc.failRender = true
	checkCollect(t, s, id, v, 0, "failed")
	pc.failRender = false
	checkCollect(t, s, id, v, 0, "saved")
	checkCollect(t, s, id, v, 0, "conflict")
	if pc.rendered != 2 {
		t.Fatal("retried successful item")
	}
}
