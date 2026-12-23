package photos

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRelocateOfflineSessionPreservesPicksAndReferences(t *testing.T) {
	db, base := testDB(t), t.TempDir()
	_, err := db.Exec(`PRAGMA foreign_keys=ON; CREATE TABLE session_refs(session TEXT PRIMARY KEY REFERENCES photo_sessions(id),ref TEXT NOT NULL)`)
	check(t, err)
	dir := filepath.Join(base, "原始场次")
	target := filepath.Join(base, "新盘", "更名")
	original := picture(t, filepath.Join(dir, "a", "同名.jpg"), false)
	picture(t, filepath.Join(dir, "b", "同名.jpg"), false)
	session, err := Scan(db, dir)
	check(t, err)
	before, err := List(db, session.ID)
	check(t, err)
	_, err = db.Exec("INSERT INTO session_refs VALUES(?,?)", session.ID, "fixture-field")
	check(t, err)
	check(t, SetPick(db, before[0].ID, "入选", "理由"))
	check(t, os.MkdirAll(filepath.Dir(target), 0700))
	check(t, os.Rename(dir, target))
	sessions, err := Sessions(db)
	check(t, err)
	if len(sessions) != 1 || !sessions[0].Offline {
		t.Fatal(sessions)
	}
	if _, err = Rescan(db, session.ID); err == nil {
		t.Fatal("rescan of offline path succeeded")
	}
	// Copying between volumes can change timestamps without changing content.
	stamp := time.Unix(1_500_000_000, 0)
	check(t, os.Chtimes(filepath.Join(target, "a", "同名.jpg"), stamp, stamp))
	picture(t, filepath.Join(target, "新增.png"), true)
	moved, err := Relocate(db, session.ID, target)
	check(t, err)
	if moved.ID != session.ID || moved.Count != 3 || moved.Offline || moved.Unlinked || moved.Name != "更名" {
		t.Fatal(moved)
	}
	rescanned, err := Rescan(db, session.ID)
	check(t, err)
	if rescanned != moved {
		t.Fatal(rescanned)
	}
	reopened, err := Scan(db, target)
	check(t, err)
	if reopened != moved {
		t.Fatal(reopened)
	}
	after, err := List(db, session.ID)
	check(t, err)
	if len(after) != 3 || after[0].ID != before[0].ID || after[0].Reason != "理由" || after[0].Mark != "入选" || after[1].Mark != "未选" {
		t.Fatal(after)
	}
	var ref string
	check(t, db.QueryRow("SELECT ref FROM session_refs WHERE session=?", moved.ID).Scan(&ref))
	if ref != "fixture-field" {
		t.Fatal(ref)
	}
	w := request(db, t.TempDir(), "GET", "/media/"+after[0].ID+"/full")
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), original) {
		t.Fatal("original unavailable or modified")
	}
	// A different shoot can now reuse the old folder without inheriting its IDs.
	picture(t, filepath.Join(dir, "a", "同名.jpg"), false)
	fresh, err := Scan(db, dir)
	check(t, err)
	if fresh.ID == session.ID {
		t.Fatal("old path hijacked the relocated session")
	}
	if _, err = Relocate(db, fresh.ID, target); err == nil {
		t.Fatal("merged with an existing session")
	}
}

func TestRelocateRejectsUnrelatedFolder(t *testing.T) {
	db, dir, wrong := testDB(t), t.TempDir(), t.TempDir()
	data := picture(t, filepath.Join(dir, "sub", "a.png"), true)
	s, err := Scan(db, dir)
	check(t, err)
	items, err := List(db, s.ID)
	check(t, err)
	old := items[0]
	checkPath := func() {
		t.Helper()
		if _, e := Relocate(db, s.ID, wrong); e == nil {
			t.Fatal("accepted an unrelated root")
		}
		sessions, e := Sessions(db)
		check(t, e)
		if len(sessions) != 1 || sessions[0] != s {
			t.Fatalf("changed session despite error: %+v", sessions)
		}
		got, e := List(db, s.ID)
		check(t, e)
		if len(got) != 1 || got[0] != old {
			t.Fatal(got)
		}
	}
	picture(t, filepath.Join(wrong, "a.png"), true)
	checkPath()
	check(t, os.MkdirAll(filepath.Join(wrong, "sub"), 0700))
	bad := filepath.Join(wrong, "sub", "a.png")
	check(t, os.WriteFile(bad, []byte("not the same"), 0600))
	checkPath()
	data[len(data)-1] ^= 1
	check(t, os.WriteFile(bad, data, 0600))
	checkPath()
	if _, err = Relocate(db, "missing-session", dir); err == nil {
		t.Fatal("relocated a nonexistent shoot")
	}
}

func TestUnlinkedSessionRequiresExplicitRelocation(t *testing.T) {
	db, dir, cache := testDB(t), t.TempDir(), t.TempDir()
	picture(t, filepath.Join(dir, "one.jpg"), false)
	s, err := Scan(db, dir)
	check(t, err)
	items, err := List(db, s.ID)
	check(t, err)
	id := items[0].ID
	_, err = db.Exec("INSERT INTO photo_unlinked VALUES (?)", s.ID)
	check(t, err)
	sessions, err := Sessions(db)
	check(t, err)
	if len(sessions) != 1 || !sessions[0].Offline || !sessions[0].Unlinked {
		t.Fatal(sessions)
	}
	for _, kind := range []string{"full", "thumb"} {
		if request(db, cache, "GET", "/media/"+id+"/"+kind).Code != 404 {
			t.Fatal("media request read a restored path")
		}
	}
	if _, err = Rescan(db, s.ID); err == nil {
		t.Fatal("rescan read a restored path")
	}
	if _, err = Scan(db, dir); err == nil {
		t.Fatal("reopening an unlinked folder bypassed location verification")
	}
	check(t, SetPick(db, id, "备选", "离线"))
	var n int
	check(t, db.QueryRow("SELECT COUNT(*) FROM photo_pick_hashes").Scan(&n))
	if n != 0 {
		t.Fatal("offline pick read the original")
	}
	if _, err = Relocate(db, s.ID, t.TempDir()); err == nil {
		t.Fatal("invalid relocation accepted")
	}
	if request(db, cache, "GET", "/media/"+id+"/full").Code != 404 {
		t.Fatal("access after failed relocation")
	}
	linked, err := Relocate(db, s.ID, dir)
	check(t, err)
	if linked != s || request(db, cache, "GET", "/media/"+id+"/full").Code != 200 {
		t.Fatal(linked)
	}
}

func TestEmptyAndLegacyRelocation(t *testing.T) {
	db, dir := testDB(t), t.TempDir()
	s, err := Scan(db, dir)
	check(t, err)
	empty, err := Relocate(db, s.ID, t.TempDir())
	check(t, err)
	if empty.ID != s.ID || empty.Count != 0 {
		t.Fatal(empty)
	}
	picture(t, filepath.Join(dir, "sample.jpg"), false)
	old, err := Scan(db, dir)
	check(t, err)
	_, err = db.Exec("DROP TABLE photo_anchors; DROP TABLE photo_unlinked")
	check(t, err)
	check(t, Init(db))
	newDir := t.TempDir()
	picture(t, filepath.Join(newDir, "sample.jpg"), false)
	legacy, err := Relocate(db, old.ID, newDir)
	check(t, err)
	if legacy.ID != old.ID || legacy.Count != 1 {
		t.Fatal(legacy)
	}
}
