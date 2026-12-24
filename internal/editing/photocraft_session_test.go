package editing

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestPhotoCraftRejectsWrongServer(t *testing.T) {
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	result := make(chan error, 1)
	go func() {
		c, err := listener.Accept()
		if err != nil {
			result <- err
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		decoder := json.NewDecoder(c)
		var message struct {
			Method string
			ID     int
		}
		if decoder.Decode(&message) != nil || message.Method != "auth.challenge" {
			result <- errors.New("unexpected handshake")
			return
		}
		_ = json.NewEncoder(c).Encode(map[string]any{"id": message.ID, "ok": true, "result": map[string]string{"serverNonce": pcSecret(), "serverProof": pcSecret()}})
		if decoder.Decode(&message) == nil {
			result <- errors.New("sent credentials to an unauthenticated server")
			return
		}
		result <- nil
	}()
	if _, err := connectPC(listener.Addr().(*net.TCPAddr).Port, pcSecret()); !errors.Is(err, errAuth) {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func pcAlive(pid int) bool { _, ok := pcProcess(pid); return ok }

func TestPhotoCraftSessionKey(t *testing.T) {
	key := pcSecret()
	protected, e := pcProtect([]byte(key))
	if e != nil {
		t.Fatal(e)
	}
	plain, e := pcUnprotect(protected)
	if e != nil || string(plain) != key {
		t.Fatal("session key did not roundtrip")
	}
	if runtime.GOOS == "windows" && bytes.Contains(protected, plain) {
		t.Fatal("plaintext session key")
	}
	if !pcAlive(os.Getpid()) {
		t.Fatal("test process must be alive")
	}
	p := NewPhotoCraft(t.TempDir())
	path := p.sessionFile()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	created, _ := pcProcess(os.Getpid())
	info := pcSession{PID: os.Getpid(), Port: 12345, Key: protected, Created: created}
	write := func() {
		data, err := json.Marshal(info)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	if state, err := p.savedSession(); err != nil || state == nil || state.PID != info.PID {
		t.Fatal("active session lost", err)
	}
	if created != 0 {
		info.Created++
		write()
		if state, err := p.savedSession(); err != nil || state != nil {
			t.Fatal("stale PID accepted", err)
		}
	}
}

// Opt-in, isolated integration check. Only opens synthetic documents in the
// temporary workspace and quits the instance started by that same workspace.
func TestOfficialPhotoCraftTabs(t *testing.T) {
	if os.Getenv("PHOTO_NOTES_TEST_TABS") != "1" || !filepath.IsAbs(os.Getenv("PHOTO_NOTES_PHOTOCRAFT_DIR")) {
		t.Skip("requires the verified editor and a dedicated desktop test")
	}
	root := t.TempDir()
	p := NewPhotoCraft(root)
	var files []string
	for _, name := range []string{"甲", "乙"} {
		dir := filepath.Join(root, "edits", name)
		if e := os.MkdirAll(dir, 0700); e != nil {
			t.Fatal(e)
		}
		src := filepath.Join(dir, "input.png")
		var buf bytes.Buffer
		if e := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 320, 200))); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(src, buf.Bytes(), 0600); e != nil {
			t.Fatal(e)
		}
		dst := filepath.Join(dir, "同名 V01.pcraft")
		if _, e := p.Convert(t.Context(), src, dst); e != nil {
			t.Fatal(e)
		}
		files = append(files, dst)
	}
	quit := func() {
		s, e := p.savedSession()
		if e != nil || s == nil {
			return
		}
		c, err := s.connect()
		if err != nil {
			t.Error(err)
			return
		}
		_ = c.request("app.quit", nil, nil)
		c.Close()
		deadline := time.Now().Add(10 * time.Second)
		for pcAlive(s.PID) && time.Now().Before(deadline) {
			time.Sleep(35 * time.Millisecond)
		}
		if pcAlive(s.PID) {
			t.Error("test process did not exit")
		}
	}
	defer quit()
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	check(p.Open(files[0]))
	s, e := p.savedSession()
	check(e)
	if s == nil {
		t.Fatal("no active editor")
	}
	check(p.Open(files[1]))
	reloaded := NewPhotoCraft(root)
	check(reloaded.Open(files[0]))
	again, e := reloaded.savedSession()
	check(e)
	if again == nil || again.PID != s.PID {
		t.Fatal("did not reuse original window")
	}
	c, e := s.connect()
	check(e)
	defer c.Close()
	tabs := func(n, active int) {
		t.Helper()
		var session struct {
			Active    int
			Documents []pcDocument
		}
		check(c.request("engine.execute", map[string]string{"command": "session.inspect"}, &session))
		if len(session.Documents) != n || session.Active != active {
			t.Fatalf("expected %d documents, active %d; got %+v", n, active, session)
		}
	}
	tabs(2, 0)
	check(c.request("engine.execute", map[string]any{"command": "layer.new.layer", "params": map[string]string{"name": "Test"}}, nil))
	for i, path := range files {
		dirty, e := reloaded.Unsaved(path)
		check(e)
		if dirty != (i == 0) {
			t.Fatal("dirty state belongs only to document 0")
		}
	}
	var saved struct{ Path string }
	check(c.request("app.save", nil, &saved))
	if !samePCFile(saved.Path, files[0]) {
		t.Fatal("saved the wrong file")
	}
	check(c.request("engine.execute", map[string]string{"command": "file.close"}, nil))
	tabs(1, 0)
	check(reloaded.Open(files[0]))
	tabs(2, 1)
	if dirty, e := p.Unsaved(files[0]); dirty || e != nil {
		t.Fatal("expected clean reopened project", e)
	}
	// Only the configured edits tree can be addressed by the control channel.
	other := filepath.Join(root, "other.pcraft")
	data, e := os.ReadFile(files[0])
	check(e)
	check(os.WriteFile(other, data, 0600))
	if err := c.request("app.open", map[string]string{"path": filepath.ToSlash(other)}, nil); err == nil {
		t.Fatal("out-of-root document accepted")
	}
	quit()
	check(p.Open(files[1]))
	restarted, e := p.savedSession()
	check(e)
	if restarted == nil {
		t.Fatal("editor not restarted after exit")
	}
}
