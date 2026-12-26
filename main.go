package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	_ "modernc.org/sqlite"
	"photo.local/notes/internal/catalog"
	"photo.local/notes/internal/photos"
)

//go:embed all:frontend/dist
var web embed.FS

//go:embed examples/library.json
var seed []byte

type Studio struct {
	db      *sql.DB
	data    string
	app     *application.App
	window  *application.WebviewWindow
	restore restoreState
	scanner scanController
	editing editService
	stage   string
}

func dataDir() (string, error) {
	if v := os.Getenv("PHOTO_NOTES_HOME"); v != "" {
		return filepath.Abs(v)
	}
	if v := os.Getenv("DARKROOM_HOME"); v != "" {
		return filepath.Abs(v)
	}
	// Only a checkout explicitly opted in by the owner uses project storage.
	// Resolve relative to the executable, not the shell's current directory.
	if exe, err := os.Executable(); err == nil {
		if dir, ok, err := projectWorkspace(exe); ok || err != nil {
			return dir, err
		}
	}
	base, err := os.UserConfigDir()
	if runtime.GOOS == "windows" && os.Getenv("LOCALAPPDATA") != "" {
		base, err = os.Getenv("LOCALAPPDATA"), nil
	}
	if err != nil {
		return "", err
	}
	return workspaceHome(base)
}

// Respect both the original library and the active pointer after a restore.
// A fresh installation uses the new product name. Never move existing data.
func workspaceHome(base string) (string, error) {
	for _, name := range []string{"PhotoNotes", "DarkroomNotes"} {
		dir := filepath.Join(base, name)
		for _, file := range []string{activePointer, "studio.sqlite"} {
			_, err := os.Lstat(filepath.Join(dir, file))
			if err == nil {
				return dir, nil
			}
			if !os.IsNotExist(err) {
				return "", err
			}
		}
	}
	return filepath.Join(base, "PhotoNotes"), nil
}

func openStudio(dir string) (*Studio, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "studio.sqlite"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	defer func() {
		if err != nil {
			db.Close()
		}
	}()
	if _, err = db.Exec("PRAGMA busy_timeout=5000; PRAGMA foreign_keys=ON; PRAGMA journal_mode=WAL;"); err != nil {
		return nil, err
	}
	// Make a portable copy before introducing new tables. A new, empty
	// database (including a restore target) doesn't need an upgrade archive.
	var oldVersion string
	err = db.QueryRow(`SELECT CASE
	  WHEN NOT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='catalog_records') THEN ''
	  WHEN NOT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='boards') THEN '0.2'
	  WHEN NOT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='photo_metadata') THEN '0.3'
	  ELSE '' END`).Scan(&oldVersion)
	if err != nil {
		return nil, err
	}
	if oldVersion != "" {
		name := "升级前-" + oldVersion + "-" + time.Now().Format("20060102-150405") + "-" + rand.Text()[:8] + ".zip"
		previous := &Studio{db: db, data: dir}
		if _, err = previous.snapshot(filepath.Join(dir, name)); err != nil {
			return nil, fmt.Errorf("升级前备份失败，尚未升级资料库。%w", err)
		}
	}
	if err = catalog.Init(db, seed); err != nil {
		return nil, err
	}
	if err = photos.Init(db); err != nil {
		return nil, err
	}
	_, err = db.Exec("CREATE TABLE IF NOT EXISTS session_refs (session TEXT PRIMARY KEY REFERENCES photo_sessions(id), ref TEXT NOT NULL REFERENCES catalog_records(id))")
	if err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp(dir, "draft-")
	if err != nil {
		return nil, err
	}
	return &Studio{db: db, data: dir, stage: stage, restore: restoreState{root: dir}}, nil
}

var coverName = regexp.MustCompile("^[A-Z2-7]{26,64}[.]jpg$")

