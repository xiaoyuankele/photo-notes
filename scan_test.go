package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"photo.local/notes/internal/photos"
)

func waitJob(t *testing.T, s *Studio) ScanState {
	t.Helper()
	select {
	case <-s.scanner.finished:
	case <-time.After(15 * time.Second):
		t.Fatal("scan timed out")
	}
	return s.ScanState()
}

func TestDesktopBackgroundJob(t *testing.T) {
	s := restoreStudio(t, t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "frame.arw"), []byte("no JPEG preview"), 0600); err != nil {
		t.Fatal(err)
	}
	// Hold the sole connection until cancellation so this test doesn't depend on disk speed.
	tx, e := s.db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	job, e := s.beginScan(dir, "", false)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.beginScan(dir, "", false); e == nil {
		t.Fatal("accepted concurrent job")
	}
	s.CancelScan(job.Token)
	tx.Rollback()
	result := waitJob(t, s)
	if !result.Cancelled || result.Session != nil || result.Running {
		t.Fatal(result)
	}
	sessions, e := s.Sessions()
	if e != nil || len(sessions) > 0 {
		t.Fatal(sessions, e)
	}
	_, e = s.beginScan(dir, "", false)
	if e != nil {
		t.Fatal(e)
	}
	s.CancelScan(job.Token)
	result = waitJob(t, s)
	if result.Session == nil || result.Updated != 1 || result.Reused != 0 || result.Running {
		t.Fatal(result)
	}
	wire, _ := json.Marshal(result)
	var m map[string]any
	if e = json.Unmarshal(wire, &m); e != nil || m["updated"] != float64(1) || m["running"] != false {
		t.Fatal(m, e)
	}
	rows, e := s.PhotoPage(result.Session.ID, 0, 24)
	if e != nil || len(rows) != 1 {
		t.Fatal(rows, e)
	}
	if e = s.Review(rows[0].ID, "备选", "只读", 4); e != nil {
		t.Fatal(e)
	}
	if _, e = s.PhotoPage(result.Session.ID, 0, 1001); e == nil {
		t.Fatal("accepted unbounded page")
	}
	_, e = s.StartScan("rescan", result.Session.ID)
	if e != nil {
		t.Fatal(e)
	}
	result = waitJob(t, s)
	if result.Reused != 1 || result.Updated != 0 || result.Session == nil {
		t.Fatal(result)
	}
	s.scanner.stop()
	if _, e = s.beginScan(dir, "", false); e == nil {
		t.Fatal("accepted job after shutdown")
	}
}

func TestWorkspaceRatingsAndV03Upgrade(t *testing.T) {
	dir := t.TempDir()
	s := restoreStudio(t, dir)
	if _, e := s.db.Exec("DROP TABLE photo_metadata;DROP TABLE photo_ratings;DROP TABLE photo_rating_history;DROP INDEX photo_items_by_name"); e != nil {
		t.Fatal(e)
	}
	s.db.Close()
	s = restoreStudio(t, dir)
	files, _ := filepath.Glob(filepath.Join(dir, "升级前-0.3-*.zip"))
	if len(files) != 1 {
		t.Fatal(files)
	}
	preview, e := s.prepareRestore(files[0])
	if e != nil {
		t.Fatal(e)
	}
	s.CancelRestore(preview.Token)
	src := t.TempDir()
	for _, path := range []string{"test.arw", "test.jpg"} {
		if e = os.WriteFile(filepath.Join(src, path), []byte("fixture"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	session, e := photos.Scan(s.db, src)
	if e != nil {
		t.Fatal(e)
	}
	items, e := s.Photos(session.ID)
	if e != nil || len(items) != 2 {
		t.Fatal(items, e)
	}
	if e = s.Review(items[1].ID, "入选", "机内成片", 5); e != nil {
		t.Fatal(e)
	}
	archive, e := s.snapshot(filepath.Join(dir, "restore.zip"))
	if e != nil {
		t.Fatal(e)
	}
	preview, e = s.prepareRestore(archive)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.ConfirmRestore(preview.Token); e != nil {
		t.Fatal(e)
	}
	path, e := activeWorkspace(dir)
	if e != nil {
		t.Fatal(e)
	}
	other := restoreStudio(t, path)
	rows, e := other.Photos(session.ID)
	if e != nil || len(rows) != 2 || rows[1].Stars != 5 || rows[0].Companion != "test.jpg" || rows[1].Reason != "机内成片" {
		t.Fatal(rows, e)
	}
}
