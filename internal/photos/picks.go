package photos

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
)

type cancelReader struct {
	ctx context.Context
	io.Reader
}

func (r cancelReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

// Read compressed bytes, never pixels. No DB lock is held during file I/O.
func (s source) digest(ctx context.Context) (string, error) {
	f, err := s.open()
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	n, err := io.Copy(hash, cancelReader{ctx, f})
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

// A changed location keeps the previous rating alongside its mark and note.
func archivePick(tx *sql.Tx, id, digest string) error {
	res, err := tx.Exec(`INSERT INTO photo_pick_history(item_id,bytes,mtime,digest,mark,reason)
    SELECT id,bytes,mtime,?,mark,reason FROM photo_items WHERE id=?`, digest, id)
	if err != nil {
		return err
	}
	revision, err := res.LastInsertId()
	if err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO photo_rating_history(revision,stars)
    SELECT ?,stars FROM photo_ratings WHERE item_id=?`, revision, id); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM photo_ratings WHERE item_id=?", id); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM photo_pick_hashes WHERE item_id=?", id); err != nil {
		return err
	}
	_, err = tx.Exec("UPDATE photo_items SET mark='未选',reason='' WHERE id=?", id)
	return err
}

type pick struct {
	mark, reason string
	stars        int
}

func SetPick(db *sql.DB, id, mark, reason string) error {
	return review(db, id, &pick{mark: mark, reason: reason}, nil)
}
func SetStars(db *sql.DB, id string, stars int) error {
	return review(db, id, nil, &stars)
}
func Review(db *sql.DB, id, mark, reason string, stars int) error {
	return review(db, id, &pick{mark: mark, reason: reason}, &stars)
}

type decision struct {
	source
	pick
	digest   string
	unlinked bool
}
type singleRow interface {
	QueryRow(string, ...any) *sql.Row
}

func readDecision(db singleRow, id string) (decision, error) {
	var d decision
	err := db.QueryRow(`SELECT s.path,i.path,i.bytes,i.mtime,i.mark,i.reason,
     COALESCE(r.stars,0),COALESCE(h.digest,''),u.session_id IS NOT NULL
     FROM photo_items i JOIN photo_sessions s ON s.id=i.session_id
     LEFT JOIN photo_ratings r ON r.item_id=i.id
     LEFT JOIN photo_pick_hashes h ON h.item_id=i.id
     LEFT JOIN photo_unlinked u ON u.session_id=s.id WHERE i.id=?`, id).
		Scan(&d.dir, &d.relative, &d.size, &d.mtime, &d.mark, &d.reason, &d.stars, &d.digest, &d.unlinked)
	if errors.Is(err, sql.ErrNoRows) {
		err = errors.New("找不到这张照片")
	}
	return d, err
}

func review(db *sql.DB, id string, notes *pick, stars *int) error {
	if notes != nil {
		switch notes.mark {
		case "未选", "入选", "备选", "暂缓":
		default:
			return errors.New("选片标记无效")
		}
	}
	if stars != nil && (*stars < 0 || *stars > 5) {
		return errors.New("星级应为 0 至 5")
	}
	old, err := readDecision(db, id)
	if err != nil {
		return err
	}
	digest := ""
	if !old.unlinked && old.digest == "" && ((notes != nil && (notes.mark != "未选" || notes.reason != "")) || (stars != nil && *stars > 0)) {
		digest, err = old.source.digest(context.Background())
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := readDecision(tx, id)
	if err != nil {
		return err
	}
	if current.source != old.source || current.unlinked != old.unlinked {
		return errors.New("照片信息已更新，请重载场次后再选片")
	}
	if notes != nil {
		current.mark, current.reason = notes.mark, notes.reason
		if _, err = tx.Exec("UPDATE photo_items SET mark=?, reason=? WHERE id=?", current.mark, current.reason, id); err != nil {
			return err
		}
	}
	if stars != nil && current.stars != *stars {
		current.stars = *stars
		if current.stars == 0 {
			_, err = tx.Exec("DELETE FROM photo_ratings WHERE item_id=?", id)
		} else {
			_, err = tx.Exec(`INSERT INTO photo_ratings(item_id,stars) VALUES (?,?)
          ON CONFLICT(item_id) DO UPDATE SET stars=excluded.stars`, id, current.stars)
		}
		if err != nil {
			return err
		}
	}
	if current.mark == "未选" && current.reason == "" && current.stars == 0 {
		_, err = tx.Exec("DELETE FROM photo_pick_hashes WHERE item_id=?", id)
	} else if digest != "" && current.digest == "" {
		_, err = tx.Exec("INSERT INTO photo_pick_hashes(item_id,digest) VALUES(?,?)", id, digest)
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE photo_pick_history SET pending=0 WHERE item_id=? AND pending=1", id); err != nil {
		return err
	}
	return tx.Commit()
}
