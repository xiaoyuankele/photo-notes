package editing

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Only generated paths below the edit tree reach the external editor.
// The desktop program can keep writing its draft after an archive is made.
type Engine interface {
	Available() error
	Convert(context.Context, string, string) (string, error)
	Open(string) error
}
type Version struct {
	Revision       int        `json:"revision"`
	History        []Revision `json:"history"`
	Working        bool       `json:"working"`
	RawWidth       int        `json:"rawWidth,omitempty"`
	RawHeight      int        `json:"rawHeight,omitempty"`
	original       string
	SourceMismatch bool   `json:"sourceMismatch"`
	ID             string `json:"id"`
	Number         int    `json:"number"`
	Created        string `json:"created"`
	Finished       string `json:"finished"`
	Ready          bool   `json:"ready"`
	Archived       bool   `json:"archived"`
	Project        bool   `json:"project"`
	Warning        string `json:"warning"`
}
type State struct {
	OpenFailed bool      `json:"openFailed"`
	Available  bool      `json:"available"`
	Message    string    `json:"message"`
	Versions   []Version `json:"versions"`
	Active     string    `json:"active"`
	Warning    string    `json:"warning"`
}

// Moved shoots retain their item IDs. Compare with the actual source bytes
// before offering a side-by-side view, including after replacement in place.
func (s *State) CheckSource(ctx context.Context, copySource SourceCopy) {
	if len(s.Versions) == 0 {
		return
	}
	hash, err := copySource(ctx, io.Discard)
	for i := range s.Versions {
		s.Versions[i].SourceMismatch = err != nil || hash != s.Versions[i].original
	}
}

type Store struct {
	Dir    string
	Engine Engine
}

// A small, self-contained manifest travels with the project when edits are
// backed up separately. Never interpret manifest values as arbitrary paths.
type record struct {
	Revision     int    `json:"revision,omitempty"`
	BaseRevision int    `json:"baseRevision,omitempty"`
	Label        string `json:"label,omitempty"`
	RawWidth     int    `json:"rawWidth,omitempty"`
	RawHeight    int    `json:"rawHeight,omitempty"`
	Item         string `json:"item"`
	ID           string `json:"id"`
	Number       int    `json:"number"`
	Parent       string `json:"parent,omitempty"`
	Created      string `json:"created"`
	Finished     string `json:"finished,omitempty"`
	Ext          string `json:"extension"`
	Original     string `json:"originalSHA256"`
	Project      string `json:"projectSHA256"`
	Result       string `json:"resultSHA256,omitempty"`
	Warning      string `json:"warning,omitempty"`
}

var (
	validID    = regexp.MustCompile("^[a-f0-9]{32}$")
	digest     = regexp.MustCompile("^[a-f0-9]{64}$")
	badPath    = errors.New("编辑目录无效，请核对工作区，不能使用链接或联接")
	badVersion = errors.New("找不到此版本或版本记录已损坏，请检查编辑目录")
	noProject  = errors.New("找不到完整的编辑工程，请在 PhotoCraft 保存至原工程后重试")
)

func (m record) stem() string { return fmt.Sprintf("V%02d", m.Number) }
func (m record) project(dir string) string {
	if m.Finished != "" {
		return filepath.Join(snapshotDir(dir, m.Revision), m.stem()+".pcraft")
	}
	return m.draft(dir)
}
func (m record) output(dir string) string {
	return filepath.Join(snapshotDir(dir, m.Revision), m.stem()+m.Ext)
}

func directory(dir string, create bool) error {
	if create {
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return badPath
	}
	return nil
}
func (s Store) folder(item, id string, create bool) (string, error) {
	if !validID.MatchString(item) || (id != "" && !validID.MatchString(id)) {
		return "", badVersion
	}
	dir := s.Dir
	if err := directory(dir, create); err != nil {
		return "", err
	}
	for _, part := range []string{item, id} {
		if part == "" {
			break
		}
		dir = filepath.Join(dir, part)
		if err := directory(dir, create); err != nil {
			return "", err
		}
	}
	return dir, nil
}
func regular(path string) bool {
	info, e := os.Lstat(path)
	return e == nil && info.Mode().IsRegular() && info.Size() > 0
}
func readRevision(dir, item, id string, revision int) (record, error) {
	var r record
	file := filepath.Join(dir, "draft.json")
	archived := revision > 0
	if archived {
		saved := snapshotDir(dir, revision)
		if err := directory(saved, false); err != nil {
			return r, badVersion
		}
		file = filepath.Join(saved, "version.json")
	}
	if !regular(file) {
		return r, badVersion
	}
	f, err := os.Open(file)
	if err != nil {
		return r, err
	}
	defer f.Close()
	if json.NewDecoder(io.LimitReader(f, 32<<10)).Decode(&r) != nil {
		return record{}, badVersion
	}
	return r.validated(item, id, revision)
}

