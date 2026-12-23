// Package photos indexes existing shoot directories without writing into them.
package photos

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
	Metadata
	Stars          int    `json:"stars"`
	PreviousStars  int    `json:"previousStars"`
	Raw            bool   `json:"raw"`
	Companion      string `json:"companion"`
	Missing        bool   `json:"missing"`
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
		CREATE INDEX IF NOT EXISTS photo_history_by_item ON photo_pick_history(item_id,revision);
		CREATE INDEX IF NOT EXISTS photo_items_by_name ON photo_items(session_id,path COLLATE NOCASE,path);
		CREATE TABLE IF NOT EXISTS photo_metadata (
			item_id TEXT PRIMARY KEY REFERENCES photo_items(id), body TEXT NOT NULL,
			missing INTEGER NOT NULL DEFAULT 0 CHECK(missing IN(0,1)), companion TEXT NOT NULL DEFAULT ''
		);
		CREATE TABLE IF NOT EXISTS photo_ratings (
			item_id TEXT PRIMARY KEY REFERENCES photo_items(id), stars INTEGER NOT NULL CHECK(stars BETWEEN 1 AND 5)
		);
		CREATE TABLE IF NOT EXISTS photo_rating_history (
			revision INTEGER PRIMARY KEY REFERENCES photo_pick_history(revision), stars INTEGER NOT NULL CHECK(stars BETWEEN 1 AND 5)
		);`)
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
	return isRaw(path)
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
	return page(db, sessionID, 0, -1)
}

// ListPage returns a stable page ordered by relative path, including offline
// records. Both companion paths are stored so pairs need not share a page.
func ListPage(db *sql.DB, sessionID string, offset, limit int) ([]Item, error) {
	if offset < 0 || limit < 1 {
		return nil, errors.New("照片分页参数无效")
	}
	return page(db, sessionID, offset, limit)
}

func page(db *sql.DB, sessionID string, offset, limit int) ([]Item, error) {
	rows, err := db.Query(`WITH page AS (
        SELECT id,path,bytes,mark,reason FROM photo_items WHERE session_id=?
        ORDER BY path COLLATE NOCASE,path LIMIT ? OFFSET ?
    )
    SELECT i.id,i.path,i.bytes,i.mark,i.reason,
        COALESCE(h.pending,0), COALESCE(h.mark,''), COALESCE(h.reason,''),
        COALESCE(s.stars,0), COALESCE(p.stars,0),
        COALESCE(m.body,'{}'), COALESCE(m.missing,0), COALESCE(m.companion,'')
    FROM page i LEFT JOIN photo_pick_history h ON h.revision=(
        SELECT MAX(revision) FROM photo_pick_history WHERE item_id=i.id)
    LEFT JOIN photo_metadata m ON m.item_id=i.id
    LEFT JOIN photo_ratings s ON s.item_id=i.id
    LEFT JOIN photo_rating_history p ON p.revision=h.revision
    ORDER BY i.path COLLATE NOCASE,i.path`, sessionID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Item{}
	for rows.Next() {
		var item Item
		var meta []byte
		if err := rows.Scan(&item.ID, &item.Path, &item.Bytes, &item.Mark, &item.Reason,
			&item.Changed, &item.PreviousMark, &item.PreviousReason, &item.Stars, &item.PreviousStars,
			&meta, &item.Missing, &item.Companion); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(meta, &item.Metadata); err != nil {
			return nil, err
		}
		item.Raw = isRaw(item.Path)
		items = append(items, item)
	}
	return items, rows.Err()
}

// ValidateMetadata is for untrusted backup imports, before the new workspace
// becomes active. No access to the original directories is required.
func ValidateMetadata(db *sql.DB) error {
	// SQLite INTEGER affinity alone still accepts fractional REAL values;
	// those would prevent scanning the field into a Go int after restore.
	var invalid bool
	err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM photo_ratings WHERE typeof(stars)!='integer' OR stars NOT BETWEEN 1 AND 5)
	   OR EXISTS(SELECT 1 FROM photo_rating_history WHERE typeof(stars)!='integer' OR stars NOT BETWEEN 1 AND 5)`).Scan(&invalid)
	if err != nil {
		return err
	}
	if invalid {
		return errors.New("备份中存在无效照片星级")
	}
	rows, err := db.Query(`SELECT i.path,m.body,m.missing,m.companion,
        COALESCE(other.companion,''),COALESCE(other.missing,1)
        FROM photo_metadata m JOIN photo_items i ON i.id=m.item_id
        LEFT JOIN photo_items j ON j.session_id=i.session_id AND j.path=m.companion
        LEFT JOIN photo_metadata other ON other.item_id=j.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var path, body, companion, back string
		var missing, otherMissing bool
		if err := rows.Scan(&path, &body, &missing, &companion, &back, &otherMissing); err != nil {
			return err
		}
		var meta Metadata
		decoder := json.NewDecoder(strings.NewReader(body))
		decoder.DisallowUnknownFields()
		if len(body) > 1<<20 || !json.Valid([]byte(body)) || decoder.Decode(&meta) != nil {
			return errors.New("备份中照片元数据格式无效")
		}
		switch meta.Preview {
		case "image", "embedded", "none", "invalid":
		default:
			if !missing || body != "{}" {
				return errors.New("备份中含未知预览类型")
			}
		}
		if companion != "" && (missing || otherMissing || back != path || !isPair(path, companion)) {
			return errors.New("备份中 RAW 与 JPEG 关联无效")
		}
	}
	return rows.Err()
}
