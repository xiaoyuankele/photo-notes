package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProjectStorageOptIn(t *testing.T) {
	checkout := t.TempDir()
	exe := filepath.Join(checkout, "release", "PhotoNotes.exe")
	private := filepath.Join(checkout, "private")
	root := filepath.Join(private, "workspace")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := projectWorkspace(exe); err != nil || ok {
		t.Fatal("normal install should not change workspace", err)
	}
	if dir, err := exportFolder(root, ".zip"); err != nil || dir != "" {
		t.Fatal("unexpected export default", dir, err)
	}
	if err := os.WriteFile(filepath.Join(private, projectFlag), []byte("photo-notes-v1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := projectWorkspace(exe); err == nil {
		t.Fatal("missing opt-in library must not create a new database")
	}
	if err := os.WriteFile(filepath.Join(root, "studio.sqlite"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	if dir, ok, err := projectWorkspace(exe); err != nil || !ok || dir != root {
		t.Fatal(dir, ok, err)
	}
	for ext, folder := range map[string]string{".zip": "backups", ".json": "exports"} {
		dir, err := exportFolder(root, ext)
		if err != nil || dir != filepath.Join(private, folder) {
			t.Fatal(dir, err)
		}
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			t.Fatal(err)
		}
	}
	for _, k := range []string{"TMP", "TEMP", "TMPDIR", "SQLITE_TMPDIR"} {
		t.Setenv(k, t.TempDir())
	}
	if err := useWorkspaceTemp(root); err != nil {
		t.Fatal(err)
	}
	if os.TempDir() != filepath.Join(root, "tmp") || os.Getenv("SQLITE_TMPDIR") != os.TempDir() {
		t.Fatal(os.TempDir())
	}
}
