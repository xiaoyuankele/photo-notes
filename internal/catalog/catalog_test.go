package catalog

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func openDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func entry(id string, related ...string) Record {
	return Record{ID: id, Type: "作品", Title: "题名 " + id, Author: "摄影师",
		Tags: []string{"直出", "春天"}, Related: append([]string{}, related...), Note: "原笔记",
		Practice: "换个机位", Why: "目光朝向画面之外", Favorite: "1"}
}

func encode(t *testing.T, rows ...Record) []byte {
	t.Helper()
	b, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func list(t *testing.T, db *sql.DB) []Record {
	t.Helper()
	rows, err := List(db)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestSeedSaveReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "人像 资料.db")
	db := openDB(t, path)
	seed, err := os.ReadFile("../../examples/library.json")
	if err != nil {
		t.Fatal(err)
	}
	var expected []Record
	if err := json.Unmarshal(seed, &expected); err != nil || len(expected) == 0 {
		t.Fatalf("invalid project seed: %v", err)
	}
	if err := Init(db, seed); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(list(t, db), expected) {
		t.Fatal("seed order or fields changed")
	}
	expected[0].Why = "我的第一条手记"
	expected[0].Cover = "covers/portrait-01.jpg"
	expected[0].Favorite = "0"
	if _, err := Save(db, expected[0]); err != nil {
		t.Fatal(err)
	}
	added, err := Save(db, Record{Title: "访谈", Type: "文献", Author: "老师"})
	if err != nil || added.ID == "" || added.Tags == nil || added.Related == nil {
		t.Fatalf("save: %+v %v", added, err)
	}
	last, err := Save(db, entry("my_work", added.ID))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = openDB(t, path)
	if err := Init(db, seed); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(list(t, db), append([]Record{last, added}, expected...)) {
		t.Fatal("reopening lost a local change, local cover, or display order")
	}
}

func TestSaveValidation(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "catalog.db"))
	a := entry("a")
	a.URL = "https://example.org/a"
	if err := Init(db, encode(t, a)); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Record){
		func(r *Record) { r.ID = "bad name" },
		func(r *Record) { r.Author = " " },
		func(r *Record) { r.Title = "" },
		func(r *Record) { r.Type = "摄影" },
		func(r *Record) { r.Related = []string{"b"} },
		func(r *Record) { r.Related = []string{"missing"} },
		func(r *Record) { r.URL = a.URL },
		func(r *Record) { r.URL = "https://host:99999/photo" },
		func(r *Record) { r.URL = "https:///path" },
		func(r *Record) { r.URL = "file:///x" },
		func(r *Record) { r.EvidenceURL = "javascript:alert(1)" },
		func(r *Record) { r.EvidenceURL = "https://x y.org/" },
		func(r *Record) { r.Favorite = "true" },
		func(r *Record) { r.Cover = "../other.jpg" },
		func(r *Record) { r.Cover = `C:\private\portrait.jpg` },
	} {
		r := entry("b")
		change(&r)
		if _, err := Save(db, r); err == nil {
			t.Errorf("unexpected save: %+v", r)
		}
	}
	if !reflect.DeepEqual(list(t, db), []Record{a}) {
		t.Fatal("failed saves polluted the catalog")
	}
}

func TestImportMerge(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "catalog.db"))
	a, b, c := entry("a", "b"), entry("b", "a"), entry("c")
	a.URL = "https://example.org/a"
	if err := Init(db, encode(t, a, b, c)); err != nil {
		t.Fatal(err)
	}
	local := a
	local.Note = "本机笔记"
	local.Cover = "cache/one.jpg"
	if _, err := Save(db, local); err != nil {
		t.Fatal(err)
	}
	b.Why = "从旧网页带回来的想法"
	b.Cover = "../../outside"
	first, next := entry("first", "next"), entry("next", "a")
	first.Cover = "https://example.org/foreign.jpg"
	duplicate := entry("duplicate")
	duplicate.URL = a.URL
	data := encode(t, a, b, c, first, next, duplicate, entry("linked", "duplicate"), entry("chain", "linked"))
	report, err := Import(db, append([]byte{0xef, 0xbb, 0xbf}, data...))
	if err != nil {
		t.Fatal(err)
	}
	if report.Added != 2 || report.Updated != 1 || report.Skipped != 5 || len(report.Conflicts) != 4 {
		t.Fatalf("wrong counts: %+v", report)
	}
	if !strings.Contains(strings.Join(report.Conflicts, " "), "duplicate") {
		t.Fatal("no explanation for URL collision")
	}
	b.Cover, first.Cover = "", ""
	want := []Record{first, next, local, b, c}
	if got := list(t, db); !reflect.DeepEqual(got, want) {
		t.Fatalf("merge lost relationships, order, notes or local cover: %+v", got)
	}
	report, err = Import(db, encode(t, want...))
	if err != nil || report.Skipped != len(want) || len(report.Conflicts) != 0 {
		t.Fatalf("identical reimport: %+v %v", report, err)
	}
	b.Note = "另一个版本"
	report, err = Import(db, encode(t, b))
	if err != nil || len(report.Conflicts) != 1 || !reflect.DeepEqual(list(t, db), want) {
		t.Fatalf("imported note was overwritten: %+v %v", report, err)
	}
}

func TestAtomicFailure(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "catalog.db"))
	broken := encode(t, entry("bad", "missing"), entry("inserted_first"))
	if err := Init(db, broken); err == nil {
		t.Fatal("unexpected seed success")
	}
	a := entry("a")
	if err := Init(db, encode(t, a)); err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{
		broken, encode(t, a, a), []byte("null"), []byte(`{"records":[]}`),
		[]byte(`[{"id":"b","type":"作者","title":"T","author":"A","tags":[null],"related":[]}]`),
		[]byte(`[{"id":"b","type":"作者","title":"T","author":"A","tags":[],"related":[],"why":null}]`),
		[]byte(`[{"id":"b","type":"作者","title":"T","author":"A","tags":[],"related":[],"url":"file:///a"}]`),
	} {
		report, err := Import(db, data)
		if err == nil || report.Added != 0 || report.Updated != 0 {
			t.Fatalf("failure must not report saved records: %+v %v", report, err)
		}
		if !reflect.DeepEqual(list(t, db), []Record{a}) {
			t.Fatal("failed import left partial changes")
		}
	}
}
