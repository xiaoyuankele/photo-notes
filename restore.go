package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"photo.local/notes/internal/catalog"
	"photo.local/notes/internal/photos"
)

// The running process keeps its open database. On confirmation, a small
// pointer selects a different directory for the NEXT process. Never replace
// live SQLite files (especially when a WAL or a second instance exists).
const (
	activePointer  = "active-workspace"
	isolatedPrefix = "workspace-v2-"
)

var workspaceName = regexp.MustCompile(`^workspace-(v2-)?[0-9]+$`)

type restoreState struct {
	sync.Mutex
	root     string
	preview  string
	bundle   *restoreBundle
	token    string
	switched bool
}

type RestorePreview struct {
	Token    string `json:"token"`
	Records  int    `json:"records"`
	Sessions int    `json:"sessions"`
	Photos   int    `json:"photos"`
	Covers   int    `json:"covers"`
	Boards   int    `json:"boards"`
	HasEdits bool   `json:"hasEdits"`
	Projects int    `json:"projects"`
	Results  int    `json:"results"`
	Bytes    int64  `json:"bytes"`
}

func activeWorkspace(root string) (string, error) {
	marker := filepath.Join(root, activePointer)
	stat, e := os.Lstat(marker)
	if errors.Is(e, os.ErrNotExist) {
		return root, nil
	}
	if e != nil {
		return "", e
	}
	if !stat.Mode().IsRegular() || stat.Size() > 128 {
		return "", errors.New("工作区指针无效，原数据库已保留")
	}
	data, e := os.ReadFile(marker)
	if e != nil {
		return "", e
	}
	if !workspaceName.Match(data) {
		return "", errors.New("无法识别当前工作区，未改动原数据库")
	}
	dir := filepath.Join(root, string(data))
	return dir, checkRestoredDir(dir)
}

func checkRestoredDir(dir string) error {
	info, e := os.Lstat(dir)
	if e != nil || !info.IsDir() {
		return errors.New("恢复目录不可用，请检查工作区位置")
	}
	info, e = os.Lstat(filepath.Join(dir, "studio.sqlite"))
	if e != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("恢复目录缺少数据库，请检查工作区位置")
	}
	return nil
}

func (s *Studio) PrepareRestore() (*RestorePreview, error) {
	path, e := s.app.Dialog.OpenFile().SetTitle("选择摄影手记工作区备份").CanChooseFiles(true).AddFilter("ZIP 备份", "*.zip").AttachToWindow(s.window).PromptForSingleSelection()
	if e != nil || path == "" {
		return nil, e
	}
	return s.prepareRestore(path)
}

func (s *Studio) prepareRestore(path string) (*RestorePreview, error) {
	editor, e := s.lockWorkspace(true)
	if e != nil {
		return nil, e
	}
	defer editor.active.Unlock()
	state := &s.restore
	state.Lock()
	defer state.Unlock()
	state.cancel()
	dir, e := os.MkdirTemp(state.root, isolatedPrefix)
	if e != nil {
		return nil, e
	}
	stats, bundle, e := decodeBackup(editor.ctx, path, dir)
	if e != nil {
		os.RemoveAll(dir)
		return nil, fmt.Errorf("备份校验失败，当前库未更改。%w", e)
	}
	stats.Token = rand.Text()
	state.preview = dir
	state.bundle = bundle
	state.token = stats.Token
	return &stats, nil
}

func (state *restoreState) cancel() {
	// Only directories created by MkdirTemp in prepareRestore are ever stored here.
	if state.preview != "" {
		os.RemoveAll(state.preview)
		state.preview = ""
		state.bundle = nil
		state.token = ""
	}
}

func (state *restoreState) cleanup() {
	state.Lock()
	defer state.Unlock()
	state.cancel()
}

func (s *Studio) CancelRestore(token string) {
	s.restore.Lock()
	defer s.restore.Unlock()
	if s.restore.token == token {
		s.restore.cancel()
	}
}

