package photos

import (
	"database/sql"
	"errors"
	"fmt"
)

// The selected root may contain additional photos. Require every indexed
// location and size to match, then check known picks and representative files
// by content. Do not read the old root: it may be off-line or from an archive.
func verifyRoot(tx *sql.Tx, s Session, files []entry) error {
	var exists bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM photo_sessions WHERE id=?)", s.ID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return errors.New("找不到需要重新定位的场次")
	}
	available := make(map[string]entry, len(files))
	for _, f := range files {
		available[f.path] = f
	}
	rows, err := tx.Query(`SELECT i.path,i.bytes,COALESCE(h.digest,a.digest,'')
		FROM photo_items i LEFT JOIN photo_pick_hashes h ON h.item_id=i.id
		LEFT JOIN photo_anchors a ON a.item_id=i.id
		WHERE i.session_id=?`, s.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var path, digest string
		var size int64
		if err := rows.Scan(&path, &size, &digest); err != nil {
			return err
		}
		file, ok := available[path]
		if !ok || file.size != size {
			return fmt.Errorf("缺少 %s 或大小不同。请选取保留原有子目录和文件的场次根目录，未更改原关联", path)
		}
		if digest != "" {
			newDigest, e := (source{dir: s.Path, relative: path, size: size, mtime: file.mtime}).digest()
			if e != nil {
				return fmt.Errorf("无法核对 %s，未更改原关联。%w", path, e)
			}
			if newDigest != digest {
				return fmt.Errorf("%s 内容和原记录不同，未更改原关联", path)
			}
		}
	}
	return rows.Err()
}

// Keep a small set of content checks even for sessions with no picks.
// A failed read must not prevent ordinary scanning of accessible metadata.
func updateAnchors(tx *sql.Tx, s Session, files []entry) error {
	if len(files) == 0 {
		return nil
	}
	if _, err := tx.Exec(`DELETE FROM photo_anchors WHERE item_id IN
		(SELECT id FROM photo_items WHERE session_id=?)`, s.ID); err != nil {
		return err
	}
	last := -1
	for _, i := range []int{0, len(files) / 2, len(files) - 1} {
		if i == last {
			continue
		}
		last = i
		file := files[i]
		digest, err := (source{dir: s.Path, relative: file.path, size: file.size, mtime: file.mtime}).digest()
		if err != nil {
			continue
		}
		id := locationID(s.ID + "/" + file.path)
		if _, err := tx.Exec("INSERT INTO photo_anchors(item_id,digest) VALUES(?,?)", id, digest); err != nil {
			return err
		}
	}
	return nil
}
