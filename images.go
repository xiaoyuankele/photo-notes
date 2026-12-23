package main

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
	"photo.local/notes/internal/catalog"
	"photo.local/notes/internal/photos"
)

func (s *Studio) Boards() ([]catalog.Board, error)                 { return catalog.Boards(s.db) }
func (s *Studio) SaveBoard(b catalog.Board) (catalog.Board, error) { return catalog.SaveBoard(s.db, b) }
func (s *Studio) DeleteBoard(id string) error                      { return catalog.DeleteBoard(s.db, id) }

func imageKeys(r catalog.Record) []string {
	if r.Images != nil {
		return r.Images
	}
	if r.Cover != "" {
		return []string{r.Cover}
	}
	return nil
}

// All imported images go into the current process' staging directory.
// Only Save can publish one of those names inside this workspace's covers.
func (s *Studio) stageImages(paths []string) ([]string, error) {
	keys := []string{}
	if len(paths) > 48 {
		return nil, errors.New("每次最多添加 48 张，请分批选择")
	}
	for _, src := range paths {
		key := rand.Text() + ".jpg"
		if err := photos.MakeReference(src, filepath.Join(s.stage, key)); err != nil {
			s.DiscardImages(keys)
			return nil, fmt.Errorf("未添加本批图片，%s 读取失败。%w", filepath.Base(src), err)
		}
		keys = append(keys, key)
	}
	return keys, nil
}

func (s *Studio) PickImages() ([]string, error) {
	paths, err := s.app.Dialog.OpenFile().SetTitle("选择参考图片，可多选").CanChooseFiles(true).AddFilter("JPEG、PNG", "*.jpg;*.jpeg;*.png").AttachToWindow(s.window).PromptForMultipleSelection()
	if err != nil {
		return nil, err
	}
	return s.stageImages(paths)
}

func (s *Studio) PasteImage(data string) (string, error) {
	if len(data) == 0 || len(data) > base64.StdEncoding.EncodedLen(24<<20) {
		return "", errors.New("请粘贴 24 MiB 以内的 JPEG 或 PNG")
	}
	f, err := os.CreateTemp(s.stage, "paste-*")
	if err != nil {
		return "", err
	}
	path := f.Name()
	defer os.Remove(path)
	b, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		f.Close()
		return "", errors.New("粘贴的图片数据无效")
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Close()); err != nil {
		return "", err
	}
	keys, err := s.stageImages([]string{path})
	if err != nil {
		return "", err
	}
	return keys[0], nil
}

func (s *Studio) DiscardImages(keys []string) error {
	for _, k := range keys {
		if !coverName.MatchString(k) {
			return errors.New("预览标识无效")
		}
		if e := os.Remove(filepath.Join(s.stage, k)); e != nil && !os.IsNotExist(e) {
			return e
		}
	}
	return nil
}

func (s *Studio) handleDrop(event *application.WindowEvent) {
	ctx := event.Context()
	target := ctx.DropTargetDetails()
	if target == nil || (!strings.HasPrefix(target.ElementID, "reference-drop-") && !strings.HasPrefix(target.ElementID, "library-drop-")) {
		return
	}
	id := target.ElementID
	paths := ctx.DroppedFiles()
	s.app.Event.Emit("reference-start", id)
	go func() {
		keys, err := s.stageImages(paths)
		message := ""
		if err != nil {
			message = err.Error()
		}
		s.app.Event.Emit("reference-drop", map[string]any{"keys": keys, "error": message, "target": id})
	}()
}

func (s *Studio) saveWithImages(r catalog.Record) (catalog.Record, error) {
	keys := imageKeys(r)
	if len(keys) > 96 {
		return r, errors.New("一条资料最多保存 96 张预览")
	}
	dir := filepath.Join(s.data, "covers")
	if len(keys) > 0 {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return r, err
		}
	}
	var added []string
	for _, key := range keys {
		if !coverName.MatchString(key) {
			return r, errors.New("预览标识无效")
		}
		dest := filepath.Join(dir, key)
		if st, err := os.Lstat(dest); err == nil && st.Mode().IsRegular() {
			continue
		}
		src := filepath.Join(s.stage, key)
		if st, err := os.Lstat(src); err != nil || !st.Mode().IsRegular() {
			return r, errors.New("预览已失效，请重新添加图片")
		}
		added = append(added, key)
	}
	var created []string
	saved := false
	defer func() {
		if !saved {
			for _, key := range created {
				_ = os.Remove(filepath.Join(dir, key))
			}
		}
	}()
	seen := map[string]bool{}
	for _, key := range added {
		if seen[key] {
			continue
		}
		seen[key] = true
		data, err := os.ReadFile(filepath.Join(s.stage, key))
		if err != nil {
			return r, err
		}
		f, err := os.OpenFile(filepath.Join(dir, key), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			return r, err
		}
		created = append(created, key)
		_, err = f.Write(data)
		if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
			return r, err
		}
	}
	result, err := catalog.Save(s.db, r)
	if err != nil {
		return r, err
	}
	saved = true
	_ = s.DiscardImages(added)
	return result, nil
}
