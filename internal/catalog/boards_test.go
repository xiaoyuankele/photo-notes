package catalog

import (
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestUpgradeSingleCoverAndGallery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "旧图库.db")
	db := openDB(t, path)
	// Emulate a pre-board database with a local cover and an unedited text
	// record. Imported web notes may update its text, never its local images.
	old := entry("old")
	old.Cover = "portrait.jpg"
	_, err := db.Exec(`CREATE TABLE catalog_records (
		seq INTEGER PRIMARY KEY,id TEXT NOT NULL UNIQUE,url TEXT UNIQUE,
		body TEXT NOT NULL,edited INTEGER NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	encoded := encode(t, old)
	if _, err := db.Exec("INSERT INTO catalog_records (id,body,edited) VALUES(?,?,0)", old.ID, string(encoded[1:len(encoded)-1])); err != nil {
		t.Fatal(err)
	}
	if err := Init(db, encode(t, entry("wrong"))); err != nil {
		t.Fatal(err)
	}
	if boards, err := Boards(db); err != nil || boards == nil || len(boards) != 0 {
		t.Fatalf("upgrade missing boards: %v %v", boards, err)
	}
	if got := list(t, db); !reflect.DeepEqual(got, []Record{old}) {
		t.Fatalf("local content changed: %+v", got)
	}
	changed := old
	changed.Title = "拍摄手记"
	changed.Cover = "../bad"
	changed.Images = []string{"other.jpg", "https://example.com/image.jpg"}
	if report, err := Import(db, encode(t, changed)); err != nil || report.Updated != 1 {
		t.Fatalf("text was not updated: %v %v", report, err)
	}
	got := list(t, db)[0]
	if got.Cover != old.Cover || got.Images != nil || got.Title != changed.Title {
		t.Fatalf("foreign media replaced local cover: %+v", got)
	}
	got.Images = []string{"second.jpg", "portrait.jpg", "second.jpg"}
	got, err = Save(db, got)
	if err != nil || got.Cover != "second.jpg" || !slices.Equal(got.Images, []string{"second.jpg", "portrait.jpg"}) {
		t.Fatalf("incorrect gallery: %+v %v", got, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = openDB(t, path)
	if err := Init(db, nil); err != nil {
		t.Fatal(err)
	}
	if report, err := Import(db, encode(t, changed)); err != nil || report.Skipped != 1 || len(report.Conflicts) != 0 {
		t.Fatalf("text-only import disturbed gallery: %+v %v", report, err)
	}
	for _, key := range []string{"", "..", "../no.jpg", "a/../b.png", "https://outside", `C:\other.jpg`} {
		bad := got
		bad.Images = []string{got.Cover, key}
		if _, err = Save(db, bad); err == nil {
			t.Errorf("accepted invalid key %s", key)
		}
	}
	if !reflect.DeepEqual(list(t, db)[0], got) {
		t.Fatal("reopen or failed save lost a local preview")
	}
	got.Images = []string{}
	if cleared, e := Save(db, got); e != nil || cleared.Cover != "" || len(cleared.Images) != 0 || list(t, db)[0].Cover != "" {
		t.Fatalf("empty gallery retained old cover: %+v %v", cleared, e)
	}
}

func TestBoardsOrderAndHierarchy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "资料库.db")
	db := openDB(t, path)
	if err := Init(db, encode(t, entry("a"), entry("b"))); err != nil {
		t.Fatal(err)
	}
	mustSave := func(b Board) Board {
		t.Helper()
		got, err := SaveBoard(db, b)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	root := mustSave(Board{Name: "  人像  "})
	if root.Name != "人像" || root.ID == "" || root.Entries == nil {
		t.Fatalf("not normalized: %+v", root)
	}
	inner := mustSave(Board{Name: "City", Parent: root.ID, Entries: []string{"b", "a", "b"}})
	if !slices.Equal(inner.Entries, []string{"b", "a"}) {
		t.Fatalf("lost entry order: %v", inner)
	}
	leaf := mustSave(Board{Name: "人像", Parent: inner.ID, Entries: []string{"a"}})
	for _, bad := range []Board{
		{Name: " "}, {Name: "人像"}, {Parent: root.ID, Name: "city"},
		{ID: "../x", Name: "A"}, {Name: "A", Parent: "missing"}, {Name: "A", Entries: []string{"missing"}},
		{ID: root.ID, Name: "人像", Parent: root.ID}, {ID: root.ID, Name: "人像", Parent: leaf.ID},
		{ID: inner.ID, Name: "City", Parent: root.ID, Entries: []string{"b", "missing"}},
	} {
		if _, err := SaveBoard(db, bad); err == nil {
			t.Fatalf("invalid board accepted: %+v", bad)
		}
	}
	for _, id := range []string{root.ID, inner.ID, leaf.ID, "missing"} {
		if err := DeleteBoard(db, id); err == nil {
			t.Fatal("deletion unexpectedly succeeded", id)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = openDB(t, path)
	if err := Init(db, nil); err != nil {
		t.Fatal(err)
	}
	if err := ValidateBoards(db); err != nil {
		t.Fatal(err)
	}
	if got, err := Boards(db); err != nil || !reflect.DeepEqual(got, []Board{root, inner, leaf}) {
		t.Fatalf("tree changed: %v %v", got, err)
	}
	inner.Name = "街拍"
	inner.Entries = []string{"a", "b"}
	inner.Parent = ""
	inner = mustSave(inner)
	if err := DeleteBoard(db, root.ID); err != nil {
		t.Fatal(err)
	}
	leaf.Entries = nil
	mustSave(leaf)
	if err := DeleteBoard(db, leaf.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := Boards(db); err != nil || !reflect.DeepEqual(got, []Board{inner}) {
		t.Fatalf("move or reorder failed: %v %v", got, err)
	}
	if len(list(t, db)) != 2 {
		t.Fatal("records removed when deleting a board")
	}
}

func TestValidateBoardRestore(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "restore.db"))
	if err := Init(db, encode(t, entry("a"))); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]any{
		{"group", "same", `["a"]`},
		{"group", "missing", `[]`},
		{" ", "", `[]`},
		{"group", "", `null`},
		{"group", "", `["a","a"]`},
		{"group", "", `["missing"]`},
		{"group", "", `[12]`},
	} {
		if _, err := db.Exec("INSERT OR REPLACE INTO boards VALUES('same',?,?,?)", args...); err != nil {
			t.Fatal(err)
		}
		if err := ValidateBoards(db); err == nil {
			t.Fatalf("accepted corrupted backup %v", args)
		}
	}
}
