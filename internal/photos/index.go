// Package photos indexes existing shoot directories without writing into them.
package photos

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type Session struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Count    int    `json:"count"`
	Offline  bool   `json:"offline"`
	Unlinked bool   `json:"unlinked"`
}

type Item struct {
	ID             string `json:"id"`
	Path           string `json:"path"`
	Bytes          int64  `json:"bytes"`
	Mark           string `json:"mark"`
	Reason         string `json:"reason"`
	Changed        bool   `json:"changed"`
	PreviousMark   string `json:"previousMark"`
	PreviousReason string `json:"previousReason"`
}

func Init(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS photo_sessions (
			id TEXT PRIMARY KEY, path TEXT NOT NULL UNIQUE, scanned INTEGER NOT NULL
		);
		CREATE TABLE IF NOT EXISTS photo_items (
			id TEXT PRIMARY KEY, session_id TEXT NOT NULL REFERENCES photo_sessions(id),
			path TEXT NOT NULL, bytes INTEGER NOT NULL, mtime INTEGER NOT NULL,
			mark TEXT NOT NULL DEFAULT '未选', reason TEXT NOT NULL DEFAULT '',
			UNIQUE(session_id, path)
		);
		CREATE TABLE IF NOT EXISTS photo_pick_hashes (
			item_id TEXT PRIMARY KEY REFERENCES photo_items(id), digest TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS photo_anchors (
			item_id TEXT PRIMARY KEY REFERENCES photo_items(id), digest TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS photo_unlinked (
			session_id TEXT PRIMARY KEY REFERENCES photo_sessions(id)
		);
		CREATE TABLE IF NOT EXISTS photo_pick_history (
			revision INTEGER PRIMARY KEY, item_id TEXT NOT NULL REFERENCES photo_items(id),
			bytes INTEGER NOT NULL, mtime INTEGER NOT NULL, digest TEXT NOT NULL,
			mark TEXT NOT NULL, reason TEXT NOT NULL, pending INTEGER NOT NULL DEFAULT 1
		);
		CREATE INDEX IF NOT EXISTS photo_history_by_item ON photo_pick_history(item_id,revision);`)
	return err
}

// Item identities are relative to a permanent session ID, including after relocation.
func locationID(path string) string {
	sum := sha256.Sum256([]byte(path))
	return hex.EncodeToString(sum[:16])
}

func supported(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".png":
		return true
	}
	return false
}

func directory(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("请选择照片目录")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" && strings.HasPrefix(filepath.ToSlash(abs), "//") {
		return "", errors.New("请选择本地磁盘上的照片目录")
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("请选择实际目录，不能选择文件、链接或联接")
	}
	return filepath.EvalSymlinks(abs)
}

// Scan collects metadata before taking the database connection. A failed scan
// leaves the previous index intact. Missing files keep their notes and previews.
func Scan(db *sql.DB, dir string) (Session, error) {
	return scan(db, dir, "", false)
}

func Rescan(db *sql.DB, id string) (Session, error) {
	var dir string
	err := db.QueryRow(`SELECT path FROM photo_sessions s WHERE id=?
	    AND NOT EXISTS (SELECT 1 FROM photo_unlinked WHERE session_id=s.id)`, id).Scan(&dir)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, errors.New("请先重新定位原片文件夹")
	}
	if err != nil {
		return Session{}, err
	}
	return scan(db, dir, id, false)
}

// Relocate verifies a user-selected root and switches only the database reference.
func Relocate(db *sql.DB, id, dir string) (Session, error) {
	if id == "" {
		return Session{}, errors.New("请选择需要重新定位的场次")
	}
	return scan(db, dir, id, true)
}

type entry struct {
	path        string
	size, mtime int64
}

func scan(db *sql.DB, dir, id string, relocate bool) (Session, error) {
	path, err := directory(dir)
	if err != nil {
		return Session{}, err
	}
	s := Session{ID: id, Path: path, Name: filepath.Base(path)}
	root, err := os.OpenRoot(path)
	if err != nil {
		return Session{}, err
	}
	defer root.Close()
	var files []entry
	err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// Go 1.26 treats Windows directory junctions as non-directories.
		if !d.Type().IsRegular() || !supported(path) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			files = append(files, entry{path, info.Size(), info.ModTime().UnixNano()})
		}
		return nil
	})
	if err != nil {
		return Session{}, err
	}

	tx, err := db.Begin()
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback()
	var owner string
	err = tx.QueryRow("SELECT id FROM photo_sessions WHERE path=?", path).Scan(&owner)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Session{}, err
	}
	if s.ID == "" {
		s.ID = owner
	}
	if owner != "" && owner != s.ID {
		return Session{}, errors.New("这个目录已有其他场次，请切换场次核对")
	}
	if s.ID == "" {
		s.ID = locationID(rand.Text())
	} else if relocate {
		if err := verifyRoot(tx, s, files); err != nil {
			return Session{}, err
		}
		if _, err = tx.Exec("DELETE FROM photo_unlinked WHERE session_id=?", s.ID); err != nil {
			return Session{}, err
		}
	} else {
		var unlinked bool
		if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM photo_unlinked WHERE session_id=?)", s.ID).Scan(&unlinked); err != nil {
			return Session{}, err
		}
		if unlinked || owner != s.ID {
			return Session{}, errors.New("请在原场次中重新定位文件夹")
		}
	}
	_, err = tx.Exec(`INSERT INTO photo_sessions(id,path,scanned) VALUES(?,?,?)
		ON CONFLICT(id) DO UPDATE SET path=excluded.path,scanned=excluded.scanned`, s.ID, path, time.Now().UnixNano())
	if err != nil {
		return Session{}, err
	}
	previous, err := pickedFiles(tx, s.ID)
	if err != nil {
		return Session{}, err
	}
	stmt, err := tx.Prepare(`INSERT INTO photo_items(id,session_id,path,bytes,mtime) VALUES(?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET bytes=excluded.bytes, mtime=excluded.mtime`)
	if err != nil {
		return Session{}, err
	}
	defer stmt.Close()
	for _, file := range files {
		id := locationID(s.ID + "/" + file.path)
		if old, ok := previous[id]; ok {
			current := source{dir: s.Path, relative: file.path, size: file.size, mtime: file.mtime}
			if old.needsReview(current) {
				if err := archivePick(tx, id, old.digest); err != nil {
					return Session{}, err
				}
			}
		}
		if _, err := stmt.Exec(id, s.ID, file.path, file.size, file.mtime); err != nil {
			return Session{}, err
		}
	}
	if err = updateAnchors(tx, s, files); err != nil {
		return Session{}, err
	}
	if err = tx.QueryRow("SELECT COUNT(*) FROM photo_items WHERE session_id=?", s.ID).Scan(&s.Count); err != nil {
		return Session{}, err
	}
	if err = tx.Commit(); err != nil {
		return Session{}, err
	}
	return s, nil
}

func Sessions(db *sql.DB) ([]Session, error) {
	rows, err := db.Query(`SELECT s.id, s.path, (SELECT COUNT(*) FROM photo_items i WHERE i.session_id=s.id),
		EXISTS(SELECT 1 FROM photo_unlinked WHERE session_id=s.id)
		FROM photo_sessions s ORDER BY s.scanned DESC, s.path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := []Session{}
	for rows.Next() {
		var s Session
		if err := rows.Scan(&s.ID, &s.Path, &s.Count, &s.Unlinked); err != nil {
			return nil, err
		}
		s.Name = filepath.Base(s.Path)
		sessions = append(sessions, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Rows has reached EOF and released the shared connection before disk I/O.
	for i, s := range sessions {
		if s.Unlinked {
			sessions[i].Offline = true
			continue
		}
		path, err := directory(s.Path)
		sessions[i].Offline = err != nil || path != s.Path
	}
	return sessions, nil
}

func List(db *sql.DB, sessionID string) ([]Item, error) {
	rows, err := db.Query(`SELECT i.id,i.path,i.bytes,i.mark,i.reason,
			COALESCE(h.pending,0),COALESCE(h.mark,''),COALESCE(h.reason,'')
		FROM photo_items i LEFT JOIN photo_pick_history h ON h.revision=(
			SELECT MAX(revision) FROM photo_pick_history WHERE item_id=i.id)
		WHERE i.session_id=? ORDER BY i.path COLLATE NOCASE, i.path`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Item{}
	for rows.Next() {
		var item Item
		if err := rows.Scan(&item.ID, &item.Path, &item.Bytes, &item.Mark, &item.Reason,
			&item.Changed, &item.PreviousMark, &item.PreviousReason); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