func (s *Studio) assets(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Path
		switch {
		case name == "/wails/custom.js":
			w.Header().Set("Content-Type", "application/javascript")
			w.WriteHeader(http.StatusNoContent)
		case name == "/favicon.ico":
			w.WriteHeader(http.StatusNoContent)
		case strings.HasPrefix(name, "/edits/"):
			s.serveEdit(w, r)
		case strings.HasPrefix(name, "/media/"):
			photos.Serve(s.db, filepath.Join(s.data, "thumbs"), w, r)
		case strings.HasPrefix(name, "/covers/"):
			key := strings.TrimPrefix(name, "/covers/")
			if !coverName.MatchString(key) {
				http.NotFound(w, r)
				return
			}
			file := filepath.Join(s.data, "covers", key)
			if _, err := os.Lstat(file); errors.Is(err, os.ErrNotExist) {
				file = filepath.Join(s.stage, key)
			}
			if stat, err := os.Lstat(file); err != nil || !stat.Mode().IsRegular() {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "image/jpeg")
			http.ServeFile(w, r, file)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

func start() error {
	path, err := dataDir()
	if err != nil {
		return err
	}
	active, err := activeWorkspace(path)
	if err != nil {
		return err
	}
	if err := useWorkspaceTemp(path); err != nil {
		return err
	}
	s, err := openStudio(active)
	if err != nil {
		return fmt.Errorf("打开资料库失败 %w", err)
	}
	s.restore.root = path
	content, err := fs.Sub(web, "frontend/dist")
	if err != nil {
		return err
	}
	s.app = application.New(application.Options{
		Name: "摄影手记", Description: "本地摄影参考与直出选片",
		Services:   []application.Service{application.NewService(s)},
		Assets:     application.AssetOptions{Handler: application.BundledAssetFileServer(content), Middleware: s.assets, DisableLogging: true},
		Mac:        application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		Windows:    application.WindowsOptions{WebviewUserDataPath: filepath.Join(path, "webview")},
		OnShutdown: func() { s.scanner.stop(); s.editing.stop(); s.restore.cleanup(); s.db.Close(); os.RemoveAll(s.stage) },
		SingleInstance: &application.SingleInstanceOptions{UniqueID: "studio.darkroom.notes.v02", OnSecondInstanceLaunch: func(data application.SecondInstanceData) {
			if s.window != nil {
				s.window.Restore()
				s.window.Focus()
			}
		}},
	})
	windowOptions := application.WebviewWindowOptions{
		Name: "studio", Title: "摄影手记", Width: 1340, Height: 780, MinWidth: 960, MinHeight: 650, URL: "/",
		BackgroundColour: application.NewRGB(255, 255, 255), EnableFileDrop: true,
	}
	// Windows applies display scaling to the window before centering it.
	// Use the monitor work area at startup and keep a smaller restore size.
	if runtime.GOOS == "windows" {
		windowOptions.StartState = application.WindowStateMaximised
	}
	s.window = s.app.Window.NewWithOptions(windowOptions)
	s.window.OnWindowEvent(events.Common.WindowFilesDropped, s.handleDrop)
	return s.app.Run()
}

func main() {
	if err := start(); err != nil {
		dir, _ := dataDir()
		if dir != "" {
			_ = os.WriteFile(filepath.Join(dir, "startup-error.txt"), []byte(err.Error()), 0600)
		}
		log.Fatal(err)
	}
}

func (s *Studio) Info() string                       { return s.data }
func (s *Studio) Records() ([]catalog.Record, error) { return catalog.List(s.db) }
func (s *Studio) Save(r catalog.Record) (catalog.Record, error) {
	return s.saveWithImages(r)
}
func (s *Studio) Source(id string, extra bool) error {
	rows, err := s.Records()
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.ID == id {
			link := row.URL
			if extra {
				link = row.EvidenceURL
			}
			if !strings.HasPrefix(link, "https://") && !strings.HasPrefix(link, "http://") {
				return errors.New("未收录有效的网页链接")
			}
			return s.app.Browser.OpenURL(link)
		}
	}
	return errors.New("没有找到资料")
}
func (s *Studio) Sessions() ([]photos.Session, error)     { return photos.Sessions(s.db) }
func (s *Studio) Photos(id string) ([]photos.Item, error) { return photos.List(s.db, id) }
func (s *Studio) SetPick(id, mark, reason string) error {
	return photos.SetPick(s.db, id, mark, reason)
}
func (s *Studio) ChooseFolder() (*photos.Session, error) {
	dir, err := s.app.Dialog.OpenFile().SetTitle("选择一个拍摄文件夹").CanChooseDirectories(true).CanChooseFiles(false).AttachToWindow(s.window).PromptForSingleSelection()
	if err != nil || dir == "" {
		return nil, err
	}
	session, err := photos.ScanExcept(context.Background(), s.db, dir, "", false, nil, s.editDir())
	return &session, err
}
func (s *Studio) sessionPath(id string) (string, error) {
	var path string
	err := s.db.QueryRow("SELECT path FROM photo_sessions WHERE id=?", id).Scan(&path)
	return path, err
}
func (s *Studio) Rescan(id string) (photos.Session, error) {
	return photos.ScanExcept(context.Background(), s.db, "", id, false, nil, s.editDir())
}
func (s *Studio) GetReference(session string) (*catalog.Record, error) {
	var id string
	e := s.db.QueryRow("SELECT ref FROM session_refs WHERE session=?", session).Scan(&id)
	if errors.Is(e, sql.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	rows, e := s.Records()
	if e != nil {
		return nil, e
	}
	for _, r := range rows {
		if r.ID == id {
			return &r, nil
		}
	}
	return nil, errors.New("关联资料不存在")
}
func (s *Studio) SetReference(session, id string) error {
	if id == "" {
		_, err := s.db.Exec("DELETE FROM session_refs WHERE session=?", session)
		return err
	}
	_, err := s.db.Exec("INSERT INTO session_refs(session,ref) VALUES(?,?) ON CONFLICT(session) DO UPDATE SET ref=excluded.ref", session, id)
	return err
}
