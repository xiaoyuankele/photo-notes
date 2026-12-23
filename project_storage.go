package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const projectFlag = ".photo-notes-local"

func projectWorkspace(exe string) (string, bool, error) {
	dir := filepath.Dir(exe)
	if filepath.Base(dir) != "release" {
		return "", false, nil
	}
	private := filepath.Join(filepath.Dir(dir), "private")
	marker := filepath.Join(private, projectFlag)
	st, err := os.Lstat(marker)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if !st.Mode().IsRegular() || st.Size() > 64 {
		return "", false, errors.New("项目存储标记无效")
	}
	data, err := os.ReadFile(marker)
	if err != nil {
		return "", false, err
	}
	if strings.TrimSpace(string(data)) != "photo-notes-v1" {
		return "", false, errors.New("无法识别本地工作区标记")
	}
	root := filepath.Join(private, "workspace")
	// Do not silently create an empty replacement if the existing library is offline.
	db, err := os.Stat(filepath.Join(root, "studio.sqlite"))
	if err != nil || !db.Mode().IsRegular() {
		return "", false, errors.New("项目工作区缺少数据库，请检查工作区位置")
	}
	return root, true, nil
}

func projectPrivate(root string) (string, bool) {
	parent := filepath.Dir(root)
	if filepath.Base(root) != "workspace" || filepath.Base(parent) != "private" {
		return "", false
	}
	data, err := os.ReadFile(filepath.Join(parent, projectFlag))
	return parent, err == nil && strings.TrimSpace(string(data)) == "photo-notes-v1"
}

func exportFolder(root, ext string) (string, error) {
	private, enabled := projectPrivate(root)
	if !enabled {
		return "", nil
	}
	dir := "exports"
	if ext == ".zip" {
		dir = "backups"
	}
	dest := filepath.Join(private, dir)
	return dest, os.MkdirAll(dest, 0700)
}

func useWorkspaceTemp(root string) error {
	if _, ok := projectPrivate(root); !ok && os.Getenv("PHOTO_NOTES_HOME") == "" && os.Getenv("DARKROOM_HOME") == "" {
		return nil
	}
	dir := filepath.Join(root, "tmp")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	for _, key := range []string{"TEMP", "TMP", "TMPDIR", "SQLITE_TMPDIR"} {
		if err := os.Setenv(key, dir); err != nil {
			return err
		}
	}
	return nil
}
