package photos

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
)

// Hash on first pick only. Reading the compressed bytes avoids decoding pixels.
func (s source) digest() (string, error) {
	f, err := s.open()
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	n, err := io.Copy(hash, f)
	if err != nil {
		return "", err
	}
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if n != s.size || info.Size() != s.size || info.ModTime().UnixNano() != s.mtime {
		return "", errors.New("照片已变动，请重新扫描后再选片")
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

type pickedFile struct {
	size, mtime int64
	digest      string
}

func pickedFiles(tx *sql.Tx, session string) (map[string]pickedFile, error) {
	rows, err := tx.Query(`SELECT i.id,i.bytes,i.mtime,COALESCE(h.digest,'')
		FROM photo_items i LEFT JOIN photo_pick_hashes h ON h.item_id=i.id
		WHERE i.session_id=? AND (i.mark!='未选' OR i.reason!='')`, session)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]pickedFile)
	for rows.Next() {
		var id string
		var old pickedFile
		if err := rows.Scan(&id, &old.size, &old.mtime, &old.digest); err != nil {
			return nil, err
		}
		result[id] = old
	}
	return result, rows.Err()
}

func (old pickedFile) needsReview(current source) bool {
	if old.size != current.size {
		return true
	}
	if old.mtime == current.mtime {
		return false
	}
	// A timestamp change alone is inconclusive, including for offline or
	// pre-migration picks for which the old bytes were never available.
	if old.digest == "" {
		return true
	}
	digest, err := current.digest()
	return err != nil || digest != old.digest
}

// The scan transaction stores the last decision before reusing a location ID.
func archivePick(tx *sql.Tx, id, digest string) error {
	_, err := tx.Exec(`INSERT INTO photo_pick_history(item_id,bytes,mtime,digest,mark,reason)
		SELECT id,bytes,mtime,?,mark,reason FROM photo_items WHERE id=?`, digest, id)
	if err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM photo_pick_hashes WHERE item_id=?", id); err != nil {
		return err
	}
	_, err = tx.Exec("UPDATE photo_items SET mark='未选', reason='' WHERE id=?", id)
	return err
}

func SetPick(db *sql.DB, id, mark, reason string) error {
	switch mark {
	case "未选", "入选", "备选", "暂缓":
	default:
		return errors.New("选片标记无效")
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec("UPDATE photo_items SET mark=?, reason=? WHERE id=?", mark, reason, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return errors.New("找不到这张照片")
	}
	if mark == "未选" && reason == "" {
		if _, err := tx.Exec("DELETE FROM photo_pick_hashes WHERE item_id=?", id); err != nil {
			return err
		}
	} else {
		var s source
		err := tx.QueryRow(`SELECT s.path,i.path,i.bytes,i.mtime FROM photo_items i
			JOIN photo_sessions s ON s.id=i.session_id WHERE i.id=?
			AND NOT EXISTS (SELECT 1 FROM photo_unlinked WHERE session_id=s.id)
			AND NOT EXISTS (SELECT 1 FROM photo_pick_hashes WHERE item_id=i.id)`, id).
			Scan(&s.dir, &s.relative, &s.size, &s.mtime)
		if err == nil {
			// An offline pick can still be saved against a cached preview.
			digest, err := s.digest()
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			if digest != "" {
				if _, err := tx.Exec("INSERT INTO photo_pick_hashes(item_id,digest) VALUES(?,?)", id, digest); err != nil {
					return err
				}
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	if _, err := tx.Exec("UPDATE photo_pick_history SET pending=0 WHERE item_id=? AND pending=1", id); err != nil {
		return err
	}
	return tx.Commit()
}
