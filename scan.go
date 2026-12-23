package main

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"

	"photo.local/notes/internal/photos"
)

// The WebView polls this small, immutable snapshot. A scan keeps running when
// the user navigates away. A stale cancellation cannot cancel a newer job.
type ScanState struct {
	photos.Progress
	Token     string          `json:"token"`
	Running   bool            `json:"running"`
	Cancelled bool            `json:"cancelled"`
	Error     string          `json:"error"`
	Session   *photos.Session `json:"session,omitempty"`
}

type scanController struct {
	mu       sync.Mutex
	state    ScanState
	cancel   context.CancelFunc
	finished chan struct{}
	closing  bool
}

func (s *Studio) ScanState() ScanState {
	c := &s.scanner
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

func (s *Studio) CancelScan(token string) {
	c := &s.scanner
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state.Running && c.state.Token == token {
		c.cancel()
	}
}

func (c *scanController) stop() {
	c.mu.Lock()
	c.closing = true
	if c.state.Running {
		c.cancel()
	}
	done := c.finished
	c.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (s *Studio) StartScan(action, id string) (*ScanState, error) {
	if action != "choose" && action != "rescan" && action != "relocate" {
		return nil, errors.New("不支持的扫描类型")
	}
	if action != "choose" && id == "" {
		return nil, errors.New("请选择拍摄场次")
	}
	if action == "choose" {
		id = ""
	}
	var dir string
	if action != "rescan" {
		title := "选择拍摄文件夹"
		if action == "relocate" {
			title = "重新定位 · 选择此场次的新文件夹"
		}
		path, err := s.app.Dialog.OpenFile().SetTitle(title).CanChooseDirectories(true).CanChooseFiles(false).AttachToWindow(s.window).PromptForSingleSelection()
		if err != nil || path == "" {
			return nil, err
		}
		dir = path
	}
	return s.beginScan(dir, id, action == "relocate")
}

func (s *Studio) beginScan(dir, id string, relocate bool) (*ScanState, error) {
	c := &s.scanner
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing || c.state.Running {
		return nil, errors.New("扫描仍在运行，请稍后重试")
	}
	ctx, cancel := context.WithCancel(context.Background())
	initial := ScanState{Token: rand.Text(), Running: true, Progress: photos.Progress{Phase: "正在读取文件夹"}}
	done := make(chan struct{})
	c.state = initial
	c.cancel = cancel
	c.finished = done
	go func() {
		defer close(done)
		defer cancel()
		sess, err := photos.ScanExcept(ctx, s.db, dir, id, relocate, func(progress photos.Progress) {
			c.mu.Lock()
			c.state.Progress = progress
			c.mu.Unlock()
		}, s.editDir())
		c.mu.Lock()
		defer c.mu.Unlock()
		c.state.Running = false
		switch {
		case err == nil:
			c.state.Session = &sess
		case errors.Is(err, context.Canceled) || ctx.Err() != nil:
			c.state.Cancelled = true
		default:
			c.state.Error = err.Error()
		}
	}()
	return &initial, nil
}

func (s *Studio) PhotoPage(id string, offset, limit int) ([]photos.Item, error) {
	if offset < 0 || limit <= 0 || limit > 1000 {
		return nil, errors.New("无效的照片分页范围")
	}
	return photos.ListPage(s.db, id, offset, limit)
}
func (s *Studio) Review(id, mark, reason string, stars int) error {
	return photos.Review(s.db, id, mark, reason, stars)
}
