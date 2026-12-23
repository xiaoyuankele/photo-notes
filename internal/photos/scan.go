package photos

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Progress struct {
	Phase   string `json:"phase"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Updated int    `json:"updated"`
	Reused  int    `json:"reused"`
}

// The callback runs synchronously. Keep it inexpensive; it must not acquire
// a DB connection while the writer is publishing the new index.
type reporter struct {
	Progress
	last time.Time
	emit func(Progress)
}

func (r *reporter) tick(phase string, done, total int) {
	if r.emit == nil {
		return
	}
	if phase != r.Phase || done == total && total > 0 || done == 1 || time.Since(r.last) > 80*time.Millisecond {
		r.Phase, r.Done, r.Total = phase, done, total
		r.emit(r.Progress)
		r.last = time.Now()
	}
}

func Scan(db *sql.DB, dir string) (Session, error) {
	return ScanJob(context.Background(), db, dir, "", false, nil)
}
func Rescan(db *sql.DB, id string) (Session, error) {
	return ScanJob(context.Background(), db, "", id, false, nil)
}
func Relocate(db *sql.DB, id, dir string) (Session, error) {
	return ScanJob(context.Background(), db, dir, id, true, nil)
}

type indexed struct {
	size, mtime                     int64
	id, digest, anchor, companion   string
	picked, metadata, missing, seen bool
}

type entry struct {
	path, id        string
	size, mtime     int64
	old             *indexed
	body            []byte
	companion, hash string
}

func (f entry) source(dir string) source {
	return source{dir: dir, relative: f.path, size: f.size, mtime: f.mtime}
}
func (f entry) unchanged() bool {
	return f.old != nil && f.old.size == f.size && f.old.mtime == f.mtime
}

// A stale reader version means metadata needs refreshing, not that the
// underlying file changed. Keep entry.unchanged independent of the parser
// so rereading an old RW2 never archives a decision or resets a rating.
func loadIndex(ctx context.Context, db *sql.DB, id string) (map[string]*indexed, error) {
	rows, err := db.QueryContext(ctx, `SELECT i.id,i.path,i.bytes,i.mtime,
    CASE WHEN lower(substr(i.path,-4))='.rw2' THEN
       CASE WHEN json_valid(m.body) THEN coalesce(json_extract(m.body,'$.rw2Version'),0)>=? ELSE 0 END
       ELSE m.item_id IS NOT NULL END,
    COALESCE(m.missing,0),COALESCE(m.companion,''),
    (i.mark!='未选' OR i.reason!='' OR r.stars IS NOT NULL),
    COALESCE(h.digest,''),COALESCE(a.digest,'')
    FROM photo_items i LEFT JOIN photo_metadata m ON m.item_id=i.id
    LEFT JOIN photo_ratings r ON r.item_id=i.id
    LEFT JOIN photo_pick_hashes h ON h.item_id=i.id
    LEFT JOIN photo_anchors a ON a.item_id=i.id
    WHERE i.session_id=?`, rw2Version, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	prior := make(map[string]*indexed)
	for rows.Next() {
		var path string
		old := new(indexed)
		if err := rows.Scan(&old.id, &path, &old.size, &old.mtime, &old.metadata, &old.missing,
			&old.companion, &old.picked, &old.digest, &old.anchor); err != nil {
			return nil, err
		}
		prior[path] = old
	}
	return prior, rows.Err()
}

// Resolve a session before walking. A restored session cannot be visited until
// the user has explicitly selected a new root and its contents are verified.
func resolve(ctx context.Context, db *sql.DB, dir, id string, relocate bool) (Session, int64, error) {
	var scanned int64
	if relocate && (id == "" || dir == "") {
		return Session{}, 0, errors.New("请选择需重新定位的场次及目录")
	}
	if id != "" {
		var root string
		var blocked bool
		err := db.QueryRowContext(ctx, `SELECT path,scanned,EXISTS(SELECT 1 FROM photo_unlinked WHERE session_id=s.id)
     FROM photo_sessions s WHERE id=?`, id).Scan(&root, &scanned, &blocked)
		if errors.Is(err, sql.ErrNoRows) {
			return Session{}, 0, errors.New("找不到需要扫描的场次")
		}
		if err != nil {
			return Session{}, 0, err
		}
		if !relocate {
			if blocked || dir != "" && dir != root {
				return Session{}, 0, errors.New("请在原场次中重新定位文件夹")
			}
			dir = root
		}
	}
	path, err := directory(dir)
	if err != nil {
		return Session{}, 0, err
	}
	var owner string
	var saved int64
	var blocked bool
	err = db.QueryRowContext(ctx, `SELECT id,scanned,EXISTS(SELECT 1 FROM photo_unlinked WHERE session_id=s.id)
   FROM photo_sessions s WHERE path=?`, path).Scan(&owner, &saved, &blocked)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Session{}, 0, err
	}
	if owner != "" && id != "" && owner != id {
		return Session{}, 0, errors.New("这个目录已有其他场次，请切换场次核对")
	}
	if !relocate && (blocked || id != "" && owner != id) {
		return Session{}, 0, errors.New("请在原场次中重新定位文件夹")
	}
	if id == "" {
		id, scanned = owner, saved
		if id == "" {
			id = locationID(rand.Text())
		}
	}
	return Session{ID: id, Path: path, Name: filepath.Base(path)}, scanned, nil
}

func listFiles(ctx context.Context, s Session, prior map[string]*indexed, r *reporter, skip string) ([]entry, error) {
	root, err := os.OpenRoot(s.Path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	files := make([]entry, 0, len(prior))
	r.tick("枚举文件", 0, 0)
	err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if skip != "" && d.IsDir() && strings.EqualFold(skip, path) {
			return fs.SkipDir
		}
		if !d.Type().IsRegular() || !supported(path) || strings.HasPrefix(d.Name(), "._") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		f := entry{path: path, size: info.Size(), mtime: info.ModTime().UnixNano(), old: prior[path]}
		if f.old != nil {
			f.id = f.old.id
			f.old.seen = true
		} else {
			f.id = locationID(s.ID + "/" + path)
		}
		files = append(files, f)
		r.tick("枚举文件", len(files), 0)
		return nil
	})
	return files, err
}

func jpegFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg":
		return true
	}
	return false
}
func groupKey(path string) string {
	dir, file := filepath.Split(path)
	return dir + strings.ToLower(strings.TrimSuffix(file, filepath.Ext(file)))
}
func isPair(a, b string) bool {
	return ((isRaw(a) && jpegFile(b)) || (isRaw(b) && jpegFile(a))) && groupKey(a) == groupKey(b)
}
func pairFiles(files []entry) {
	// Pair only one-to-one candidates; never merge cards' folders, PNGs,
	// ambiguous stems or missing images. The two underlying IDs stay distinct.
	type pair struct {
		raw, jpeg *entry
		ambiguous bool
	}
	seen := make(map[string]pair)
	for i := range files {
		f := &files[i]
		key := groupKey(f.path)
		p := seen[key]
		switch {
		case isRaw(f.path):
			p.ambiguous = p.ambiguous || p.raw != nil
			p.raw = f
		case jpegFile(f.path):
			p.ambiguous = p.ambiguous || p.jpeg != nil
			p.jpeg = f
		default:
			continue
		}
		seen[key] = p
	}
	for _, p := range seen {
		if !p.ambiguous && p.raw != nil && p.jpeg != nil {
			p.raw.companion = p.jpeg.path
			p.jpeg.companion = p.raw.path
		}
	}
}

// ScanJob prepares disk reads outside a transaction, and commits all changes
// together. Failures or cancellation leave the preceding index untouched.
func ScanJob(ctx context.Context, db *sql.DB, dir, id string, relocate bool, progress func(Progress)) (Session, error) {
	return ScanExcept(ctx, db, dir, id, relocate, progress, "")
}

// ScanExcept excludes the app-managed edit tree, even during a rescan.
func ScanExcept(ctx context.Context, db *sql.DB, dir, id string, relocate bool, progress func(Progress), managed string) (Session, error) {
	s, scanned, err := resolve(ctx, db, dir, id, relocate)
	if err != nil {
		return Session{}, err
	}
	prior, err := loadIndex(ctx, db, s.ID)
	if err != nil {
		return Session{}, err
	}
	r := reporter{emit: progress}
	skip, err := editSubtree(s.Path, managed)
	if err != nil {
		return Session{}, err
	}
	files, err := listFiles(ctx, s, prior, &r, skip)
	if err != nil {
		return Session{}, err
	}
	if relocate {
		for path, old := range prior {
			if !old.seen {
				return Session{}, fmt.Errorf("缺少 %s，请核对目录，原关联未改变", path)
			}
		}
	}
	pairFiles(files)
	if err := inspectChanges(ctx, s.Path, files, relocate, &r); err != nil {
		return Session{}, err
	}
	sampled := anchors(ctx, s.Path, files)
	if err := ctx.Err(); err != nil {
		return Session{}, err
	}
	r.tick("写入索引", 0, len(files))
	if err = publish(ctx, db, &s, scanned, relocate, files, prior, sampled, &r); err != nil {
		return Session{}, err
	}
	r.tick("完成", len(files), len(files))
	return s, nil
}

// Only changed files and relocation checks go through workers. Each worker
// owns one entry at a time. The caller serialises progress notifications and
// waits for all outstanding reads before returning, even after cancellation.
func inspectChanges(ctx context.Context, dir string, files []entry, relocate bool, r *reporter) error {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	var changed []*entry
	for i := range files {
		f := &files[i]
		if !relocate && f.unchanged() && f.old.metadata && !f.old.missing {
			r.Reused++
		} else {
			changed = append(changed, f)
		}
	}
	r.tick("读取元数据", r.Reused, len(files))
	workers := min(4, runtime.GOMAXPROCS(0), len(changed))
	if workers == 0 {
		return ctx.Err()
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	done := make(chan bool, workers)
	for range workers {
		wg.Go(func() {
			for ctx.Err() == nil {
				i := int(next.Add(1)) - 1
				if i >= len(changed) {
					return
				}
				f := changed[i]
				if err := f.inspect(ctx, dir, relocate); err != nil {
					stop(err)
					return
				}
				done <- f.body != nil
			}
		})
	}
	go func() { wg.Wait(); close(done) }()
	for updated := range done {
		if updated {
			r.Updated++
		} else {
			r.Reused++
		}
		r.tick("读取元数据", r.Updated+r.Reused, len(files))
	}
	return context.Cause(ctx)
}

func (f *entry) inspect(ctx context.Context, dir string, relocate bool) error {
	if relocate && f.old != nil {
		if err := verifyFile(ctx, dir, f, f.old); err != nil {
			return err
		}
	}
	if f.unchanged() && f.old.metadata && !f.old.missing {
		return nil
	}
	meta := inspectFile(ctx, dir, f.path)
	if err := ctx.Err(); err != nil {
		return err
	}
	body, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	f.body = body
	if !f.unchanged() && f.old != nil && f.old.picked && f.hash == "" && f.old.digest != "" && f.old.size == f.size {
		f.hash, _ = f.source(dir).digest(ctx)
	}
	return ctx.Err()
}
