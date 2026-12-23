package catalog

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
)

// Init creates and seeds the table in a single transaction. An existing table,
// even an empty one, belongs to the user and is never reseeded on launch.
func Init(db *sql.DB, seed []byte) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='catalog_records')`).Scan(&exists); err != nil {
		return err
	}
	// The 0.2 catalogue stores records as JSON, so it needs only the new
	// table, not a rewrite of existing records or their local covers.
	if _, err := tx.Exec(boardSchema); err != nil {
		return err
	}
	if exists {
		return tx.Commit()
	}
	_, err = tx.Exec(`CREATE TABLE catalog_records (
		seq INTEGER PRIMARY KEY,
		id TEXT NOT NULL UNIQUE,
		url TEXT UNIQUE,
		body TEXT NOT NULL,
		edited INTEGER NOT NULL
	)`)
	if err != nil {
		return err
	}
	if len(seed) != 0 {
		records, err := decode(seed)
		if err != nil {
			return err
		}
		if _, err = merge(tx, records, true); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// List returns newest additions first. Edits never reorder existing records.
func List(db *sql.DB) ([]Record, error) {
	rows, err := db.Query("SELECT body FROM catalog_records ORDER BY seq DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Record{}
	for rows.Next() {
		var data []byte
		var r Record
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func put(tx *sql.Tx, r Record, edited bool) error {
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	// NULL permits multiple records without a source URL.
	_, err = tx.Exec(`INSERT INTO catalog_records(id, url, body, edited)
		VALUES (?, NULLIF(?, ''), ?, ?)
		ON CONFLICT(id) DO UPDATE SET url=excluded.url, body=excluded.body, edited=excluded.edited`,
		r.ID, r.URL, string(body), edited)
	return err
}

// Save creates or replaces a complete record. Supplying an existing ID edits it.
func Save(db *sql.DB, r Record) (Record, error) {
	if r.ID == "" {
		r.ID = "ref-" + rand.Text()
	}
	if r.Tags == nil {
		r.Tags = []string{}
	}
	if r.Related == nil {
		r.Related = []string{}
	}
	// An omitted gallery is the old single-cover format. An explicit
	// empty list means the user removed every image, including the cover.
	if r.Images != nil {
		r.Images = distinct(r.Images)
		if len(r.Images) == 0 {
			r.Images, r.Cover = nil, ""
		} else {
			r.Cover = r.Images[0]
		}
	}
	if err := Validate(r); err != nil {
		return Record{}, err
	}
	tx, err := db.Begin()
	if err != nil {
		return Record{}, err
	}
	defer tx.Rollback()
	if r.URL != "" {
		var owner string
		err = tx.QueryRow("SELECT id FROM catalog_records WHERE url=? AND id<>?", r.URL, r.ID).Scan(&owner)
		if err == nil {
			return Record{}, fmt.Errorf("原始链接已被资料 %s 使用", owner)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Record{}, err
		}
	}
	for _, id := range r.Related {
		var found bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM catalog_records WHERE id=?)", id).Scan(&found); err != nil {
			return Record{}, err
		}
		if !found {
			return Record{}, fmt.Errorf("关联资料 %s 不存在", id)
		}
	}
	if err := put(tx, r, true); err != nil {
		return Record{}, err
	}
	if err := tx.Commit(); err != nil {
		return Record{}, err
	}
	return r, nil
}

// Import merges a portable JSON array. Invalid data aborts the transaction,
// while conflicts with local edits are reported without replacing those edits.
func Import(db *sql.DB, data []byte) (ImportReport, error) {
	records, err := decode(data)
	if err != nil {
		return ImportReport{}, err
	}
	tx, err := db.Begin()
	if err != nil {
		return ImportReport{}, err
	}
	defer tx.Rollback()
	report, err := merge(tx, records, false)
	if err != nil {
		return ImportReport{}, err
	}
	if err := tx.Commit(); err != nil {
		return ImportReport{}, err
	}
	return report, nil
}

type stored struct {
	record Record
	edited bool
}

func snapshot(tx *sql.Tx) (map[string]stored, map[string]string, error) {
	rows, err := tx.Query("SELECT body, edited FROM catalog_records")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	existing, owners := make(map[string]stored), make(map[string]string)
	for rows.Next() {
		var body []byte
		var s stored
		if err := rows.Scan(&body, &s.edited); err != nil {
			return nil, nil, err
		}
		if err := json.Unmarshal(body, &s.record); err != nil {
			return nil, nil, err
		}
		existing[s.record.ID] = s
		if s.record.URL != "" {
			owners[s.record.URL] = s.record.ID
		}
	}
	return existing, owners, rows.Err()
}

func merge(tx *sql.Tx, records []Record, seed bool) (ImportReport, error) {
	report := ImportReport{Conflicts: []string{}}
	existing, owners, err := snapshot(tx)
	if err != nil {
		return report, err
	}
	accepted := make(map[string]bool, len(records))
	dependents := make(map[string][]string)
	var missing []string
	for i := range records {
		r := &records[i]
		current, present := existing[r.ID]
		r.Cover = current.record.Cover
		r.Images = current.record.Images
		if present && reflect.DeepEqual(current.record, *r) {
			continue
		}
		if current.edited {
			report.Conflicts = append(report.Conflicts, r.ID+" 本地已编辑或导入，保留当前版本")
			continue
		}
		if owner := owners[r.URL]; owner != "" && owner != r.ID {
			reason := fmt.Sprintf("%s 与 %s 的原始链接重复", r.ID, owner)
			if seed {
				return report, errors.New(reason)
			}
			report.Conflicts = append(report.Conflicts, reason)
			if !present {
				missing = append(missing, r.ID)
			}
			continue
		}
		if r.URL != "" {
			owners[r.URL] = r.ID
		}
		accepted[r.ID] = true
		for _, other := range r.Related {
			dependents[other] = append(dependents[other], r.ID)
		}
	}
	// A skipped new ID may have dependents, including chains of new records.
	// Keep those out too, but retain links to existing, protected records.
	for len(missing) > 0 {
		id := missing[0]
		missing = missing[1:]
		for _, other := range dependents[id] {
			if !accepted[other] {
				continue
			}
			delete(accepted, other)
			report.Conflicts = append(report.Conflicts, fmt.Sprintf("%s 关联的 %s 已跳过", other, id))
			if _, present := existing[other]; !present {
				missing = append(missing, other)
			}
		}
	}
	// Inserting backwards preserves the original order within the batch.
	for i := len(records) - 1; i >= 0; i-- {
		r := records[i]
		if !accepted[r.ID] {
			report.Skipped++
			continue
		}
		for _, target := range r.Related {
			if _, ok := existing[target]; !ok && !accepted[target] {
				return report, fmt.Errorf("%s 关联的资料 %s 不存在", r.ID, target)
			}
		}
		if err := put(tx, r, !seed); err != nil {
			return report, err
		}
		if _, present := existing[r.ID]; present {
			report.Updated++
		} else {
			report.Added++
		}
	}
	return report, nil
}
