package editing

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A copy of this test executable stands in for the upstream binaries. The
// default test suite never runs a real external application or opens the GUI.
func TestMain(m *testing.M) {
	if root := os.Getenv("PHOTO_NOTES_TEST_PC_ROOT"); root != "" {
		os.Exit(fakePhotoCraft(root))
	}
	os.Exit(m.Run())
}

func fakePhotoCraft(root string) int {
	cwd, _ := os.Getwd()
	scratch := filepath.Join(root, "scratch", "photocraft")
	if cwd != scratch || os.Getenv("PHOTOCRAFT_CONFIG_DIR") != filepath.Join(root, "editors", "PhotoCraftData") ||
		os.Getenv("PHOTOCRAFT_CONTROL_PORT") != "" || os.Getenv("TEMP") != scratch || os.Getenv("TMP") != scratch ||
		os.Getenv("TMPDIR") != scratch || os.Getenv("SQLITE_TMPDIR") != scratch {
		return 2
	}
	if len(os.Args) >= 4 {
		switch os.Args[1] {
		case "--new-instance":
			if os.Args[2] == "--" && filepath.Ext(os.Args[3]) == ".pcraft" {
				time.Sleep(100 * time.Millisecond)
				return 0
			}
		case "convert":
			if os.WriteFile(os.Args[3], []byte(strings.Join(os.Args[1:], "\n")), 0600) == nil {
				return 0
			}
		}
	}
	return 2
}