func (r record) validated(item, id string, revision int) (record, error) {
	archived := revision > 0
	if r.Item != item || r.ID != id || r.Number < 1 || r.Number > 1000000 ||
		(r.Ext != ".jpg" && r.Ext != ".png") || !digest.MatchString(r.Original) ||
		!digest.MatchString(r.Project) || archived != (r.Finished != "") ||
		r.Result != "" && (!archived || !digest.MatchString(r.Result)) {
		return record{}, badVersion
	}
	if archived && r.Revision == 0 && revision == 1 {
		r.Revision = 1
	}
	if r.Revision != revision || r.Label != "" && safeBase(r.Label) != r.Label {
		return record{}, badVersion
	}
	return r, nil
}
func writeRecord(path string, r record) error {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	return errors.Join(json.NewEncoder(f).Encode(r), f.Sync(), f.Close())
}
func (s Store) State(item string) (State, error) {
	state := State{Versions: []Version{}}
	if e := s.Engine.Available(); e != nil {
		state.Message = e.Error()
	} else {
		state.Available = true
	}
	return s.list(item, state)
}

type Summary struct {
	Drafts  int `json:"drafts"`
	Results int `json:"results"`
	Pending int `json:"pending"`
}

// Read only edit metadata for gallery badges, never photo contents. Cost is
// proportional to the number of edited items, not the size of the shoot.
func (s Store) Index() (map[string]Summary, error) {
	out := make(map[string]Summary)
	err := directory(s.Dir, false)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	items, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if !item.IsDir() || !validID.MatchString(item.Name()) {
			continue
		}
		state, err := s.list(item.Name(), State{})
		if err != nil {
			return nil, err
		}
		var counts Summary
		for _, v := range state.Versions {
			if v.Working {
				counts.Pending++
			}
			if v.Ready {
				counts.Results++
			} else if !v.Archived && v.Project {
				counts.Drafts++
			}
		}
		if counts.Results > 0 || counts.Drafts > 0 || counts.Pending > 0 {
			out[item.Name()] = counts
		}
	}
	return out, nil
}

func (s Store) list(item string, state State) (State, error) {
	base, e := s.folder(item, "", false)
	if errors.Is(e, fs.ErrNotExist) {
		return state, nil
	}
	if e != nil {
		return state, e
	}
	entries, e := os.ReadDir(base)
	if e != nil {
		return state, e
	}
	for _, entry := range entries {
		if !validID.MatchString(entry.Name()) {
			continue
		}
		dir := filepath.Join(base, entry.Name())
		if !entry.IsDir() {
			state.Warning = "有版本目录不可用，请检查独立备份"
			continue
		}
		m, history, err := latest(dir, item, entry.Name())
		if err != nil {
			state.Warning = "有版本记录不完整，请检查独立备份"
			continue
		}
		archived := m.Finished != ""
		state.Versions = append(state.Versions, Version{
			ID: m.ID, Number: m.Number, Created: m.Created, Finished: m.Finished,
			Warning: m.Warning, Archived: archived, Project: regular(m.project(dir)) || regular(m.draft(dir)),
			Revision: m.Revision, History: history, RawWidth: m.RawWidth, RawHeight: m.RawHeight,
			Working: archived && modifiedSinceSnapshot(m, dir),
			Ready:   archived && regular(m.output(dir)), original: m.Original,
		})
	}
	sort.Slice(state.Versions, func(i, j int) bool { return state.Versions[i].Number > state.Versions[j].Number })
	for _, v := range state.Versions {
		if state.Active == "" || (!v.Archived || v.Working) && v.Project {
			state.Active = v.ID
		}
		if (!v.Archived || v.Working) && v.Project {
			break
		}
	}
	return state, nil
}

