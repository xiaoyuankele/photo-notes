package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"photo.local/notes/internal/editing"
	"photo.local/notes/internal/photos"
)

func backupCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func restoredStudio(t *testing.T, root string) *Studio {
	t.Helper()
	dir, err := activeWorkspace(root)
	backupCheck(t, err)
	if !strings.HasPrefix(filepath.Base(dir), isolatedPrefix) {
		t.Fatal("not an isolated workspace")
	}
	s := restoreStudio(t, dir)
	s.restore.root = root
	t.Cleanup(s.editing.stop)
	return s
}

func TestEditBackupRoundTrip(t *testing.T) {
	s, pc, original, id := editFixture(t)
	t.Cleanup(s.restore.cleanup)
	before, err := os.Stat(original)
	backupCheck(t, err)
	backupCheck(t, s.Review(id, "入选", "保留眼神", 5))
	v1, err := s.StartEdit(id, "")
	backupCheck(t, err)
	work := pc.opened
	backupCheck(t, os.WriteFile(work, synthPNG(t, 143), 0600))
	_, err = s.FinishEdit(id, v1.Active)
	backupCheck(t, err)
	backupCheck(t, os.WriteFile(work, synthPNG(t, 198), 0600))
	_, err = s.UpdateEdit(id, v1.Active, 1)
	backupCheck(t, err)
	v2, err := s.ForkRevision(id, v1.Active, 1)
	backupCheck(t, err)
	backupCheck(t, os.WriteFile(pc.opened, synthPNG(t, 208), 0600))
	for _, name := range []string{"input.png", "token", "photo-notes-session.json", "preview.thumb", ".collecting-42/V01.pcraft"} {
		path := filepath.Join(filepath.Dir(work), name)
		backupCheck(t, os.MkdirAll(filepath.Dir(path), 0700))
		backupCheck(t, os.WriteFile(path, []byte("never archive"), 0600))
	}
	info, err := s.EditBackupInfo()
	backupCheck(t, err)
	if info.Projects != 4 || info.Results != 2 || info.Bytes == 0 {
		t.Fatal(info)
	}
	tmp := t.TempDir()
	full, err := s.snapshotWithEdits(filepath.Join(tmp, "含编辑.zip"))
	backupCheck(t, err)
	light, err := s.snapshot(filepath.Join(tmp, "轻量.zip"))
	backupCheck(t, err)
	for _, path := range []string{full, light} {
		z, e := zip.OpenReader(path)
		backupCheck(t, e)
		var files, size int64
		for _, f := range z.File {
			if f.Name == "studio.sqlite" || f.Name == manifestName && path == full {
				continue
			}
			if path == light || !editEntryName.MatchString(f.Name) {
				t.Fatal("unexpected private data", f.Name)
			}
			files++
			size += int64(f.UncompressedSize64)
		}
		backupCheck(t, z.Close())
		if path == full && (files != 10 || size != info.Bytes) {
			t.Fatal(files, size, info)
		}
	}
	// Modify the old workspace after backup. Its newer draft and picks must
	// remain intact, without leaking into the restored workspace.
	backupCheck(t, os.WriteFile(work, synthPNG(t, 204), 0600))
	backupCheck(t, s.Review(id, "备选", "当前库", 3))
	p, err := s.prepareRestore(full)
	backupCheck(t, err)
	if !p.HasEdits || p.Projects != info.Projects || p.Results != info.Results || p.Bytes != info.Bytes || p.Photos != 1 {
		t.Fatal(p)
	}
	staged := s.restore.preview
	if _, err := s.CollectOne(id, v1.Active, 2); err == nil {
		t.Fatal("collection during restore preview")
	}
	s.CancelRestore(p.Token)
	if _, err := os.Lstat(staged); !os.IsNotExist(err) {
		t.Fatal("preview leaked")
	}
	p, err = s.prepareRestore(full)
	backupCheck(t, err)
	backupCheck(t, os.Remove(full))
	rollback, err := s.ConfirmRestore(p.Token)
	backupCheck(t, err)
	if _, err = os.Stat(rollback); err != nil {
		t.Fatal(err)
	}
	if _, err = s.UpdateEdit(id, v1.Active, 2); err == nil {
		t.Fatal("wrote into superseded workspace")
	}
	if s.editor().store.Dir != pc.dir {
		t.Fatal("changed the running workspace")
	}

	next := restoredStudio(t, s.data)
	if next.editDir() != filepath.Join(next.data, "edits") || next.editorInstallation() != filepath.Dir(pc.dir) {
		t.Fatal("wrong restored edit or installation path")
	}
	engine := &testEditor{dir: next.editDir()}
	next.editing.store.Engine = engine
	state, err := next.EditState(id)
	backupCheck(t, err)
	if len(state.Versions) != 2 || state.Versions[0].ID != v2.Active || state.Versions[1].ID != v1.Active ||
		state.Versions[1].Revision != 2 || len(state.Versions[1].History) != 1 || !state.Versions[1].History[0].Ready ||
		!state.Versions[1].History[0].Project || !state.Versions[1].SourceMismatch {
		t.Fatal(state)
	}
	entries, err := next.Sessions()
	backupCheck(t, err)
	if len(entries) != 1 || !entries[0].Unlinked {
		t.Fatal("restored original linked without approval", entries)
	}
	verifyPick := func(studio *Studio, mark, reason string, stars int) {
		t.Helper()
		items, e := studio.Photos(entries[0].ID)
		backupCheck(t, e)
		if len(items) != 1 || items[0].ID != id || items[0].Mark != mark || items[0].Stars != stars || items[0].Reason != reason {
			t.Fatal(items)
		}
	}
	verifyPick(next, "入选", "保留眼神", 5)
	verifyPick(s, "备选", "当前库", 3)
	// Relink to a synthetic copy in a clean directory.
	shoot := t.TempDir()
	backupCheck(t, os.WriteFile(filepath.Join(shoot, filepath.Base(original)), synthPNG(t, 100), 0600))
	_, err = photos.Relocate(next.db, entries[0].ID, shoot)
	backupCheck(t, err)
	for _, v := range []struct {
		id    string
		value uint8
	}{{v2.Active, 208}, {v1.Active, 198}} {
		st, e := next.ResumeEdit(id, v.id)
		backupCheck(t, e)
		if st.OpenFailed || filepath.Dir(engine.opened) != filepath.Join(next.editDir(), id, v.id) {
			t.Fatal("resume crossed workspaces", st)
		}
		checkCollectFile(t, engine.opened, synthPNG(t, v.value))
	}
	backupCheck(t, os.WriteFile(engine.opened, synthPNG(t, 209), 0600))
	planVersion(t, next, id, v1.Active, "ready")
	if got := checkCollect(t, next, id, v1.Active, 2, "saved"); got.Revision != 3 {
		t.Fatal(got)
	}
	for n, color := range []uint8{143, 198, 209} {
		dir, e := next.editor().store.Folder(id, v1.Active, n+1)
		backupCheck(t, e)
		checkCollectFile(t, filepath.Join(dir, "V01.png"), synthPNG(t, color))
	}
	verifyPick(next, "入选", "保留眼神", 5)
	checkCollectFile(t, work, synthPNG(t, 204))
	checkCollectFile(t, original, synthPNG(t, 100))
	after, err := os.Stat(original)
	backupCheck(t, err)
	if !after.ModTime().Equal(before.ModTime()) || !os.SameFile(before, after) {
		t.Fatal("original touched")
	}

	p, err = next.prepareRestore(light)
	backupCheck(t, err)
	if p.HasEdits || p.Projects+p.Results != 0 || p.Bytes != 0 {
		t.Fatal(p)
	}
	_, err = next.ConfirmRestore(p.Token)
	backupCheck(t, err)
	empty := restoredStudio(t, s.data)
	index, err := empty.EditIndex()
	backupCheck(t, err)
	if len(index) != 0 || empty.editDir() == next.editDir() || empty.editDir() == s.editDir() {
		t.Fatal("light restore inherited foreign history", index)
	}
	checkCollectFile(t, engine.opened, synthPNG(t, 209))
	checkCollectFile(t, work, synthPNG(t, 204))
	verifyPick(empty, "入选", "保留眼神", 5)
}

