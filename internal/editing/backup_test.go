package editing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func inventoryOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// A v0.5.0 first save (no revision), resumed in v0.5.2. The child is a fork
// of the first revision, not a copy of the latest one.
func inventoryFixture(t *testing.T, ext string) (Store, record, record) {
	t.Helper()
	s := Store{Dir: t.TempDir()}
	digestOf := func(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
	parent := record{
		Item: strings.Repeat("a", 32), ID: strings.Repeat("b", 32), Number: 1, Created: "2025-04-03T12:00:00Z",
		Ext: ext, Original: digestOf([]byte("source")), Project: digestOf([]byte("initial")),
	}
	dir, err := s.folder(parent.Item, parent.ID, true)
	inventoryOK(t, err)
	inventoryOK(t, writeRecord(filepath.Join(dir, "draft.json"), parent))
	inventoryOK(t, os.WriteFile(parent.draft(dir), bytes.Repeat([]byte("newer edits"), 50000), 0600))
	var out bytes.Buffer
	img := image.NewGray(image.Rect(0, 0, 12, 8))
	if ext == ".jpg" {
		inventoryOK(t, jpeg.Encode(&out, img, nil))
	} else {
		inventoryOK(t, png.Encode(&out, img))
	}
	for n, text := range []string{"first", "second"} {
		r := parent
		r.Finished = "2025-04-04T12:00:00Z"
		r.Project = digestOf([]byte(text))
		if n != 0 {
			r.Revision = n + 1
		}
		path := snapshotDir(dir, n+1)
		inventoryOK(t, os.Mkdir(path, 0700))
		inventoryOK(t, writeRecord(filepath.Join(path, "version.json"), r))
		inventoryOK(t, os.WriteFile(r.project(dir), []byte(text), 0600))
		inventoryOK(t, os.WriteFile(r.output(dir), out.Bytes(), 0600))
	}
	child := parent
	child.ID, child.Parent, child.Number = strings.Repeat("c", 32), parent.ID, 2
	child.Label, child.BaseRevision, child.Project = "晴日", 1, digestOf([]byte("first"))
	next, err := s.folder(child.Item, child.ID, true)
	inventoryOK(t, err)
	inventoryOK(t, writeRecord(filepath.Join(next, "draft.json"), child))
	inventoryOK(t, os.WriteFile(child.draft(next), []byte("fork edits"), 0600))
	return s, parent, child
}

func TestBackupFilesLegacyHistoryAndAllowlist(t *testing.T) {
	for _, ext := range []string{".png", ".jpg"} {
		t.Run(ext, func(t *testing.T) {
			s, r, child := inventoryFixture(t, ext)
			dir := filepath.Join(s.Dir, r.Item, r.ID)
			for _, extra := range []string{"input.jpg", "session.key", "cache/preview.png", ".collecting-12/V01.pcraft", "saved/secret.txt"} {
				name := filepath.Join(dir, extra)
				inventoryOK(t, os.MkdirAll(filepath.Dir(name), 0700))
				inventoryOK(t, os.WriteFile(name, []byte("private"), 0600))
			}
			files, err := s.BackupFiles(t.Context())
			inventoryOK(t, err)
			again, err := s.BackupFiles(t.Context())
			inventoryOK(t, err)
			if len(files) != 10 || !slices.Equal(files, again) {
				t.Fatal("unstable inventory", len(files))
			}
			last := ""
			count := map[string]int{}
			for _, f := range files {
				path := filepath.Join(s.Dir, f.Path)
				data, err := os.ReadFile(path)
				inventoryOK(t, err)
				stat, err := os.Stat(path)
				inventoryOK(t, err)
				if f.Path <= last || strings.Contains(f.Path, "\\") || f.Item != r.Item || f.Size != stat.Size() || f.ModTime != stat.ModTime().UnixNano() ||
					f.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) || string(data) == "private" {
					t.Fatal("unexpected inventory entry", f)
				}
				count[f.Kind]++
				last = f.Path
			}
			if count["project"] != 4 || count["result"] != 2 || count["metadata"] != 4 {
				t.Fatal(count)
			}
			latest, err := s.verifyHistory(t.Context(), r.Item, r.ID)
			inventoryOK(t, err)
			if latest.Revision != 2 {
				t.Fatal("missing history")
			}
			// Prior to v0.5.2 an inherited draft had no BaseRevision field.
			child.BaseRevision = 0
			data, err := json.Marshal(child)
			inventoryOK(t, err)
			inventoryOK(t, os.WriteFile(filepath.Join(s.Dir, child.Item, child.ID, "draft.json"), data, 0600))
			_, err = s.BackupFiles(t.Context())
			inventoryOK(t, err)
		})
	}
}

type backupGuard struct {
	Engine
	probe func(string) (bool, error)
}

func (g backupGuard) Available() error                  { return nil }
func (g backupGuard) Open(string) error                 { return nil }
func (g backupGuard) Unsaved(name string) (bool, error) { return g.probe(name) }

func TestBackupFilesAfterResume(t *testing.T) {
	s, r, _ := inventoryFixture(t, ".png")
	s.Engine = backupGuard{probe: func(string) (bool, error) { return false, nil }}
	work := r.draft(filepath.Join(s.Dir, r.Item, r.ID))
	inventoryOK(t, os.Remove(work))
	_, err := s.Resume(t.Context(), r.Item, r.ID)
	inventoryOK(t, err)
	hash, err := projectHash(t.Context(), work, nil)
	inventoryOK(t, err)
	if hash != fmt.Sprintf("%x", sha256.Sum256([]byte("second"))) {
		t.Fatal("wrong revision resumed")
	}
	files, err := s.BackupFiles(t.Context())
	inventoryOK(t, err)
	if len(files) != 10 {
		t.Fatal("resume left an alias or lost history")
	}
}