func projectHash(ctx context.Context, path string, dst io.Writer) (string, error) {
	if !regular(path) {
		return "", noProject
	}
	f, e := os.Open(path)
	if e != nil {
		return "", noProject
	}
	defer f.Close()
	if e = CheckBackupFile(f); e != nil {
		return "", e
	}
	before, e := f.Stat()
	if e != nil {
		return "", e
	}
	hash := sha256.New()
	out := io.Writer(hash)
	if dst != nil {
		out = io.MultiWriter(hash, dst)
	}
	buf := make([]byte, 256<<10)
	for {
		if e := ctx.Err(); e != nil {
			return "", e
		}
		n, err := f.Read(buf)
		if n > 0 {
			if _, e = out.Write(buf[:n]); e != nil {
				return "", e
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	after, e := os.Lstat(path)
	if e != nil || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return "", errors.New("工程仍在保存，请等待 PhotoCraft 保存完成再试")
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

type SourceCopy func(context.Context, io.Writer) (string, error)

func duplicate(ctx context.Context, target string, copyFrom SourceCopy) (string, error) {
	f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	hash, err := copyFrom(ctx, f)
	return hash, errors.Join(err, f.Sync(), f.Close())
}

func (s Store) lookup(item, id string) (record, string, error) {
	if !validID.MatchString(id) {
		return record{}, "", badVersion
	}
	dir, e := s.folder(item, id, false)
	if e != nil {
		return record{}, "", badVersion
	}
	m, _, e := latest(dir, item, id)
	return m, dir, e
}

func (s Store) open(item string, m record, dir string) (State, error) {
	if !regular(m.draft(dir)) {
		return State{}, noProject
	}
	err := s.Engine.Open(m.draft(dir))
	state, e := s.State(item)
	state.Active = m.ID
	state.Warning = m.Warning
	if err != nil {
		state.OpenFailed = true
		state.Warning = "已保留草稿。" + err.Error()
	}
	return state, e
}

// Callers serialize edits. Create and publish a complete draft before invoking
// the GUI, so a failed launch or app restart leaves a resumable project.
func (s Store) Start(ctx context.Context, item, base, ext, name string, src SourceCopy, revision int) (State, error) {
	if err := s.Engine.Available(); err != nil {
		return State{}, err
	}
	if ext != ".jpg" && ext != ".png" && ext != ".rw2" {
		return State{}, errors.New("请选择 JPEG、PNG 或松下 RW2 原片")
	}
	if revision < 0 || revision > 0 && base == "" {
		return State{}, badVersion
	}
	var parent record
	var parentDir string
	if base != "" {
		var e error
		parent, parentDir, e = s.lookup(item, base)
		if e != nil {
			return State{}, e
		}
		if revision > 0 {
			parent, e = readRevision(parentDir, item, base, revision)
			if e != nil {
				return State{}, e
			}
		}
		if parent.Finished == "" {
			return s.open(item, parent, parentDir)
		}
	}
	state, e := s.State(item)
	if e != nil {
		return State{}, e
	}
	no := 1
	if len(state.Versions) > 0 {
		no = state.Versions[0].Number + 1
	}
	root, e := s.folder(item, "", true)
	if e != nil {
		return State{}, e
	}
	var key [16]byte
	rand.Read(key[:])
	m := record{ID: hex.EncodeToString(key[:]), Item: item, Parent: base, Number: no, Ext: ext, Created: time.Now().UTC().Format(time.RFC3339)}
	m.Label = safeBase(strings.TrimSuffix(name, filepath.Ext(name)))
	if ext == ".rw2" {
		m.Ext = ".png"
	}
	tmp, e := os.MkdirTemp(root, ".creating-")
	if e != nil {
		return State{}, e
	}
	defer os.RemoveAll(tmp)
	work := m.project(tmp)
	if base == "" {
		input := filepath.Join(tmp, "input"+ext)
		m.Original, e = duplicate(ctx, input, src)
		if e != nil {
			return State{}, e
		}
		m.Warning, e = s.Engine.Convert(ctx, input, work)
		if e != nil {
			return State{}, e
		}
		if ext == ".rw2" {
			m.RawWidth, m.RawHeight, e = VerifyRW2Project(ctx, work)
			if e != nil {
				return State{}, e
			}
		}
		if e = os.Remove(input); e != nil {
			return State{}, e
		}
		m.Project, e = projectHash(ctx, work, nil)
	} else {
		m.Original = parent.Original
		m.Ext = parent.Ext
		m.BaseRevision = parent.Revision
		m.RawWidth, m.RawHeight, m.Warning = parent.RawWidth, parent.RawHeight, parent.Warning
		m.Project, e = duplicate(ctx, work, func(ctx context.Context, w io.Writer) (string, error) {
			return projectHash(ctx, parent.project(parentDir), w)
		})
		if e == nil && m.Project != parent.Project {
			return State{}, errors.New("归档工程已在外部变更，请检查备份后再派生版本")
		}
	}
	if e != nil {
		return State{}, e
	}
	if e = writeRecord(filepath.Join(tmp, "draft.json"), m); e != nil {
		return State{}, e
	}
	final := filepath.Join(root, m.ID)
	if e = os.Rename(tmp, final); e != nil {
		return State{}, e
	}
	return s.open(item, m, final)
}
