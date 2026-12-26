package editing

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := p.readSession(true); err == nil {
		t.Fatal("lost session accepted")
	}
	if created != 0 {
		info.Created++
		write()
		if state, err := p.savedSession(); err != nil || state != nil {
			t.Fatal("stale PID accepted", err)
		}
	}
}

func TestPhotoCraftIncompleteState(t *testing.T) {
	project := filepath.Join(t.TempDir(), "same.pcraft")
	encoded, _ := json.Marshal(project)
	path := string(encoded)
	for name, docs := range map[string]string{
		"missing dirty": `[{"index":0,"path":` + path + `}]`,
		"null dirty":    `[{"index":0,"path":` + path + `,"dirty":null}]`,
		"relative":      `[{"index":0,"path":"same.pcraft","dirty":true}]`,
		"missing path":  `[{"index":0,"dirty":true}]`,
		"duplicate":     `[{"index":0,"path":` + path + `,"dirty":false},{"index":1,"path":` + path + `,"dirty":true}]`,
		"index":         `[{"index":1,"path":` + path + `,"dirty":false}]`,
		"lost":          "",
	} {
		t.Run(name, func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			go func() {
				defer server.Close()
				var req struct{ ID int }
				if json.NewDecoder(server).Decode(&req) == nil && docs != "" {
					_ = json.NewEncoder(server).Encode(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{"documents": json.RawMessage(docs)}})
				}
			}()
			c := pcClient{Conn: client, scanner: bufio.NewScanner(client)}
			if _, err := c.document(project, pcInspectTimeout); err == nil {
				t.Fatal("ambiguous state accepted")
			}
		})
	}
}

func TestPhotoCraftConfirmActivePath(t *testing.T) {
	dir := t.TempDir()
	v1, v2 := filepath.Join(dir, "V01.pcraft"), filepath.Join(dir, "V02.pcraft")
	// Both names may be V01 until the fork's first save, even when V02 is active.
	docs := []map[string]any{
		{"index": 0, "path": v1, "dirty": false, "name": "V01.pcraft"},
		{"index": 1, "path": v2, "dirty": false, "name": "V01.pcraft"},
	}
	for _, tc := range []struct {
		name     string
		existing bool
		active   any
		ok       bool
	}{
		{"open stayed on V1", false, 0, false},
		{"activation stayed on V1", true, 0, false},
		{"missing active", false, nil, false},
		{"invalid active", false, 2, false},
		{"open with inherited name", false, 1, true},
		{"activate with inherited name", true, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			c := pcClient{Conn: client, scanner: bufio.NewScanner(client)}
			before := docs[:1]
			command := "app.open"
			if tc.existing {
				before = docs
				command = "document.activate"
			}
			replies := []struct {
				command string
				result  any
			}{
				{"session.inspect", map[string]any{"active": 0, "documents": before}},
				{command, map[string]string{"path": v2}},
				{"session.inspect", map[string]any{"active": tc.active, "documents": docs}},
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				defer server.Close()
				_ = server.SetDeadline(time.Now().Add(3 * time.Second))
				dec, enc := json.NewDecoder(server), json.NewEncoder(server)
				for i, r := range replies {
					var req struct {
						Method string
						Params struct{ Command string }
					}
					if err := dec.Decode(&req); err != nil {
						t.Error(err)
						return
					}
					method := req.Method
					if method == "engine.execute" {
						method = req.Params.Command
					}
					if method != r.command {
						t.Errorf("step %d: got %s, want %s", i, method, r.command)
						return
					}
					if err := enc.Encode(map[string]any{"id": i + 1, "ok": true, "result": r.result}); err != nil {
						t.Error(err)
						return
					}
				}
			}()
			err := c.openDocument(v2, pcInspectTimeout)
			<-done
			if (err == nil) != tc.ok {
				t.Fatalf("active=%v, open returned %v", tc.active, err)
			}
		})
	}
}

func TestPhotoCraftUnresponsive(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	go func() { var request any; _ = json.NewDecoder(server).Decode(&request) }()
	c := pcClient{Conn: client, scanner: bufio.NewScanner(client)}
	if err := c.requestWithin("engine.execute", nil, nil, 50*time.Millisecond); !errors.Is(err, errConnection) {
		t.Fatal(err)
	}
}

func TestPhotoCraftSeparateInstallation(t *testing.T) {
	root, install := t.TempDir(), t.TempDir()
	t.Setenv("PHOTO_NOTES_PHOTOCRAFT_DIR", "")
	dir := filepath.Join(install, "editors", "photocraft")
	if e := os.MkdirAll(filepath.Join(dir, "PhotoCraft.app"), 0700); e != nil {
		t.Fatal(e)
	}
	p := NewPhotoCraftWithInstall(root, install)
	gui, cli := photoCraftBins(dir, runtime.GOOS)
	if p.gui != gui || p.cli != cli || p.root != root || !strings.HasPrefix(p.sessionFile(), root+string(os.PathSeparator)) {
		t.Fatal("wrong root")
	}
	override := t.TempDir()
	t.Setenv("PHOTO_NOTES_PHOTOCRAFT_DIR", override)
	p = NewPhotoCraftWithInstall(root, install)
	gui, cli = photoCraftBins(override, runtime.GOOS)
	if p.gui != gui || p.cli != cli {
		t.Fatal("override ignored")
	}
}