func TestBackupFilesEditorState(t *testing.T) {
	s, r, _ := inventoryFixture(t, ".png")
	work := r.draft(filepath.Join(s.Dir, r.Item, r.ID))
	for _, scenario := range []string{"confirmed exit", "unexpected disconnect", "unknown session", "changed during status check"} {
		t.Run(scenario, func(t *testing.T) {
			probes := 0
			s.Engine = backupGuard{probe: func(name string) (bool, error) {
				if name != work {
					return false, nil
				}
				probes++
				if scenario == "confirmed exit" {
					return false, fmt.Errorf("session: %w", ErrPhotoCraftNotRunning)
				}
				if scenario == "unknown session" {
					return false, errors.New(ErrPhotoCraftNotRunning.Error())
				}
				if probes == 2 {
					if scenario == "unexpected disconnect" {
						return false, errors.New("lost connection")
					}
					inventoryOK(t, os.WriteFile(name, []byte("new save"), 0600))
					return false, ErrPhotoCraftNotRunning
				}
				return false, nil
			}}
			files, err := s.BackupFiles(t.Context())
			if scenario == "confirmed exit" {
				inventoryOK(t, err)
				if len(files) != 10 || probes != 2 || !errors.Is(s.checkSaved(work), ErrPhotoCraftNotRunning) {
					t.Fatal("exit exception leaked to collection or skipped recheck")
				}
			} else if err == nil || len(files) != 0 {
				t.Fatal("unknown state or concurrent save accepted")
			}
		})
	}
}

func TestBackupFilesRejectInconsistency(t *testing.T) {
	for _, scenario := range []string{"unsaved", "work missing", "history gap", "changed project", "missing output", "truncated output", "history source", "parent", "fork", "wrong revision", "number", "trailing json", "oversized", "hard link", "directory link"} {
		t.Run(scenario, func(t *testing.T) {
			s, r, child := inventoryFixture(t, ".png")
			dir := filepath.Join(s.Dir, r.Item, r.ID)
			work := r.draft(dir)
			out := r.output(dir)
			childPath := filepath.Join(s.Dir, r.Item, child.ID, "draft.json")
			change := func(path string, m record) {
				data, err := json.Marshal(m)
				inventoryOK(t, err)
				inventoryOK(t, os.WriteFile(path, data, 0600))
			}
			switch scenario {
			case "unsaved":
				s.Engine = backupGuard{probe: func(name string) (bool, error) { return name == work, nil }}
			case "work missing":
				inventoryOK(t, os.Remove(work))
			case "history gap":
				inventoryOK(t, os.Rename(snapshotDir(dir, 1), snapshotDir(dir, 3)))
			case "changed project":
				inventoryOK(t, os.WriteFile(filepath.Join(snapshotDir(dir, 1), "V01.pcraft"), []byte("other"), 0600))
			case "missing output":
				inventoryOK(t, os.Remove(out))
			case "truncated output":
				st, err := os.Stat(out)
				inventoryOK(t, err)
				inventoryOK(t, os.Truncate(out, st.Size()-4))
			case "history source":
				m, err := readRevision(dir, r.Item, r.ID, 1)
				inventoryOK(t, err)
				m.Original = strings.Repeat("f", 64)
				change(filepath.Join(snapshotDir(dir, 1), "version.json"), m)
			case "parent":
				child.Parent = strings.Repeat("d", 32)
				change(childPath, child)
			case "fork":
				child.Project = strings.Repeat("0", 64)
				change(childPath, child)
			case "wrong revision":
				child.BaseRevision = 2
				change(childPath, child)
			case "number":
				child.Number = 1
				change(childPath, child)
			case "trailing json":
				data, err := os.ReadFile(childPath)
				inventoryOK(t, err)
				inventoryOK(t, os.WriteFile(childPath, append(data, []byte("{}")...), 0600))
			case "oversized":
				inventoryOK(t, os.Truncate(childPath, MaxBackupMetadata+1))
			case "hard link":
				if err := os.Link(work, filepath.Join(s.Dir, "alias")); err != nil {
					t.Skip(err)
				}
				if _, err := projectHash(t.Context(), work, nil); !errors.Is(err, badPath) {
					t.Fatal("aliased working file accepted by projectHash", err)
				}
			case "directory link":
				if runtime.GOOS == "windows" {
					// A junction does not require elevated symbolic-link privileges.
					inventoryOK(t, os.Mkdir(filepath.Join(dir, "target"), 0700))
					cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", "linked", "target")
					cmd.Dir = dir
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Skipf("junction unavailable: %v %s", err, out)
					}
				} else if err := os.Symlink(t.TempDir(), filepath.Join(dir, "linked")); err != nil {
					t.Skip(err)
				}
			}
			if files, err := s.BackupFiles(t.Context()); err == nil || len(files) != 0 {
				t.Fatal("accepted incomplete or unsafe inventory", err)
			}
		})
	}
}

func TestBackupFilesCancellation(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "edits")}
	files, err := s.BackupFiles(t.Context())
	inventoryOK(t, err)
	if len(files) > 0 {
		t.Fatal(files)
	}
	if _, err = os.Stat(s.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created a directory during preview", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = s.BackupFiles(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
