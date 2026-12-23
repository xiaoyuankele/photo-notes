package photos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestScanReusePairsAndPages(t *testing.T) {
	db := testDB(t)
	dir := t.TempDir()
	jpg := picture(t, filepath.Join(dir, "同组", "A.JPEG"), false)
	for _, name := range []string{"同组/a.NEF", "同组/a.png", "不同/b.cr3", "同组/b.jpg", "同组/c.jpg", "同组/c.dng", "同组/c.arw", "同组/d.cr2", "同组/d.jpg", "同组/d.jpeg", "同组/._a.jpg"} {
		path := filepath.Join(dir, name)
		check(t, os.MkdirAll(filepath.Dir(path), 0700))
		check(t, os.WriteFile(path, []byte("invalid"), 0600))
	}
	var p Progress
	scan := func() Session {
		t.Helper()
		s, e := ScanJob(context.Background(), db, dir, "", false, func(x Progress) { p = x })
		check(t, e)
		if p.Phase != "完成" || p.Done != p.Total || p.Updated+p.Reused != p.Total {
			t.Fatal(p)
		}
		check(t, ValidateMetadata(db))
		return s
	}
	s := scan()
	if p.Updated != 11 || p.Reused != 0 || s.Count != 11 {
		t.Fatal(s, p)
	}
	assertPair := func(missing bool) {
		t.Helper()
		all, err := List(db, s.ID)
		check(t, err)
		if len(all) != 11 {
			t.Fatal(all)
		}
		var pages []Item
		for offset := 0; offset <= 12; offset += 3 {
			part, err := ListPage(db, s.ID, offset, 3)
			check(t, err)
			if len(part) > 3 {
				t.Fatal("page too long")
			}
			pages = append(pages, part...)
		}
		if !slices.Equal(pages, all) {
			t.Fatal("pages must reproduce List exactly")
		}
		for _, it := range all {
			want := ""
			if !missing {
				if it.Path == "同组/A.JPEG" {
					want = "同组/a.NEF"
				}
				if it.Path == "同组/a.NEF" {
					want = "同组/A.JPEG"
				}
			}
			if it.Companion != want || it.Missing != (missing && it.Path == "同组/A.JPEG") || it.Raw != isRaw(it.Path) {
				t.Fatal(it, want)
			}
			if it.Path == "同组/A.JPEG" && it.Preview != "image" {
				t.Fatal(it)
			}
			if it.Path == "同组/b.jpg" && it.Preview != "invalid" {
				t.Fatal(it)
			}
			encoded, err := json.Marshal(it)
			check(t, err)
			var wire map[string]any
			check(t, json.Unmarshal(encoded, &wire))
			for _, key := range []string{"preview", "camera", "captured", "lens", "aperture", "iso", "focal", "shutter", "raw", "companion", "missing", "stars", "previousStars"} {
				if _, ok := wire[key]; !ok {
					t.Fatalf("missing wire field %q", key)
				}
			}
		}
	}
	assertPair(false)
	if _, err := ListPage(db, s.ID, -1, 2); err == nil {
		t.Fatal("negative offset")
	}
	if _, err := ListPage(db, s.ID, 0, 0); err == nil {
		t.Fatal("invalid limit")
	}
	scan()
	if p.Reused != 11 || p.Updated != 0 {
		t.Fatal(p)
	}
	check(t, os.Remove(filepath.Join(dir, "同组", "A.JPEG")))
	scan()
	assertPair(true)
	if p.Reused != 10 || p.Updated != 0 {
		t.Fatal(p)
	}
	check(t, os.WriteFile(filepath.Join(dir, "同组", "A.JPEG"), jpg, 0600))
	scan()
	assertPair(false)
	if p.Reused != 10 || p.Updated != 1 {
		t.Fatal(p)
	}
	_, err := db.Exec(`UPDATE photo_metadata SET companion='wrong' WHERE companion!=''`)
	check(t, err)
	if ValidateMetadata(db) == nil {
		t.Fatal("invalid pair accepted")
	}
	scan()
	_, err = db.Exec(`UPDATE photo_metadata SET body='{"other":"bad"}'`)
	check(t, err)
	if ValidateMetadata(db) == nil {
		t.Fatal("unrecognised metadata accepted")
	}
}

func TestCancelAndRollback(t *testing.T) {
	db := testDB(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "one.jpg")
	content := picture(t, path, false)
	s, err := Scan(db, dir)
	check(t, err)
	first, err := List(db, s.ID)
	check(t, err)
	check(t, Review(db, first[0].ID, "入选", "取景", 4))
	before, err := List(db, s.ID)
	check(t, err)
	check(t, os.WriteFile(path, append(content, 1), 0600))
	check(t, os.WriteFile(filepath.Join(dir, "two.jpg"), content, 0600))
	for _, phase := range []string{"枚举文件", "读取元数据", "写入索引"} {
		ctx, cancel := context.WithCancel(context.Background())
		_, err := ScanJob(ctx, db, "", s.ID, false, func(p Progress) {
			if p.Phase == phase && p.Done >= 1 {
				cancel()
			}
		})
		cancel()
		if !errors.Is(err, context.Canceled) {
			t.Fatal(phase, err)
		}
		after, err := List(db, s.ID)
		check(t, err)
		if !reflect.DeepEqual(before, after) {
			t.Fatal("cancel left partial changes", phase, before, after)
		}
	}
	_, err = Rescan(db, s.ID)
	check(t, err)
	after, err := List(db, s.ID)
	check(t, err)
	if len(after) != 2 || !after[0].Changed || after[0].PreviousStars != 4 || after[0].PreviousMark != "入选" || after[0].PreviousReason != "取景" {
		t.Fatal(after)
	}
}

