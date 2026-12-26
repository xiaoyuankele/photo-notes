package editing

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// The original v0.5.0 saved/ directory is revision 1. New revisions are
// published alongside it with a single rename. Open tabs keep the same
// working path and never receive a path into a frozen snapshot.
type Revision struct {
	Revision int    `json:"revision"`
	Finished string `json:"finished"`
	Ready    bool   `json:"ready"`
	Project  bool   `json:"project"`
}

func safeBase(name string) string {
	var out []rune
	for _, r := range name {
		if len(out) >= 36 {
			break
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' {
			r = '_'
		}
		out = append(out, r)
	}
	return string(out)
}

func (r record) draft(dir string) string {
	if r.Label == "" {
		return filepath.Join(dir, r.stem()+"-draft.pcraft")
	}
	return filepath.Join(dir, fmt.Sprintf("%s_%s-%s.pcraft", r.Label, r.stem(), r.ID[:6]))
}
func snapshotDir(dir string, n int) string {
	if n <= 1 {
		return filepath.Join(dir, "saved")
	}
	return filepath.Join(dir, fmt.Sprintf("saved-%06d", n))
}

func latest(dir, item, id string) (record, []Revision, error) {
	entries, e := os.ReadDir(dir)
	if e != nil {
		return record{}, nil, e
	}
	var revs []int
	for _, entry := range entries {
		file := entry.Name()
		if file == "saved" {
			revs = append(revs, 1)
			continue
		}
		if strings.HasPrefix(file, "saved-") {
			n, e := strconv.Atoi(file[6:])
			if e == nil && n > 1 && snapshotDir(dir, n) == filepath.Join(dir, file) {
				revs = append(revs, n)
			}
		}
	}
	if len(revs) == 0 {
		r, e := readRevision(dir, item, id, 0)
		return r, nil, e
	}
	slices.Sort(revs)
	r, e := readRevision(dir, item, id, revs[len(revs)-1])
	if e != nil {
		return record{}, nil, e
	}
	history := make([]Revision, 0, len(revs)-1)
	for i := len(revs) - 2; i >= 0; i-- {
		old, err := readRevision(dir, item, id, revs[i])
		if err != nil {
			continue
		}
		history = append(history, Revision{old.Revision, old.Finished, regular(old.output(dir)), regular(old.project(dir))})
	}
	return r, history, nil
}

// The gallery badge is a hint; Finish compares hashes even when timestamps match.
func modifiedSinceSnapshot(r record, dir string) bool {
	a, err := os.Lstat(r.draft(dir))
	if err != nil || !a.Mode().IsRegular() {
		return false
	}
	b, err := os.Lstat(r.project(dir))
	if err != nil {
		return true
	}
	return a.Size() != b.Size() || a.ModTime().After(b.ModTime())
}

// Resume uses the existing working document, including edits saved after the
// last render. If it is missing, rebuild from a verified snapshot, never by
// flattening the rendered JPEG/PNG or replacing an existing file.
func (s Store) Resume(ctx context.Context, item, id string) (State, error) {
	if e := s.Engine.Available(); e != nil {
		return State{}, e
	}
	m, dir, e := s.lookup(item, id)
	if e != nil {
		return State{}, e
	}
	if m.Finished == "" {
		return s.open(item, m, dir)
	}
	path := m.draft(dir)
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		temp, err := os.MkdirTemp(dir, ".resuming-")
		if err != nil {
			return State{}, err
		}
		defer os.RemoveAll(temp)
		copyPath := filepath.Join(temp, "working.pcraft")
		hash, err := duplicate(ctx, copyPath, func(ctx context.Context, w io.Writer) (string, error) { return projectHash(ctx, m.project(dir), w) })
		if err != nil {
			return State{}, err
		}
		if hash != m.Project {
			return State{}, errors.New("已收录工程在外部变动，请检查历史版本")
		}
		if st, e := os.Lstat(m.project(dir)); e == nil {
			_ = os.Chtimes(copyPath, st.ModTime(), st.ModTime())
		}
		if err = os.Link(copyPath, path); err != nil {
			// Removable storage may not support hard links. Keep the same exclusive
			// create semantics and only clean up the file this call created.
			if _, exists := os.Lstat(path); !errors.Is(exists, fs.ErrNotExist) {
				return State{}, err
			}
			f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if e != nil {
				return State{}, e
			}
			info, statErr := f.Stat()
			hash, err = projectHash(ctx, copyPath, f)
			err = errors.Join(err, statErr, f.Sync(), f.Close())
			if err != nil || hash != m.Project {
				if st, e := os.Lstat(path); e == nil && info != nil && os.SameFile(info, st) {
					_ = os.Remove(path)
				}
				return State{}, noProject
			}
			if st, e := os.Lstat(copyPath); e == nil {
				_ = os.Chtimes(path, st.ModTime(), st.ModTime())
			}
		}
	} else if err != nil {
		return State{}, err
	}
	if !regular(path) {
		return State{}, noProject
	}
	// Some editors can leave newer edits in a former draft. Never discard them.
	return s.open(item, m, dir)
}

func (s Store) atRevision(item, id string, n int) (record, string, error) {
	if n < 0 {
		return record{}, "", badVersion
	}
	if n == 0 {
		return s.lookup(item, id)
	}
	if !validID.MatchString(id) {
		return record{}, "", badVersion
	}
	dir, e := s.folder(item, id, false)
	if e != nil {
		return record{}, "", badVersion
	}
	m, e := readRevision(dir, item, id, n)
	return m, dir, e
}

var errUnsaved = errors.New("PhotoCraft 中仍有未保存的修改，请先保存当前工程")

func (s Store) checkSaved(path string) error {
	if engine, ok := s.Engine.(interface{ Unsaved(string) (bool, error) }); ok {
		dirty, e := engine.Unsaved(path)
		if e != nil {
			return e
		}
		if dirty {
			return errUnsaved
		}
	}
	return nil
}
