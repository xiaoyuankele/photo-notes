package photos

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestSkipWindowsJunction(t *testing.T) {
	db := testDB(t)
	base, target := t.TempDir(), t.TempDir()
	picture(t, filepath.Join(target, "outside.jpg"), false)
	link := filepath.Join(base, "联接")
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		`New-Item -ItemType Junction -Path $env:TEST_LINK -Target $env:TEST_TARGET -ErrorAction Stop | Out-Null`)
	cmd.Env = append(os.Environ(), "TEST_LINK="+link, "TEST_TARGET="+target)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("junction creation not available: %v %s", err, output)
	}
	if _, err := Scan(db, link); err == nil {
		t.Fatal("accepted a junction as a source directory")
	}
	s, err := Scan(db, base)
	check(t, err)
	if s.Count != 0 {
		t.Fatal("followed a junction during the scan")
	}
}
