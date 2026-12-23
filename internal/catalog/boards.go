package catalog

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const boardSchema = `CREATE TABLE IF NOT EXISTS boards (
	id TEXT PRIMARY KEY NOT NULL,
	name TEXT NOT NULL,
	parent TEXT NOT NULL DEFAULT '',
	entries TEXT NOT NULL,
	UNIQUE(parent, name)
)`

// Board is both a folder and an ordered list of references. The same
// catalogue record can belong to several boards without duplicating media.
type Board struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Parent  string   `json:"parent"`
	Entries []string `json:"entries"`
}

func distinct(keys []string) []string {
	seen := make(map[string]bool, len(keys))
	items := make([]string, 0, len(keys))
	for _, key := range keys {
		if !seen[key] {
			seen[key] = true
			items = append(items, key)
		}
	}
	return items
}

// Read the tables on one connection, including when validating a restored DB.
type boardReader interface {
	Query(string, ...any) (*sql.Rows, error)
}

func readBoards(q boardReader) ([]Board, error) {
	rows, err := q.Query("SELECT id, name, parent, entries FROM boards ORDER BY rowid")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Board{}
	for rows.Next() {
		var b Board
		var entries []byte
		if err := rows.Scan(&b.ID, &b.Name, &b.Parent, &entries); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(entries, &b.Entries); err != nil || b.Entries == nil {
			return nil, fmt.Errorf("灵感板「%s」的资料列表无效", b.Name)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func Boards(db *sql.DB) ([]Board, error) {
	return readBoards(db)
}

// Check references in the proposed final state. A board's parent may appear
// later in storage order. A linear walk handles deeply nested imports.
func validateTree(boards []Board) error {
	parents := make(map[string]string, len(boards))
	names := make(map[[2]string]bool, len(boards))
	for _, b := range boards {
		if !validID.MatchString(b.ID) || b.Name == "" || b.Name != strings.TrimSpace(b.Name) || strings.ContainsRune(b.Name, 0) {
			return errors.New("灵感板编号或名称无效")
		}
		if _, ok := parents[b.ID]; ok {
			return fmt.Errorf("重复的灵感板编号 %s", b.ID)
		}
		key := [2]string{b.Parent, strings.ToLower(b.Name)}
		if names[key] {
			return fmt.Errorf("同一层已存在灵感板「%s」", b.Name)
		}
		names[key] = true
		parents[b.ID] = b.Parent
	}
	done := map[string]bool{"": true}
	for _, b := range boards {
		id := b.ID
		var chain []string
		for !done[id] {
			parent, ok := parents[id]
			if !ok {
				return fmt.Errorf("找不到上级灵感板 %s", id)
			}
			if len(chain) == len(boards) {
				return errors.New("不能把灵感板移到自己或自己的子分组下")
			}
			chain = append(chain, id)
			id = parent
		}
		for _, key := range chain {
			done[key] = true
		}
	}
	return nil
}

// ValidateBoards checks a database before recovery. Older snapshots do not
// have this table and should be upgraded with Init before invoking it.
func ValidateBoards(db *sql.DB) error {
	boards, err := Boards(db)
	if err != nil {
		return err
	}
	if err := validateTree(boards); err != nil {
		return err
	}
	rows, err := db.Query("SELECT id FROM catalog_records")
	if err != nil {
		return err
	}
	defer rows.Close()
	known := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		known[id] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, b := range boards {
		seen := map[string]bool{}
		for _, id := range b.Entries {
			if !known[id] || seen[id] {
				return fmt.Errorf("灵感板「%s」的资料 %s 不存在或出现多次", b.Name, id)
			}
			seen[id] = true
		}
	}
	return nil
}

func SaveBoard(db *sql.DB, b Board) (Board, error) {
	if b.ID == "" {
		b.ID = "board-" + rand.Text()
	}
	b.Name = strings.TrimSpace(b.Name)
	b.Entries = distinct(b.Entries)
	tx, err := db.Begin()
	if err != nil {
		return Board{}, err
	}
	defer tx.Rollback()
	boards, err := readBoards(tx)
	if err != nil {
		return Board{}, err
	}
	others := boards[:0]
	for _, old := range boards {
		if old.ID != b.ID {
			others = append(others, old)
		}
	}
	if err := validateTree(append(others, b)); err != nil {
		return Board{}, err
	}
	data, err := json.Marshal(b.Entries)
	if err != nil {
		return Board{}, err
	}
	// One lookup query, even when the board holds hundreds of entries.
	var missing string
	err = tx.QueryRow(`SELECT j.value FROM json_each(?) AS j
		LEFT JOIN catalog_records AS r ON r.id=j.value
		WHERE r.id IS NULL LIMIT 1`, string(data)).Scan(&missing)
	if err == nil {
		return Board{}, fmt.Errorf("灵感板引用的资料 %s 不存在", missing)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Board{}, err
	}
	_, err = tx.Exec(`INSERT INTO boards(id,name,parent,entries) VALUES(?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name,parent=excluded.parent,entries=excluded.entries`,
		b.ID, b.Name, b.Parent, string(data))
	if err != nil {
		return Board{}, err
	}
	if err := tx.Commit(); err != nil {
		return Board{}, err
	}
	return b, nil
}

func DeleteBoard(db *sql.DB, id string) error {
	result, err := db.Exec(`DELETE FROM boards WHERE id=? AND entries='[]'
		AND NOT EXISTS(SELECT 1 FROM boards WHERE parent=?)`, id, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return errors.New("仅能删除存在且不含资料或子分组的空灵感板")
	}
	return err
}