func (s *Studio) ConfirmRestore(token string) (string, error) {
	editor, e := s.lockWorkspace(true)
	if e != nil {
		return "", e
	}
	defer editor.active.Unlock()
	state := &s.restore
	state.Lock()
	defer state.Unlock()
	if token == "" || state.token != token || state.preview == "" || state.bundle == nil {
		return "", errors.New("预览已过期，请重新选择备份")
	}
	if s.ScanState().Running {
		return "", errors.New("请等待扫描完成后再确认恢复")
	}
	current, e := activeWorkspace(state.root)
	if e != nil {
		return "", e
	}
	if current != s.data {
		return "", errors.New("工作区已切换，请重启后再操作")
	}
	if e = checkRestoredDir(state.preview); e != nil {
		return "", e
	}
	if e = state.bundle.verify(editor.ctx, state.preview); e != nil {
		return "", e
	}
	// This rollback archive is in addition to retaining the previous directory.
	rollback := filepath.Join(state.root, "恢复前-"+time.Now().Format("20060102-150405")+"-"+rand.Text()[:8]+".zip")
	if _, e = s.writeSnapshot(rollback, editor, nil, false); e != nil {
		return "", fmt.Errorf("恢复前备份失败，仍保留当前库。%w", e)
	}
	if e = editor.ctx.Err(); e != nil {
		return "", e
	}
	if current, e = activeWorkspace(state.root); e != nil || current != s.data {
		return "", errors.New("备份期间工作区已变动，请重启后再操作")
	}
	next := filepath.Base(state.preview)
	if !workspaceName.MatchString(next) {
		return "", errors.New("恢复工作区名称无效")
	}
	tmp := filepath.Join(state.root, ".active-"+rand.Text())
	if _, e = writeNew(tmp, func(w io.Writer) error { _, e := io.WriteString(w, next); return e }); e != nil {
		return "", e
	}
	if e = os.Rename(tmp, filepath.Join(state.root, activePointer)); e != nil {
		os.Remove(tmp)
		return "", e
	}
	state.token = ""
	state.preview = ""
	state.bundle = nil
	state.switched = true
	return rollback, nil
}

func checkRestoredPreview(path string) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	return checkJPEGPreview(f)
}

func checkJPEGPreview(f *os.File) error {
	cfg, e := jpeg.DecodeConfig(f)
	if e != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 24_000_000/cfg.Height {
		return errors.New("备份中含有无效或过大的 JPEG 预览")
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return e
	}
	_, e = jpeg.Decode(f)
	return e
}

func decodeBackup(ctx context.Context, path, dir string) (RestorePreview, *restoreBundle, error) {
	var stats RestorePreview
	b, e := unpackBackup(ctx, path, dir)
	if e != nil {
		return stats, nil, e
	}
	input := filepath.Join(dir, "input.sqlite")
	// Import data into a fresh application-owned schema. Never run migrations,
	// triggers, view definitions or extension code from the supplied database.
	s, e := openStudio(dir)
	if e != nil {
		return stats, nil, e
	}
	defer os.Remove(s.stage)
	defer s.db.Close()
	if e = copyDatabase(s.db, input); e != nil {
		return stats, nil, e
	}
	if e = validateRestored(s.db, b.covers, &stats); e != nil {
		return stats, nil, e
	}
	if e = b.validateEdits(ctx, s.db, dir, &stats); e != nil {
		return stats, nil, e
	}
	if e = s.db.Close(); e != nil {
		return stats, nil, e
	}
	if e = os.Remove(input); e != nil {
		return stats, nil, e
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return stats, nil, e
	}
	defer root.Close()
	st, e := root.Lstat("studio.sqlite")
	if e != nil {
		return stats, nil, e
	}
	b.files["studio.sqlite"], e = previewFile(ctx, root, "studio.sqlite", st.Size())
	return stats, b, e
}

