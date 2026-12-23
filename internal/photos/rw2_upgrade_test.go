package photos

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Old releases cached "none" for Panasonic files. Reread only stale RW2
// metadata once, even when a marked and rated item has no stored digest.
func TestRW2ParserUpgradeRetainsSelections(t *testing.T) {
	db := testDB(t)
	dir := t.TempDir()
	raw := rw2Fixture(t, smallJPEG(t, 120, 60))
	for _, name := range []string{"春日.Rw2", "单张.RW2", "损坏.rw2", "其它.RAF", "春日.JPG"} {
		data := raw
		switch name {
		case "春日.JPG":
			data = smallJPEG(t, 110, 50)
		case "损坏.rw2", "其它.RAF":
			data = []byte("not a readable image")
		}
		check(t, os.WriteFile(filepath.Join(dir, name), data, 0600))
	}
	session, err := Scan(db, dir)
	check(t, err)
	var id string
	check(t, db.QueryRow("SELECT id FROM photo_items WHERE path='春日.Rw2'").Scan(&id))
	check(t, Review(db, id, "入选", "保留手记", 5))
	_, err = db.Exec("DELETE FROM photo_pick_hashes WHERE item_id=?", id)
	check(t, err)
	_, err = db.Exec(`UPDATE photo_metadata SET body='{"preview":"none"}' WHERE item_id IN
        (SELECT id FROM photo_items WHERE lower(substr(path,-4))='.rw2')`)
	check(t, err)
	check(t, ValidateMetadata(db))
	for pass := 0; pass < 2; pass++ {
		var progress Progress
		_, err = ScanJob(t.Context(), db, "", session.ID, false, func(p Progress) { progress = p })
		check(t, err)
		want := 3
		if pass == 1 {
			want = 0
		}
		if progress.Updated != want || progress.Reused != 5-want {
			t.Fatalf("pass %d: %+v", pass, progress)
		}
		check(t, ValidateMetadata(db))
		items, err := List(db, session.ID)
		check(t, err)
		if len(items) != 5 {
			t.Fatalf("unexpected file count: %d", len(items))
		}
		for _, it := range items {
			if it.ID == id && (it.Mark != "入选" || it.Reason != "保留手记" || it.Stars != 5 || it.Changed || it.Companion != "春日.JPG") {
				t.Fatalf("selection changed: %+v", it)
			}
			switch it.Path {
			case "春日.Rw2", "单张.RW2":
				if it.Preview != "embedded" || it.RW2Version != rw2Version || it.Captured == "" || it.Camera == "" {
					t.Fatal(it)
				}
			case "损坏.rw2":
				if it.Preview != "none" || it.RW2Version != rw2Version {
					t.Fatal(it)
				}
			default:
				if it.RW2Version != 0 {
					t.Fatal(it)
				}
			}
		}
		var history int
		check(t, db.QueryRow("SELECT COUNT(*) FROM photo_pick_history").Scan(&history))
		if history != 0 {
			t.Fatal("a metadata refresh archived a pick")
		}
	}
	unchanged, err := os.ReadFile(filepath.Join(dir, "春日.Rw2"))
	check(t, err)
	if !bytes.Equal(unchanged, raw) {
		t.Fatal("raw changed")
	}
}