func TestPhotoCraftLongDiagnostic(t *testing.T) {
	var log photoCraftLog
	log.Write([]byte(strings.Repeat("x", 24000)))
	log.Write([]byte("disk full /private/photo"))
	if got := log.message(true); !strings.Contains(got, "磁盘") || strings.Contains(got, "private") {
		t.Fatal(got)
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
		if e := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 320+len(files), 200))); e != nil {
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
	quit := func(p *PhotoCraft) {
		s, e := p.savedSession()
		if e != nil || s == nil {
			return
		}
		c, err := s.connect()
		if err != nil {
			t.Error(err)
			return
		}
		started := time.Now()
		quitErr := c.requestWithin("app.quit", nil, nil, 10*time.Second)
		c.Close()
		// The acknowledgement can precede process teardown by several seconds.
		// A recycled PID is not the instance that this test started.
		for {
			created, alive := pcProcess(s.PID)
			if !alive || (s.Created != 0 && created != 0 && created != s.Created) {
				t.Logf("isolated editor PID %d exited in %s (quit response: %v)", s.PID, time.Since(started).Round(time.Millisecond), quitErr)
				return
			}
			if time.Since(started) >= 30*time.Second {
				t.Fatalf("isolated editor PID %d still running after 30s (quit response: %v)", s.PID, quitErr)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	defer quit(p)
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	started := time.Now()
	check(p.Open(files[0]))
	t.Logf("cold open and active path verified in %s", time.Since(started).Round(time.Millisecond))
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
	// Use short-lived authenticated connections just like the adapter.
	request := func(method string, params, result any) error {
		c, e := s.connect()
		if e != nil {
			return e
		}
		defer c.Close()
		return c.request(method, params, result)
	}
	tabs := func(n, active int) {
		t.Helper()
		var session struct {
			Active    int
			Documents []pcDocument
		}
		check(request("engine.execute", map[string]string{"command": "session.inspect"}, &session))
		if len(session.Documents) != n || session.Active != active {
			t.Fatalf("expected %d documents, active %d; got %+v", n, active, session)
		}
	}
	tabs(2, 0)
	check(request("engine.execute", map[string]any{"command": "layer.new.layer", "params": map[string]string{"name": "Test"}}, nil))
	for i, path := range files {
		dirty, e := reloaded.Unsaved(path)
		check(e)
		if dirty != (i == 0) {
			t.Fatal("dirty state belongs only to document 0")
		}
	}
	for i := 0; i < 6; i++ {
		check(request("engine.execute", map[string]any{"command": "document.activate", "params": map[string]int{"document": (i + 1) % 2}}, nil))
		for j, path := range files {
			dirty, e := p.Unsaved(path)
			check(e)
			if dirty != (j == 0) {
				t.Fatal("wrong tab after switch")
			}
		}
	}
	t.Log("same names, 6 switches: A dirty, B clean")
	snapshot := filepath.Join(root, "edits", "snapshot.pcraft")
	out := filepath.Join(root, "edits", "retry.png")
	check(os.WriteFile(snapshot, []byte("invalid"), 0600))
	if _, e := p.Convert(t.Context(), snapshot, out); e == nil {
		t.Fatal("invalid snapshot accepted")
	} else {
		t.Log(e)
	}
	b, e := os.ReadFile(files[1])
	check(e)
	check(os.WriteFile(snapshot, b, 0600))
	_, e = p.Convert(t.Context(), snapshot, out)
	check(e)
	result, e := os.ReadFile(out)
	check(e)
	img, e := png.Decode(bytes.NewReader(result))
	check(e)
	if img.Bounds().Dx() != 321 {
		t.Fatal("exported active A instead of snapshot B")
	}
	tabs(2, 0)
	if dirty, e := p.Unsaved(files[0]); !dirty || e != nil {
		t.Fatal("lost dirty A", e)
	}
	t.Log("retry exported snapshot B width 321 while A active and dirty")
	var saved struct{ Path string }
	check(request("app.save", nil, &saved))
	if !samePCFile(saved.Path, files[0]) {
		t.Fatal("saved the wrong file")
	}
	check(request("engine.execute", map[string]string{"command": "file.close"}, nil))
	tabs(1, 0)
	if dirty, e := p.Unsaved(files[0]); dirty || e != nil {
		t.Fatal("closed tab", e)
	}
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
	if err := request("app.open", map[string]string{"path": filepath.ToSlash(other)}, nil); !errors.Is(err, errRejected) {
		t.Fatal("expected out-of-root rejection", err)
	}
	store := Store{Dir: filepath.Join(root, "edits"), Engine: p}
	item := strings.Repeat("a", 32)
	input, e := os.ReadFile(filepath.Join(filepath.Dir(files[0]), "input.png"))
	check(e)
	source := func(_ context.Context, w io.Writer) (string, error) {
		_, e := w.Write(input)
		return fmt.Sprintf("%x", sha256.Sum256(input)), e
	}
	state, e := store.Start(t.Context(), item, "", ".png", "backup.png", source, 0)
	check(e)
	if state.OpenFailed {
		t.Fatal(state.Warning)
	}
	check(request("engine.execute", map[string]any{"command": "layer.new.layer", "params": map[string]string{"name": "Backup"}}, nil))
	if _, e := store.BackupFiles(t.Context()); !errors.Is(e, errUnsaved) {
		t.Fatal("expected unsaved backup block", e)
	}
	check(request("app.save", nil, &saved))
	onDisk, e := os.ReadFile(saved.Path)
	check(e)
	quit(p)
	inventory, e := store.BackupFiles(t.Context())
	check(e)
	found := false
	for _, entry := range inventory {
		if entry.Kind == "project" && entry.SHA256 == fmt.Sprintf("%x", sha256.Sum256(onDisk)) {
			found = true
		}
	}
	if !found {
		t.Fatal("saved project missing from backup inventory")
	}
	rows := store.PlanCollect(t.Context(), item, source)
	if len(rows) != 1 || rows[0].Status != "failed" || !strings.Contains(rows[0].Message, "已退出") {
		t.Fatal("expected collect blocked", rows)
	}
	t.Log("backup blocked while dirty, saved project SHA-256 matched backup inventory after exit, collection blocked")
	if _, e := p.Unsaved(files[0]); !errors.Is(e, ErrPhotoCraftNotRunning) {
		t.Fatal("expected disk-only backup status", e)
	}
	disk, e := os.ReadFile(files[0])
	check(e)
	if !bytes.Equal(disk, data) {
		t.Fatal("saved project changed on exit")
	}
	t.Log("saved project byte-identical after exit, ErrPhotoCraftNotRunning returned")
	if _, e := p.Unsaved(files[1]); e == nil {
		t.Fatal("expired session reported clean")
	}
	check(p.Open(files[1]))
	if dirty, e := reloaded.Unsaved(files[1]); dirty || e != nil {
		t.Fatal("reconnect", e)
	}
	for i, path := range files {
		var original bytes.Buffer
		check(png.Encode(&original, image.NewNRGBA(image.Rect(0, 0, 320+i, 200))))
		got, e := os.ReadFile(filepath.Join(filepath.Dir(path), "input.png"))
		check(e)
		if !bytes.Equal(got, original.Bytes()) {
			t.Fatal("source changed")
		}
	}
	t.Log("expired session rejected, restart reconnected, both PNG inputs byte-identical")
	restarted, e := p.savedSession()
	check(e)
	if restarted == nil {
		t.Fatal("editor not restarted after exit")
	}
	restoredRoot := t.TempDir()
	restored := NewPhotoCraftWithInstall(restoredRoot, root)
	if restored.gui != p.gui || restored.cli != p.cli {
		t.Fatal("installation changed")
	}
	restoredPath := filepath.Join(restoredRoot, "edits", "乙", filepath.Base(files[1]))
	check(os.MkdirAll(filepath.Dir(restoredPath), 0700))
	check(os.WriteFile(restoredPath, data, 0600))
	if restored.workFile(files[1], false) || p.workFile(restoredPath, false) {
		t.Fatal("cross-root access")
	}
	defer quit(restored)
	check(restored.Open(restoredPath))
	rs, e := restored.savedSession()
	check(e)
	if rs == nil || rs.PID == restarted.PID || rs.Port == restarted.Port || bytes.Equal(rs.Key, restarted.Key) {
		t.Fatal("shared session")
	}
	rc, e := rs.connect()
	check(e)
	defer rc.Close()
	check(rc.request("engine.execute", map[string]any{"command": "layer.new.layer", "params": map[string]string{"name": "Restored"}}, nil))
	if dirty, e := restored.Unsaved(restoredPath); !dirty || e != nil {
		t.Fatal("restored state", e)
	}
	if dirty, e := p.Unsaved(files[1]); dirty || e != nil {
		t.Fatal("old state", e)
	}
	check(rc.request("app.save", nil, &saved))
	if !samePCFile(saved.Path, restoredPath) {
		t.Fatal("wrong root saved")
	}
	original, e := os.ReadFile(files[1])
	check(e)
	if !bytes.Equal(original, b) {
		t.Fatal("original workspace changed")
	}
	t.Log("two simultaneous roots: distinct PID/port/key, restored dirty, original clean and unchanged")
}