func fakePC(t *testing.T) (*PhotoCraft, string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "edits", "春日 人像 & 两帧", ".creating-01")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PHOTO_NOTES_PHOTOCRAFT_DIR", t.TempDir())
	t.Setenv("PHOTO_NOTES_TEST_PC_ROOT", root)
	t.Setenv("PHOTOCRAFT_CONTROL_PORT", "1234")
	p := NewPhotoCraft(root)
	if p.Available() == nil {
		t.Fatal("missing editor accepted")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p.cli), 0700); err != nil {
		t.Fatal(err)
	}
	bin, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{p.cli, p.gui} {
		if err := os.WriteFile(file, bin, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Available(); err != nil {
		t.Fatal(err)
	}
	return p, dir
}

func TestPhotoCraftConversion(t *testing.T) {
	p, dir := fakePC(t)
	originalTemp := os.Getenv("TEMP")
	img := filepath.Join(dir, "input.jpg")
	project := filepath.Join(dir, "V01-draft.pcraft")
	if err := os.WriteFile(img, []byte("jpeg"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ src, dst, flags string }{
		{img, project, ""},
		{project, filepath.Join(dir, "V01.jpg"), "\n--metadata\nscrub\n--quality\n95"},
		{project, filepath.Join(dir, "V01.png"), "\n--metadata\nscrub"},
	} {
		if warning, err := p.Convert(t.Context(), c.src, c.dst); err != nil || warning != "" {
			t.Fatalf("Convert %q: %s %v", c.dst, warning, err)
		}
		got, err := os.ReadFile(c.dst)
		if err != nil || string(got) != "convert\n"+c.src+"\n"+c.dst+c.flags {
			t.Fatalf("unexpected arguments: %q %v", got, err)
		}
	}
	if os.Getenv("TEMP") != originalTemp || os.Getenv("PHOTOCRAFT_CONTROL_PORT") != "1234" {
		t.Fatal("child settings leaked to parent")
	}
	prefs := filepath.Join(p.root, "editors", "PhotoCraftData", "preferences.json")
	if b, err := os.ReadFile(prefs); err != nil || !bytes.Contains(b, []byte(`"automaticallyCheckUpdates":false`)) {
		t.Fatal("offline preferences not seeded")
	}
	if err := os.WriteFile(prefs, []byte("user"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := p.command(exec.Command(p.cli)); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(prefs); err != nil || string(b) != "user" {
		t.Fatal("existing preferences overwritten")
	}
	other := filepath.Join(p.root, "outside.jpg")
	if err := os.WriteFile(other, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][2]string{
		{img, project},
		{other, filepath.Join(dir, "other.pcraft")},
		{project, filepath.Join(p.root, "outside-new.jpg")},
		{project, filepath.Join(dir, "unexpected.exe")},
	} {
		if _, err := p.Convert(t.Context(), bad[0], bad[1]); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	if p.Open(img) == nil {
		t.Fatal("opened a non-project")
	}
	if err := p.Open(project); err != nil {
		t.Fatal(err)
	}
	if err := p.Open(project); err == nil || !strings.Contains(err.Error(), "已在") {
		t.Fatalf("unexpected repeat-open result: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		p.mu.Lock()
		done := len(p.open) == 0
		p.mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("GUI process wasn't reaped")
		}
		time.Sleep(10 * time.Millisecond)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := p.Convert(ctx, img, filepath.Join(dir, "abort.pcraft")); err == nil || !strings.Contains(err.Error(), "取消") {
		t.Fatalf("cancelled context: %v", err)
	}
}

func TestPhotoCraftPaths(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{root, filepath.Join(root, "PhotoCraft.app"), filepath.Join(root, "PhotoCraft.app", "Contents", "MacOS")} {
		gui, cli := photoCraftBins(dir, "darwin")
		base := filepath.Join(root, "PhotoCraft.app", "Contents", "MacOS")
		if gui != filepath.Join(base, "PhotoCraft") || cli != filepath.Join(base, "photocraft-cli") {
			t.Fatal("unexpected macOS bundle paths", gui, cli)
		}
	}
	t.Setenv("PHOTO_NOTES_PHOTOCRAFT_DIR", "relative")
	if NewPhotoCraft(root).Available() == nil {
		t.Fatal("accepted relative editor override")
	}
	dir := filepath.Join(root, "edits")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "redirect")); err == nil {
		if NewPhotoCraft(root).workFile(filepath.Join(dir, "redirect", "export.jpg"), true) {
			t.Fatal("allowed output through symlink")
		}
	}
}

func TestPhotoCraftDiagnostics(t *testing.T) {
	var l photoCraftLog
	l.Write([]byte("warning: lossy compression\r\nwarning: 2 layer(s) flattened; layers, masks and blend modes are not kept\n"))
	if l.message(false) != "" {
		t.Fatal("reported intentional conversion")
	}
	l.Write([]byte("warning: missing ICC profile in /private/portrait.jpg\n"))
	if got := l.message(false); !strings.Contains(got, "色彩") || strings.Contains(got, "private") {
		t.Fatalf("wrong warning: %s", got)
	}
	l.Write([]byte("disk full: /private/family/portrait.jpg\n" + strings.Repeat("A", 32768)))
	if got := l.message(true); len(l.data) > 16384 || !strings.Contains(got, "磁盘") || strings.Contains(got, "private") {
		t.Fatalf("wrong failure: %s", got)
	}
}

// Opt in only after the upstream bundle has been verified. No GUI or user data.
func TestOfficialPhotoCraftCLI(t *testing.T) {
	if os.Getenv("PHOTO_NOTES_RUN_EDITOR_TESTS") != "1" || !filepath.IsAbs(os.Getenv("PHOTO_NOTES_PHOTOCRAFT_DIR")) {
		t.Skip("requires the verified PhotoCraft directory and explicit opt-in")
	}
	root := t.TempDir()
	p := NewPhotoCraft(root)
	for _, ext := range []string{".png", ".jpg"} {
		dir := filepath.Join(root, "edits", "样片 副本", ext[1:])
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		img := image.NewNRGBA(image.Rect(0, 0, 179, 103))
		img.Set(5, 7, color.NRGBA{R: 20, G: 180, B: 38, A: 121})
		var b bytes.Buffer
		if ext == ".jpg" {
			if err := jpeg.Encode(&b, img, nil); err != nil {
				t.Fatal(err)
			}
		} else if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		src := filepath.Join(dir, "input"+ext)
		draft := filepath.Join(dir, "V01-draft.pcraft")
		dest := filepath.Join(dir, "V01"+ext)
		if err := os.WriteFile(src, b.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		if warning, err := p.Convert(t.Context(), src, draft); err != nil || warning != "" {
			t.Fatalf("project: %s %v", warning, err)
		}
		z, err := zip.OpenReader(draft)
		if err != nil {
			t.Fatal(err)
		}
		z.Close()
		if warning, err := p.Convert(t.Context(), draft, dest); err != nil || warning != "" {
			t.Fatalf("image: %s %v", warning, err)
		}
		out, err := os.ReadFile(dest)
		if err != nil {
			t.Fatal(err)
		}
		loaded, _, err := image.Decode(bytes.NewReader(out))
		if err != nil || loaded.Bounds() != img.Bounds() {
			t.Fatal("invalid output dimensions", err)
		}
		if _, _, _, a := loaded.At(5, 7).RGBA(); ext == ".png" && a != 121*0x101 {
			t.Fatal("PNG alpha changed", a)
		}
		if data, err := os.ReadFile(src); err != nil || !bytes.Equal(data, b.Bytes()) {
			t.Fatal("input changed", err)
		}
		t.Log(runtime.GOOS, ext, img.Bounds().Size(), len(out))
	}
}
