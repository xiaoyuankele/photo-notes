package main

import (
	"database/sql"
	"errors"
	"slices"

	"photo.local/notes/internal/editing"
)

type EditBackupInfo struct {
	Projects int   `json:"projects"`
	Results  int   `json:"results"`
	Bytes    int64 `json:"bytes"`
}

// Only indexed photos can contribute an edit tree. In particular, old
// installations may have used one shared directory for several libraries.
func checkEditItems(db *sql.DB, files []editing.BackupFile) (EditBackupInfo, error) {
	var info EditBackupInfo
	var previous string
	for _, file := range files {
		if file.Item != previous {
			var found bool
			if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM photo_items WHERE id=?)", file.Item).Scan(&found); err != nil {
				return EditBackupInfo{}, err
			}
			if !found {
				return EditBackupInfo{}, errors.New("存在未关联到本图库的编辑工程，请核对图库和编辑目录")
			}
			previous = file.Item
		}
		switch file.Kind {
		case "project":
			info.Projects++
		case "result":
			info.Results++
		}
		info.Bytes += file.Size
	}
	return info, nil
}

func (s *Studio) EditBackupInfo() (EditBackupInfo, error) {
	editor, err := s.beginEditOperation()
	if err != nil {
		return EditBackupInfo{}, err
	}
	defer editor.active.Unlock()
	editor.backupPreview = nil
	files, err := editor.store.BackupFiles(editor.ctx)
	if err != nil {
		return EditBackupInfo{}, err
	}
	info, err := checkEditItems(s.db, files)
	if err == nil {
		editor.backupPreview = append([]editing.BackupFile{}, files...)
	}
	return info, err
}

func (s *Studio) BackupWithEdits() (string, error) {
	path, err := s.savePath("摄影手记含编辑备份", ".zip")
	if err != nil || path == "" {
		return "", err
	}
	return s.snapshotWithEdits(path)
}

func (s *Studio) snapshotWithEdits(path string) (string, error) {
	editor, err := s.beginEditOperation()
	if err != nil {
		return "", err
	}
	defer editor.active.Unlock()
	files, err := editor.store.BackupFiles(editor.ctx)
	if err != nil {
		return "", err
	}
	if editor.backupPreview != nil && !slices.Equal(files, editor.backupPreview) {
		return "", errors.New("预览后编辑文件已变动，请重新预览后备份")
	}
	editor.backupPreview = nil
	return s.writeSnapshot(path, editor, files, true)
}
