package main

import (
	"context"
	"photo.local/notes/internal/photos"
)

func (s *Studio) Relocate(sessionID string) (*photos.Session, error) {
	path, err := s.app.Dialog.OpenFile().SetTitle("重新定位 · 选择此场次的新文件夹").CanChooseDirectories(true).CanChooseFiles(false).AttachToWindow(s.window).PromptForSingleSelection()
	if err != nil || path == "" {
		return nil, err
	}
	session, err := photos.ScanExcept(context.Background(), s.db, path, sessionID, true, nil, s.editDir())
	if err != nil {
		return nil, err
	}
	return &session, nil
}