func TestLegacyWorkspaceStillUsesOldEdits(t *testing.T) {
	s, pc, _, id := editFixture(t)
	v, err := s.StartEdit(id, "")
	backupCheck(t, err)
	legacy := restoreStudio(t, filepath.Join(s.data, "workspace-1234"))
	legacy.restore.root = s.data
	if legacy.editDir() != pc.dir || legacy.editor().store.Dir != pc.dir {
		t.Fatal("old restored workspace lost its edits")
	}
	state, err := legacy.editor().store.State(id)
	if err != nil || state.Active != v.Active {
		t.Fatal(state, err)
	}
	if _, err = legacy.EditBackupInfo(); err == nil {
		t.Fatal("backed up edits for an absent photo")
	}
}

type backupProbe struct {
	*testEditor
	inspect func(string) (bool, error)
}

func (e *backupProbe) Unsaved(path string) (bool, error) { return e.inspect(path) }

func TestEditBackupRaceAndRetry(t *testing.T) {
	s, pc, _, id := editFixture(t)
	probe := &backupProbe{testEditor: pc}
	s.editing.store.Engine = probe
	v, err := s.StartEdit(id, "")
	backupCheck(t, err)
	path := filepath.Join(t.TempDir(), "retry.zip")
	probe.inspect = func(string) (bool, error) { return true, nil }
	if _, err = s.EditBackupInfo(); err == nil {
		t.Fatal("dirty accepted")
	}
	probe.inspect = func(string) (bool, error) { return false, errors.New("session unknown") }
	if _, err = s.snapshotWithEdits(path); err == nil {
		t.Fatal("unknown session accepted")
	}
	probe.inspect = func(string) (bool, error) { return false, nil }
	_, err = s.EditBackupInfo()
	backupCheck(t, err)
	backupCheck(t, os.WriteFile(pc.opened, synthPNG(t, 141), 0600))
	if _, err = s.snapshotWithEdits(path); err == nil {
		t.Fatal("stale preview")
	}
	_, err = s.EditBackupInfo()
	backupCheck(t, err)
	changed := false
	probe.inspect = func(work string) (bool, error) {
		if _, err := os.Stat(path); err == nil && !changed {
			changed = true
			if _, err := s.CollectOne(id, v.Active, 0); err == nil {
				t.Fatal("collection entered backup")
			}
			if _, err := s.prepareRestore(path); err == nil {
				t.Fatal("restore entered backup")
			}
			backupCheck(t, os.WriteFile(work, synthPNG(t, 149), 0600))
		}
		return false, nil
	}
	if _, err = s.snapshotWithEdits(path); !errors.Is(err, errBackupChanged) || !changed {
		t.Fatal("concurrent save", err)
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("partial archive left on disk", err)
	}
	probe.inspect = func(string) (bool, error) { return false, editing.ErrPhotoCraftNotRunning }
	_, err = s.snapshotWithEdits(path)
	backupCheck(t, err)
	p, err := s.prepareRestore(path)
	backupCheck(t, err)
	working := filepath.Join(s.restore.preview, "edits", id, v.Active, filepath.Base(pc.opened))
	checkCollectFile(t, working, synthPNG(t, 149))
	for _, dest := range []string{working, filepath.Join(s.restore.preview, "studio.sqlite")} {
		content, err := os.ReadFile(dest)
		backupCheck(t, err)
		altered := bytes.Clone(content)
		altered[len(altered)-1] ^= 1
		backupCheck(t, os.WriteFile(dest, altered, 0600))
		if _, err = s.ConfirmRestore(p.Token); !errors.Is(err, errPreviewChanged) {
			t.Fatal("preview tampering", err)
		}
		backupCheck(t, os.WriteFile(dest, content, 0600))
	}
	s.CancelRestore(p.Token)
	checkCollectFile(t, pc.opened, synthPNG(t, 149))
	planVersion(t, s, id, v.Active, "failed")
	checkCollect(t, s, id, v.Active, 0, "conflict")
}