func TestRatingsIndependentAndAtomic(t *testing.T) {
	db, dir := testDB(t), t.TempDir()
	path := filepath.Join(dir, "one.jpg")
	data := picture(t, path, false)
	s, err := Scan(db, dir)
	check(t, err)
	load := func() Item {
		t.Helper()
		items, err := List(db, s.ID)
		check(t, err)
		if len(items) != 1 {
			t.Fatal(items)
		}
		return items[0]
	}
	id := load().ID
	check(t, Review(db, id, "备选", "手势", 3))
	_, err = db.Exec("UPDATE photo_ratings SET stars=2.5 WHERE item_id=?", id)
	check(t, err)
	if ValidateMetadata(db) == nil {
		t.Fatal("restored a fractional star rating")
	}
	_, err = db.Exec("UPDATE photo_ratings SET stars=3 WHERE item_id=?", id)
	check(t, err)
	check(t, ValidateMetadata(db))
	for _, n := range []int{-1, 6} {
		if Review(db, id, "入选", "更改", n) == nil || SetStars(db, id, n) == nil {
			t.Fatal(n)
		}
	}
	if Review(db, id, "错误", "更改", 5) == nil || SetStars(db, "missing", 2) == nil {
		t.Fatal("invalid request succeeded")
	}
	it := load()
	if it.Stars != 3 || it.Mark != "备选" || it.Reason != "手势" {
		t.Fatal(it)
	}
	check(t, SetStars(db, id, 5))
	if it := load(); it.Stars != 5 || it.Mark != "备选" || it.Reason != "手势" {
		t.Fatal(it)
	}
	check(t, SetPick(db, id, "未选", ""))
	if it := load(); it.Stars != 5 || it.Mark != "未选" || it.Reason != "" {
		t.Fatal(it)
	}
	check(t, os.Chtimes(path, time.Unix(1_310_000_000, 0), time.Unix(1_310_000_000, 0)))
	_, err = Rescan(db, s.ID)
	check(t, err)
	if it := load(); it.Stars != 5 || it.Changed {
		t.Fatal(it)
	}
	data[8] ^= 0x02
	check(t, os.WriteFile(path, data, 0600))
	_, err = Rescan(db, s.ID)
	check(t, err)
	if it := load(); !it.Changed || it.Stars != 0 || it.PreviousStars != 5 {
		t.Fatal(it)
	}
	check(t, SetStars(db, id, 0))
	if it := load(); it.Changed || it.PreviousStars != 5 {
		t.Fatal(it)
	}
}

func TestScanReadersAndLegacyMigration(t *testing.T) {
	db, dir := testDB(t), t.TempDir()
	path := filepath.Join(dir, "test.jpg")
	picture(t, path, false)
	s, err := Scan(db, dir)
	check(t, err)
	list, err := List(db, s.ID)
	check(t, err)
	check(t, Review(db, list[0].ID, "入选", "保留旧判断", 0))
	_, err = db.Exec("DROP TABLE photo_metadata;DROP TABLE photo_ratings;DROP TABLE photo_rating_history;DROP INDEX photo_items_by_name")
	check(t, err)
	check(t, Init(db))
	var last Progress
	_, err = ScanJob(context.Background(), db, "", s.ID, false, func(p Progress) {
		last = p
		if p.Phase == "读取元数据" {
			if _, e := List(db, s.ID); e != nil {
				t.Fatal(e)
			}
		}
	})
	check(t, err)
	if last.Updated != 1 || last.Reused != 0 {
		t.Fatal(last)
	}
	rows, err := List(db, s.ID)
	check(t, err)
	if rows[0].Reason != "保留旧判断" || rows[0].Preview != "image" || rows[0].Changed {
		t.Fatal(rows)
	}
	// Repeated scans must not reparse or rewrite even invalid existing files.
	var changes int64
	check(t, db.QueryRow("SELECT total_changes()").Scan(&changes))
	_, err = Rescan(db, s.ID)
	check(t, err)
	var next int64
	check(t, db.QueryRow("SELECT total_changes()").Scan(&next))
	if next-changes != 1 {
		t.Fatalf("warm scan rewrote more than the session: %d", next-changes)
	}
}

func TestSyntheticScanTimings(t *testing.T) {
	if testing.Short() {
		t.Skip("synthetic timing run")
	}
	db, dir := testDB(t), t.TempDir()
	data := picture(t, filepath.Join(dir, "0000.jpg"), false)
	const n = 500
	for i := 1; i < n; i++ {
		check(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("%04d.jpg", i)), data, 0600))
	}
	for pass := 0; pass < 2; pass++ {
		start := time.Now()
		var last Progress
		s, err := ScanJob(context.Background(), db, dir, "", false, func(x Progress) { last = x })
		check(t, err)
		scanned := time.Since(start)
		start = time.Now()
		items, err := ListPage(db, s.ID, 0, 24)
		check(t, err)
		t.Logf("pass=%d n=%d updated=%d reused=%d scan=%v database_page24=%v", pass, n, last.Updated, last.Reused, scanned, time.Since(start))
		if len(items) != 24 || s.Count != n || last.Reused != n*pass {
			t.Fatal(last)
		}
	}
}
