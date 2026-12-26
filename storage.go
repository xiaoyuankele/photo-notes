package main

import (
	"archive/zip"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"photo.local/notes/internal/catalog"
	"photo.local/notes/internal/editing"
)

func (s *Studio) ImportLibrary() (*catalog.ImportReport, error) {
	path, err := s.app.Dialog.OpenFile().SetTitle("选择旧版导出的摄影资料库").CanChooseFiles(true).AddFilter("JSON 资料库", "*.json").AttachToWindow(s.window).PromptForSingleSelection()
	if path == "" || err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 32<<20+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 32<<20 {
		return nil, errors.New("资料库超过 32 MiB，请拆分后再导入")
	}
	report, err := catalog.Import(s.db, data)
	return &report, err
}

func (s *Studio) savePath(name, ext string) (string, error) {
	file := name + "-" + time.Now().Format("20060102-150405") + ext
	dialog := s.app.Dialog.SaveFile().SetFilename(file).AddFilter(name, "*"+ext).AttachToWindow(s.window)
	dir, err := exportFolder(s.restore.root, ext)
	if err != nil {
		return "", err
	}
	if dir != "" {
		dialog.SetDirectory(dir)
	}
	path, err := dialog.PromptForSingleSelection()
	if path == "" || err != nil {
		return "", err
	}
	if !strings.EqualFold(filepath.Ext(path), ext) {
		path += ext
	}
	return path, nil
}

// Create a new output only; do not replace a user file even if a path is reused.
func writeNew(path string, write func(io.Writer) error) (string, error) {
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return "", errors.New("目标文件已存在，请另选名称")
	}
	if err != nil {
		return "", err
	}
	if err = errors.Join(write(out), out.Sync(), out.Close()); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}
func (s *Studio) exportJSON(name string, data any) (string, error) {
	path, e := s.savePath(name, ".json")
	if e != nil || path == "" {
		return "", e
	}
	return writeNew(path, func(out io.Writer) error {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(data)
	})
}
func (s *Studio) ExportLibrary() (string, error) {
	rows, e := s.Records()
	if e != nil {
		return "", e
	}
	for i := range rows {
		rows[i].Cover = ""
		rows[i].Images = nil
	}
	return s.exportJSON("摄影资料库", rows)
}
func (s *Studio) ExportPicks(id string) (string, error) {
	path, err := s.sessionPath(id)
	if err != nil {
		return "", err
	}
	rows, e := s.Photos(id)
	if e != nil {
		return "", e
	}
	ref, e := s.GetReference(id)
	if e != nil {
		return "", e
	}
	key := ""
	if ref != nil {
		key = ref.ID
	}
	return s.exportJSON("直出选片", map[string]any{"format": "photo-picks-v1", "shoot": filepath.Base(path), "reference": key, "items": rows})
}

func (s *Studio) Backup() (string, error) {
	path, e := s.savePath("摄影手记备份", ".zip")
	if e != nil || path == "" {
		return "", e
	}
	return s.snapshot(path)
}

// A consistent database copy includes picks, paths and associations, never originals.
func (s *Studio) snapshot(path string) (string, error) {
	editor, err := s.beginEditOperation()
	if err != nil {
		return "", err
	}
	defer editor.active.Unlock()
	return s.writeSnapshot(path, editor, nil, false)
}

func (s *Studio) writeSnapshot(path string, editor *editService, files []editing.BackupFile, full bool) (string, error) {
	temp, e := os.MkdirTemp(s.data, "backup-")
	if e != nil {
		return "", e
	}
	dbFile := filepath.Join(temp, "studio.sqlite")
	defer os.RemoveAll(temp)
	if _, e = s.db.Exec("VACUUM INTO ?", dbFile); e != nil {
		return "", e
	}
	backup, e := sql.Open("sqlite", dbFile)
	if e != nil {
		return "", e
	}
	records, e := catalog.List(backup)
	if e == nil && full {
		_, e = checkEditItems(backup, files)
		if e == nil {
			covers := make(map[string]bool)
			for _, r := range records {
				for _, key := range imageKeys(r) {
					covers["covers/"+key] = true
				}
			}
			e = validateRestored(backup, covers, &RestorePreview{})
		}
	}
	backup.Close()
	if e != nil {
		return "", e
	}
	return writeNew(path, func(out io.Writer) error {
		w := snapshotWriter{z: zip.NewWriter(out), ctx: editor.ctx}
		if full {
			w.manifest = &backupManifest{Format: backupFormat}
			if e := w.z.SetComment(backupFormat); e != nil {
				return e
			}
		}
		if e := w.add(temp, "studio.sqlite", "studio.sqlite", nil); e != nil {
			return e
		}
		seen := make(map[string]bool)
		for _, r := range records {
			for _, key := range imageKeys(r) {
				if key == "" || seen[key] {
					continue
				}
				if !coverName.MatchString(key) {
					return errors.New("封面名称无效")
				}
				if e := w.add(filepath.Join(s.data, "covers"), key, "covers/"+key, nil); e != nil {
					return e
				}
				seen[key] = true
			}
		}
		if full {
			for i, file := range files {
				if e := w.add(editor.store.Dir, file.Path, "edits/"+file.Path, &files[i]); e != nil {
					return e
				}
			}
			// The external editor is not serialized by the Studio mutex. Catch a
			// save (or a newly dirty tab) even after that file was already copied.
			after, err := editor.store.BackupFiles(editor.ctx)
			if err != nil {
				return err
			}
			if !slices.Equal(after, files) {
				return errBackupChanged
			}
		}
		return w.finish()
	})
}
