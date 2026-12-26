package editing

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// One managed editor per workspace. Don't attach to ordinary PhotoCraft
// windows, and don't quit an editor simply because Photo Notes is exiting.
type pcSession struct {
	PID     int    `json:"pid"`
	Port    int    `json:"port"`
	Key     []byte `json:"key"`
	Created int64  `json:"created,omitempty"`
}

// ErrPhotoCraftNotRunning permits disk-only backup when the recorded process
// is gone. It does not establish that the last edit was saved before exit.
var ErrPhotoCraftNotRunning = errors.New("PhotoCraft 已退出，无法确认最后的修改是否已保存，请重新打开工程核对后再收录")

var errSession = errors.New("无法读取或写入 PhotoCraft 会话，请检查编辑器配置目录、权限及剩余空间")

func (p *PhotoCraft) sessionFile() string {
	return filepath.Join(p.root, "editors", "PhotoCraftData", "photo-notes-session.json")
}

func (p *PhotoCraft) savedSession() (*pcSession, error) {
	return p.readSession(false)
}

// Open may replace a dead session. A status check cannot infer the fate
// of unsaved edits from the disappearance of the process.
func (p *PhotoCraft) readSession(inspect bool) (*pcSession, error) {
	path := p.sessionFile()
	var missing error
	if p.sessionSeen {
		missing = errSession
	}
	for _, dir := range []string{filepath.Join(p.root, "editors"), filepath.Dir(path)} {
		st, e := os.Lstat(dir)
		if errors.Is(e, os.ErrNotExist) {
			return nil, missing
		}
		if e != nil || !st.IsDir() {
			return nil, errSession
		}
	}
	st, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil, missing
	}
	p.sessionSeen = true
	if e != nil || !st.Mode().IsRegular() || st.Size() > 8192 {
		return nil, errSession
	}
	data, e := os.ReadFile(path)
	var session pcSession
	if e != nil || json.Unmarshal(data, &session) != nil || session.Port <= 0 || session.Port > 65535 || session.PID <= 0 || uint64(session.PID) >= 0xffffffff || len(session.Key) == 0 {
		return nil, errSession
	}
	// Windows can recycle a PID soon after process exit. Never adopt an
	// unrelated window merely because its PID matches a stale session.
	created, alive := pcProcess(session.PID)
	if inspect && !alive {
		return nil, ErrPhotoCraftNotRunning
	}
	if inspect && session.Created != created {
		return nil, errors.New("PhotoCraft 会话已失效，请从摄影手记重新打开工程并核对保存状态")
	}
	if !alive || (session.Created != 0 && created != 0 && session.Created != created) {
		return nil, nil
	}
	return &session, nil
}

func (s *pcSession) connect() (*pcClient, error) {
	token, err := pcUnprotect(s.Key)
	if err != nil || !validPCNonce(string(token)) {
		return nil, errAuth
	}
	return connectPC(s.Port, string(token))
}

func (p *PhotoCraft) launch() (*pcClient, error) {
	sock, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, errConnection
	}
	port := sock.Addr().(*net.TCPAddr).Port
	sock.Close()
	root := filepath.Join(p.root, "edits")
	cmd := exec.Command(p.gui, "--control", strconv.Itoa(port), "--automation-read-root", root, "--automation-write-root", root)
	if err = p.command(cmd); err != nil {
		return nil, err
	}
	token := pcSecret()
	key, err := pcProtect([]byte(token))
	if err != nil {
		return nil, errSession
	}
	// Force a fresh per-launch secret, never a command line argument.
	cmd.Env = append(cmd.Env, "PHOTOCRAFT_CONTROL_TOKEN="+token)
	path := p.sessionFile()
	f, err := os.CreateTemp(filepath.Dir(path), ".pc-session-*")
	if err != nil {
		return nil, errSession
	}
	defer os.Remove(f.Name())
	if err = cmd.Start(); err != nil {
		f.Close()
		return nil, errors.New("无法打开 PhotoCraft，请检查程序安装及运行权限")
	}
	p.sessionSeen = true
	go func() { _ = cmd.Wait() }()
	session := pcSession{PID: cmd.Process.Pid, Port: port, Key: key}
	session.Created, _ = pcProcess(session.PID)
	if e := errors.Join(json.NewEncoder(f).Encode(session), f.Sync(), f.Close()); e != nil || os.Rename(f.Name(), path) != nil {
		return nil, errSession
	}
	// Only connection refusal during initial startup is retried. A timed-out
	// file-open command could already have succeeded, so never replay it here.
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
		if _, alive := pcProcess(session.PID); !alive {
			return nil, errors.New("PhotoCraft 启动后退出，请检查程序版本或查看编辑器日志")
		}
		// Cold startup may still be loading fonts after binding its socket.
		c, e := authenticatePC(port, token, 15*time.Second)
		if e == nil || e != errConnection {
			return c, e
		}
		time.Sleep(110 * time.Millisecond)
	}
	return nil, errors.New("等待 PhotoCraft 超时，请确认允许编辑器的本机控制接口，稍后再试")
}