func copyDatabase(db *sql.DB, input string) error {
	p := filepath.ToSlash(input)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	source := url.URL{Scheme: "file", Path: p, RawQuery: "mode=ro&immutable=1"}
	if _, e := db.Exec("PRAGMA trusted_schema=OFF"); e != nil {
		return e
	}
	if _, e := db.Exec("ATTACH DATABASE ? AS incoming", source.String()); e != nil {
		return e
	}
	defer db.Exec("DETACH DATABASE incoming")
	// Allow exactly the application schema, including the earlier 0.2 subset.
	var extra int
	if e := db.QueryRow(`SELECT COUNT(*) FROM (
  SELECT type,name,sql FROM incoming.sqlite_schema WHERE sql IS NOT NULL
  EXCEPT SELECT type,name,sql FROM main.sqlite_schema WHERE sql IS NOT NULL
 )`).Scan(&extra); e != nil {
		return e
	}
	if extra != 0 {
		return errors.New("备份数据库包含未知表结构或不受支持的版本")
	}
	var ok string
	if e := db.QueryRow("PRAGMA incoming.quick_check(1)").Scan(&ok); e != nil {
		return e
	}
	if ok != "ok" {
		return errors.New("备份数据库完整性检查失败")
	}
	tx, e := db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	// Only remove the built-in sample rows in the new, isolated workspace.
	if _, e = tx.Exec("DELETE FROM main.catalog_records"); e != nil {
		return e
	}
	for _, table := range []string{"catalog_records", "photo_sessions", "photo_items", "session_refs", "photo_pick_history", "photo_pick_hashes", "photo_anchors", "boards", "photo_metadata", "photo_ratings", "photo_rating_history"} {
		var exists bool
		if e = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM incoming.sqlite_schema WHERE type='table' AND name=?)", table).Scan(&exists); e != nil {
			return e
		}
		if !exists {
			switch table {
			case "boards", "photo_anchors", "photo_pick_hashes", "photo_pick_history", "photo_metadata", "photo_ratings", "photo_rating_history":
				continue
			default:
				return errors.New("备份数据库缺少必要的表")
			}
		}
		if _, e = tx.Exec("INSERT INTO main." + table + " SELECT * FROM incoming." + table + " ORDER BY rowid"); e != nil {
			return e
		}
	}
	// Paths in a backup have no authority to open files on this computer.
	if _, e = tx.Exec("INSERT INTO photo_unlinked(session_id) SELECT id FROM photo_sessions"); e != nil {
		return e
	}
	return tx.Commit()
}

func validateRestored(db *sql.DB, covers map[string]bool, stats *RestorePreview) error {
	if e := photos.ValidateMetadata(db); e != nil {
		return e
	}
	if e := catalog.ValidateBoards(db); e != nil {
		return e
	}
	rows, e := db.Query("SELECT id,coalesce(url,''),body FROM catalog_records")
	if e != nil {
		return e
	}
	defer rows.Close()
	known := map[string]bool{}
	usedCovers := map[string]bool{}
	var related []string
	for rows.Next() {
		var id, link string
		var body []byte
		if e = rows.Scan(&id, &link, &body); e != nil {
			return e
		}
		var r catalog.Record
		if e = json.Unmarshal(body, &r); e != nil {
			return e
		}
		if e = catalog.Validate(r); e != nil {
			return e
		}
		if id != r.ID || link != r.URL {
			return errors.New("备份的资料索引和内容不一致")
		}
		known[id] = true
		related = append(related, r.Related...)
		for _, key := range append(r.Images, r.Cover) {
			if key == "" {
				continue
			}
			if !coverName.MatchString(key) || !covers["covers/"+key] {
				return fmt.Errorf("资料 %s 的本地图片无效或缺失", id)
			}
			usedCovers[key] = true
		}
	}
	if e = rows.Err(); e != nil {
		return e
	}
	for _, id := range related {
		if !known[id] {
			return fmt.Errorf("备份中缺少关联资料 %s", id)
		}
	}
	stats.Records = len(known)
	if len(usedCovers) != len(covers) {
		return errors.New("备份包含未关联到资料的图片")
	}
	stats.Covers = len(covers)
	if e = db.QueryRow("SELECT COUNT(*) FROM boards").Scan(&stats.Boards); e != nil {
		return e
	}
	var invalid int
	if e = db.QueryRow(`SELECT COUNT(*),COUNT(CASE WHEN
        length(id)<>32 OR id GLOB '*[^a-f0-9]*' OR id IS NULL OR path=''
        THEN 1 END) FROM photo_sessions`).Scan(&stats.Sessions, &invalid); e != nil {
		return e
	}
	if invalid != 0 {
		return errors.New("拍摄场次的编号或路径无效")
	}
	items, e := db.Query("SELECT id,session_id,path,mark,bytes FROM photo_items")
	if e != nil {
		return e
	}
	defer items.Close()
	for items.Next() {
		var id, session, path, mark string
		var size int64
		if e = items.Scan(&id, &session, &path, &mark, &size); e != nil {
			return e
		}
		if !fs.ValidPath(path) || path == "." || strings.ContainsAny(path, "\\:\x00") || size < 0 {
			return errors.New("照片相对路径或大小无效")
		}
		expected := sha256.Sum256([]byte(session + "/" + path))
		if id != hex.EncodeToString(expected[:16]) {
			return errors.New("照片索引与相对位置不匹配")
		}
		switch mark {
		case "未选", "入选", "备选", "暂缓":
		default:
			return errors.New("选片标记无效")
		}
		stats.Photos++
	}
	return items.Err()
}