// Use the actual CLI and session path checks without launching a UI. The
// separate managed-tab integration test exercises the GUI's Save operation.
type archiveCLI struct {
	*editing.PhotoCraft
	work string
}

func (e *archiveCLI) Open(path string) error {
	e.work = path
	_, err := e.Unsaved(path)
	return err
}

func TestOfficialEditBackupRoundTrip(t *testing.T) {
	if os.Getenv("PHOTO_NOTES_RUN_EDITOR_TESTS") != "1" || !filepath.IsAbs(os.Getenv("PHOTO_NOTES_PHOTOCRAFT_DIR")) {
		t.Skip("requires verified PhotoCraft CLI and explicit opt-in")
	}
	s, _, original, id := editFixture(t)
	t.Cleanup(s.restore.cleanup)
	attach := func(studio *Studio) *archiveCLI {
		pc := &archiveCLI{PhotoCraft: editing.NewPhotoCraftWithInstall(studio.editRoot(), studio.editorInstallation())}
		studio.editing.store.Engine = pc
		return pc
	}
	pc := attach(s)
	st, err := s.StartEdit(id, "")
	backupCheck(t, err)
	if st.OpenFailed {
		t.Fatal(st.Warning)
	}
	// Replace only the synthetic working document with a second CLI-produced
	// project, as a deterministic stand-in for a saved layer change.
	dir := filepath.Dir(pc.work)
	in, project := filepath.Join(dir, "input.png"), filepath.Join(dir, "new.pcraft")
	backupCheck(t, os.WriteFile(in, synthPNG(t, 135), 0600))
	_, err = pc.Convert(t.Context(), in, project)
	backupCheck(t, err)
	saved, err := os.ReadFile(project)
	backupCheck(t, err)
	backupCheck(t, os.WriteFile(pc.work, saved, 0600))
	planVersion(t, s, id, st.Active, "ready")
	checkCollect(t, s, id, st.Active, 0, "saved")
	info, err := s.EditBackupInfo()
	backupCheck(t, err)
	if info.Projects != 2 || info.Results != 1 {
		t.Fatal(info)
	}
	full, err := s.snapshotWithEdits(filepath.Join(t.TempDir(), "official.zip"))
	backupCheck(t, err)
	p, err := s.prepareRestore(full)
	backupCheck(t, err)
	_, err = s.ConfirmRestore(p.Token)
	backupCheck(t, err)
	next := restoredStudio(t, s.data)
	other := attach(next)
	resumed, err := next.ResumeEdit(id, st.Active)
	backupCheck(t, err)
	if resumed.OpenFailed || other.work == pc.work {
		t.Fatal(resumed)
	}
	if _, err := pc.Unsaved(other.work); err == nil {
		t.Fatal("old editor accepted restored project")
	}
	checkCollectFile(t, other.work, saved)
	render := filepath.Join(filepath.Dir(other.work), "again.png")
	_, err = other.Convert(t.Context(), other.work, render)
	backupCheck(t, err)
	data, err := os.ReadFile(render)
	backupCheck(t, err)
	img, err := png.Decode(bytes.NewReader(data))
	backupCheck(t, err)
	if width := img.Bounds().Dx(); width != 11 {
		t.Fatal(width)
	}
	checkCollectFile(t, pc.work, saved)
	checkCollectFile(t, original, synthPNG(t, 100))
	t.Logf("PhotoCraft CLI project, history, ZIP, isolated restore and re-render: %d projects, %d results, %d edit bytes", p.Projects, p.Results, p.Bytes)
}

func TestEditBackupLimits(t *testing.T) {
	path := "edits/" + strings.Repeat("a", 32) + "/" + strings.Repeat("b", 32) + "/saved/V01.pcraft"
	for _, l := range []backupLimits{{edits: editing.MaxBackupFiles}, {editSize: editing.MaxBackupBytes}} {
		if l.accept(path, 1) == nil {
			t.Fatal("accepted archive past limit")
		}
	}
	var limits backupLimits
	if limits.accept(path, editing.MaxBackupFileSize) != nil || limits.accept(path, editing.MaxBackupFileSize+1) == nil {
		t.Fatal("incorrect single-project bound")
	}
	if limits.accept("studio.sqlite", 500<<20+1) == nil || limits.accept(manifestName, maxManifest+1) == nil {
		t.Fatal("incorrect database or manifest bound")
	}
}