func samePCFile(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func (p *PhotoCraft) Open(project string) error {
	if err := p.Available(); err != nil {
		return err
	}
	if !strings.EqualFold(filepath.Ext(project), ".pcraft") || !p.workFile(project, false) {
		return errors.New("找不到可编辑的 PhotoCraft 工程，请检查工作副本")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	session, err := p.savedSession()
	if err != nil {
		return err
	}
	var c *pcClient
	inspectTimeout := pcInspectTimeout
	if session == nil {
		// The control socket can authenticate before the first UI frame is ready.
		// Allow for cold start only on this connection, not in batch status checks.
		inspectTimeout = 15 * time.Second
		c, err = p.launch()
	} else {
		c, err = session.connect()
	}
	if err != nil {
		return err
	}
	defer c.Close()
	// Windows may otherwise decline a focus request from an already-running
	// editor. Grant only the authenticated editor a chance to take focus.
	if session != nil {
		allowPCFocus(session.PID)
	}
	if err := c.openDocument(project, inspectTimeout); err != nil {
		return err
	}
	_ = c.request("ui.focus", nil, nil)
	return nil
}

func (c *pcClient) openDocument(project string, inspectTimeout time.Duration) error {
	tab, err := c.document(project, inspectTimeout)
	if err != nil {
		return fmt.Errorf("打开前检查标签失败，%w", err)
	}
	if tab == nil {
		// Absolute paths let the interactive File > Save and the automation
		// service agree on the same file, even with a separate temporary cwd.
		var opened struct{ Path string }
		if err = c.request("app.open", map[string]string{"path": filepath.ToSlash(project)}, &opened); err != nil {
			return err
		}
		if !samePCFile(opened.Path, project) {
			return errRejected
		}
	} else {
		params := map[string]any{"command": "document.activate", "params": map[string]int{"document": tab.Index}}
		if err = c.request("engine.execute", params, nil); err != nil {
			return err
		}
	}
	// A fork can inherit its parent's display name until the first save.
	// Check the actual active path, even if app.open echoed the requested path.
	// Never repeat an open or activation on an ambiguous result.
	tab, err = c.document(project, inspectTimeout)
	if err != nil {
		return fmt.Errorf("打开后核对活动工程失败，%w", err)
	}
	if tab == nil || !tab.active {
		return errors.New("无法确认 PhotoCraft 已切换到目标工程，请核对当前标签后再继续编辑")
	}
	return nil
}

// Unsaved never starts the editor and never sends a save command. The active
// document may belong to a different photo. Fail closed if we lose contact.
func (p *PhotoCraft) Unsaved(project string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !strings.EqualFold(filepath.Ext(project), ".pcraft") || !p.workFile(project, false) {
		return false, errors.New("无法确认工程状态，请检查工作副本")
	}
	session, err := p.readSession(true)
	if err != nil || session == nil {
		return false, err
	}
	c, err := session.connect()
	if err != nil {
		return false, err
	}
	defer c.Close()
	tab, err := c.document(project, pcInspectTimeout)
	if err != nil {
		return false, err
	}
	current, err := p.readSession(true)
	if err != nil {
		return false, err
	}
	if current == nil || current.PID != session.PID || current.Port != session.Port || current.Created != session.Created || !bytes.Equal(current.Key, session.Key) {
		return false, errSession
	}
	return tab != nil && tab.Dirty, nil
}
