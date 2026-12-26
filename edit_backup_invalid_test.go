package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRejectDamagedEditBackup(t *testing.T) {
	src, pc, _, id := editFixture(t)
	v, err := src.StartEdit(id, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(pc.opened, synthPNG(t, 160), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = src.FinishEdit(id, v.Active); err != nil {
		t.Fatal(err)
	}
	path, err := src.snapshotWithEdits(filepath.Join(t.TempDir(), "valid.zip"))
	if err != nil {
		t.Fatal(err)
	}
	live := restoreStudio(t, t.TempDir())
	preview, err := live.prepareRestore(path)
	if err != nil || !preview.HasEdits || preview.Results != 1 {
		t.Fatal("unmodified archive must pass", preview, err)
	}
	live.CancelRestore(preview.Token)
	srcZip, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer srcZip.Close()

	base := "edits/" + id + "/" + v.Active + "/"
	project := base + "saved/V01.pcraft"
	for _, tc := range []struct{ name, target, change string }{
		{"no-manifest", "manifest.json", "omit"},
		{"no-working-copy", base + filepath.Base(pc.opened), "omit"},
		{"no-history", base + "saved/version.json", "omit"},
		{"no-project", project, "omit"},
		{"different-result", base + "saved/V01.png", "replace"},
		{"duplicate", project, "duplicate"},
		{"symlink", project, "link"},
		{"traversal", project, "edits/../../escaped"},
		{"backslash", project, `edits\..\..\escaped`},
		{"session", project, base + "photo-notes-session.json"},
		{"extra-input", project, base + "input.png"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			z := zip.NewWriter(&buf)
			found := false
			for _, f := range srcZip.File {
				if f.Name != tc.target {
					if err := z.Copy(f); err != nil {
						t.Fatal(err)
					}
					continue
				}
				found = true
				entry := *f
				switch tc.change {
				case "omit":
					continue
				case "replace":
					// A different valid PNG with a fresh ZIP CRC must still fail the manifest.
					w, err := z.Create(f.Name)
					if err != nil {
						t.Fatal(err)
					}
					if _, err = w.Write(synthPNG(t, 220)); err != nil {
						t.Fatal(err)
					}
					continue
				case "link":
					entry.SetMode(os.ModeSymlink | 0600)
				default:
					if err := z.Copy(f); err != nil {
						t.Fatal(err)
					}
					if tc.change != "duplicate" {
						entry.Name = tc.change
					}
				}
				if err := z.Copy(&entry); err != nil {
					t.Fatal(err)
				}
			}
			if err := z.Close(); err != nil || !found {
				t.Fatal("could not modify", tc.target, err)
			}
			bad := filepath.Join(t.TempDir(), "bad.zip")
			if err := os.WriteFile(bad, buf.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			if p, err := live.prepareRestore(bad); err == nil || p != nil || live.restore.preview != "" {
				t.Fatal("invalid archive produced a usable preview", p, err)
			}
			if dir, err := activeWorkspace(live.data); err != nil || dir != live.data {
				t.Fatal("active workspace changed", dir, err)
			}
			if sessions, err := live.Sessions(); err != nil || len(sessions) != 0 {
				t.Fatal("rejected archive modified the live database", err)
			}
			if _, err := os.Lstat(filepath.Join(live.data, "escaped")); !os.IsNotExist(err) {
				t.Fatal("entry escaped the isolated preview", err)
			}
		})
	}
}
