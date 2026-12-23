package photos

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// No file reads here. A concurrent star/mark can be added while metadata is
// extracted; check the latest decision in the transaction before invalidating it.
func publish(ctx context.Context, db *sql.DB, s *Session, scanned int64, relocate bool,
	files []entry, prior map[string]*indexed, sampled map[string]string, r *reporter) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var last int64
	err = tx.QueryRow("SELECT scanned FROM photo_sessions WHERE id=?", s.ID).Scan(&last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if last != scanned {
		return errors.New("场次已由其他扫描更新，请重新扫描")
	}
	if relocate {
		// Newly marked photos may require a content check that did not
		// happen against the new location. Do not silently relocate them.
		rows, err := tx.Query(`SELECT i.path,h.digest FROM photo_items i
        JOIN photo_pick_hashes h ON h.item_id=i.id WHERE i.session_id=?`, s.ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var path, digest string
			if err = rows.Scan(&path, &digest); err != nil {
				rows.Close()
				return err
			}
			if old := prior[path]; old == nil || old.digest != digest {
				rows.Close()
				return errors.New("定位期间选片已更改，请重新定位")
			}
		}
		if err = rows.Err(); err != nil {
			return err
		}
		if _, err = tx.Exec("DELETE FROM photo_unlinked WHERE session_id=?", s.ID); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`INSERT INTO photo_sessions(id,path,scanned) VALUES(?,?,?)
   ON CONFLICT(id) DO UPDATE SET path=excluded.path,scanned=excluded.scanned`, s.ID, s.Path, time.Now().UnixNano())
	if err != nil {
		return err
	}

	item, err := tx.Prepare(`INSERT INTO photo_items(id,session_id,path,bytes,mtime) VALUES(?,?,?,?,?)
   ON CONFLICT(id) DO UPDATE SET bytes=excluded.bytes,mtime=excluded.mtime`)
	if err != nil {
		return err
	}
	defer item.Close()
	meta, err := tx.Prepare(`INSERT INTO photo_metadata(item_id,body,missing,companion) VALUES(?,?,0,?)
   ON CONFLICT(item_id) DO UPDATE SET body=excluded.body,missing=0,companion=excluded.companion`)
	if err != nil {
		return err
	}
	defer meta.Close()
	for i, f := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !f.unchanged() {
			if f.old != nil {
				current, err := readDecision(tx, f.id)
				if err != nil {
					return err
				}
				picked := current.stars > 0 || current.mark != "未选" || current.reason != ""
				if picked && (current.digest == "" || current.digest != f.hash) {
					if err = archivePick(tx, f.id, current.digest); err != nil {
						return err
					}
				}
			}
			if _, err = item.Exec(f.id, s.ID, f.path, f.size, f.mtime); err != nil {
				return err
			}
		}
		if f.body != nil {
			if _, err = meta.Exec(f.id, string(f.body), f.companion); err != nil {
				return err
			}
		} else if f.old.companion != f.companion {
			if _, err = tx.Exec("UPDATE photo_metadata SET companion=? WHERE item_id=?", f.companion, f.id); err != nil {
				return err
			}
		}
		r.tick("写入索引", i+1, len(files))
	}
	for _, old := range prior {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !old.seen && !old.missing {
			_, err = tx.Exec(`INSERT INTO photo_metadata(item_id,body,missing) VALUES(?,'{}',1)
        ON CONFLICT(item_id) DO UPDATE SET missing=1,companion=''`, old.id)
			if err != nil {
				return err
			}
		}
		if old.anchor != "" && sampled[old.id] == "" {
			if _, err = tx.Exec("DELETE FROM photo_anchors WHERE item_id=?", old.id); err != nil {
				return err
			}
		}
	}
	for id, digest := range sampled {
		_, err = tx.Exec(`INSERT INTO photo_anchors(item_id,digest) VALUES(?,?)
     ON CONFLICT(item_id) DO UPDATE SET digest=excluded.digest WHERE digest!=excluded.digest`, id, digest)
		if err != nil {
			return err
		}
	}
	if err = tx.QueryRow("SELECT COUNT(*) FROM photo_items WHERE session_id=?", s.ID).Scan(&s.Count); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return tx.Commit()
}
