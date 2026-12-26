package editing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// BackupFile describes a validated project, result, or metadata file.
// Path is slash-separated and relative to Store.Dir. ModTime is UnixNano.
type BackupFile struct {
	Path    string
	Item    string
	Kind    string
	Size    int64
	ModTime int64
	SHA256  string
}

const (
	MaxBackupFiles    = 100_000
	MaxBackupFileSize = 16 << 30
	MaxBackupMetadata = 32 << 10
	MaxBackupBytes    = 128 << 30
)

type inventory struct {
	root  *os.Root
	files []BackupFile
	bytes int64
	buf   []byte
}

type checkedVersion struct {
	draft    record
	latest   record
	projects []string
}

// BackupFiles builds the allowlist used both before writing an archive and
// after extracting it. It never opens the original photo or calls Convert.
func (s Store) BackupFiles(ctx context.Context) ([]BackupFile, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := directory(s.Dir, false); errors.Is(err, fs.ErrNotExist) {
		return []BackupFile{}, nil
	} else if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	b := inventory{root: root}
	items, err := b.entries(".")
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if !validID.MatchString(item.Name()) {
			if item.IsDir() && len(item.Name()) == 32 {
				return nil, badVersion
			}
			continue
		}
		if err = b.item(ctx, s, item.Name()); err != nil {
			return nil, fmt.Errorf("照片 %s 的工程备份校验失败，%w", item.Name(), err)
		}
	}
	slices.SortFunc(b.files, func(a, c BackupFile) int { return strings.Compare(a.Path, c.Path) })
	return b.files, ctx.Err()
}

func (b *inventory) item(ctx context.Context, s Store, item string) error {
	entries, err := b.entries(item)
	if err != nil {
		return err
	}
	versions := make(map[string]checkedVersion)
	numbers := make(map[int]bool)
	for _, entry := range entries {
		id := entry.Name()
		if !validID.MatchString(id) {
			if entry.IsDir() && len(id) == 32 {
				return badVersion
			}
			continue // Scratch directories, e.g. .creating-*, are not versions.
		}
		v, err := b.history(ctx, item, id)
		if err != nil {
			return fmt.Errorf("版本 %s 校验失败，%w", id, err)
		}
		m := v.draft
		if numbers[m.Number] {
			return fmt.Errorf("版本号 %d 重复", m.Number)
		}
		numbers[m.Number] = true
		// Parent checks need only the stable identity and per-revision digests.
		// Do not retain potentially large warning text from untrusted archives.
		v.latest = record{}
		v.draft.Warning = ""
		versions[id] = v
		work := m.draft(filepath.Join(item, id))
		path := filepath.Join(s.Dir, work)
		if err = s.checkBackupSaved(path); err != nil {
			return err
		}
		// draft.json describes the initial import. The current working file
		// may have been saved any number of times after that import.
		if _, err = b.file(ctx, work, "project", nil); err != nil {
			return err
		}
		if err = s.checkBackupSaved(path); err != nil {
			return err
		}
		last := b.files[len(b.files)-1]
		info, err := b.root.Lstat(work)
		if err != nil || !info.Mode().IsRegular() || info.Size() != last.Size || info.ModTime().UnixNano() != last.ModTime {
			return errors.New("检查保存状态时工程发生变化，请等待保存完成后重试")
		}
	}
	for _, v := range versions {
		m := v.draft
		if m.Parent == "" {
			continue
		}
		parent, ok := versions[m.Parent]
		n := m.BaseRevision
		if n == 0 {
			n = 1 // v0.5.0 stored the parent ID and only had saved/.
		}
		if !ok || parent.draft.Number >= m.Number || n > len(parent.projects) {
			return fmt.Errorf("V%02d 的父版本或历史记录缺失", m.Number)
		}
		p := parent.draft
		if p.Original != m.Original || parent.projects[n-1] != m.Project || p.Ext != m.Ext || p.RawWidth != m.RawWidth || p.RawHeight != m.RawHeight {
			return fmt.Errorf("V%02d 与派生来源不一致", m.Number)
		}
	}
	return nil
}

// Only the confirmed absence of the recorded editor permits a disk-only
// backup. A disconnected or unrecognised live session is still an error.
// Collection cannot use this exception.
func (s Store) checkBackupSaved(path string) error {
	err := s.checkSaved(path)
	if errors.Is(err, ErrPhotoCraftNotRunning) {
		return nil
	}
	return err
}

type verifiedRevision struct {
	record
	history string
}

// A batch must check just the selected version. The caller checks its working
// file and source separately, after the immutable history has passed.
func (s Store) verifyHistory(ctx context.Context, item, id string) (verifiedRevision, error) {
	if !validID.MatchString(id) {
		return verifiedRevision{}, badVersion
	}
	if _, err := s.folder(item, id, false); err != nil {
		return verifiedRevision{}, err
	}
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return verifiedRevision{}, err
	}
	defer root.Close()
	b := inventory{root: root}
	v, err := b.history(ctx, item, id)
	if err != nil {
		return verifiedRevision{}, err
	}
	// b.history walks the draft record, then all frozen records and files
	// in revision order. Include legacy outputs without a resultSHA256.
	h := sha256.New()
	for _, f := range b.files {
		io.WriteString(h, f.SHA256)
	}
	return verifiedRevision{v.latest, hex.EncodeToString(h.Sum(nil))}, nil
}

func (b *inventory) entries(dir string) ([]fs.DirEntry, error) {
	info, err := b.root.Lstat(dir)
	if err != nil || !info.IsDir() {
		return nil, badPath
	}
	entries, err := fs.ReadDir(b.root.FS(), filepath.ToSlash(dir))
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() && !entry.Type().IsRegular() {
			return nil, badPath
		}
	}
	return entries, nil
}

func (b *inventory) history(ctx context.Context, item, id string) (checkedVersion, error) {
	var v checkedVersion
	dir := filepath.Join(item, id)
	entries, err := b.entries(dir)
	if err != nil {
		return v, err
	}
	m, err := b.manifest(ctx, filepath.Join(dir, "draft.json"), item, id, 0)
	if err != nil {
		return v, err
	}
	v.draft, v.latest = m, m
	// Count every candidate and require exactly the canonical directories
	// from saved/ through saved-N/. A gap cannot silently truncate history.
	count := 0
	for _, e := range entries {
		name := strings.ToLower(e.Name())
		if name == "saved" || strings.HasPrefix(name, "saved-") {
			if e.Name() != name || !e.IsDir() {
				return v, badVersion
			}
			count++
		}
	}
	for n := 1; n <= count; n++ {
		path := snapshotDir(dir, n)
		if _, err = b.entries(path); err != nil {
			return v, fmt.Errorf("第 %d 次收录目录缺失或无效，%w", n, err)
		}
		r, err := b.manifest(ctx, filepath.Join(path, "version.json"), item, id, n)
		if err != nil {
			return v, err
		}
		if r.Number != m.Number || r.Created != m.Created || r.Parent != m.Parent || r.BaseRevision != m.BaseRevision ||
			r.Label != m.Label || r.Ext != m.Ext || r.Original != m.Original || r.RawWidth != m.RawWidth || r.RawHeight != m.RawHeight {
			return v, fmt.Errorf("第 %d 次收录与工程来源不一致，%w", n, badVersion)
		}
		hash, err := b.file(ctx, r.project(dir), "project", nil)
		if err != nil {
			return v, err
		}
		if hash != r.Project {
			return v, fmt.Errorf("第 %d 次收录的工程摘要不符，%w", n, badVersion)
		}
		output, err := b.file(ctx, r.output(dir), "result", nil)
		if err != nil {
			return v, err
		}
		// Earlier archives only persisted the project digest.
		if r.Result != "" && output != r.Result {
			return v, fmt.Errorf("第 %d 次收录的成片摘要不符，%w", n, badVersion)
		}
		v.latest = r
		v.projects = append(v.projects, r.Project)
	}
	return v, nil
}

func (b *inventory) manifest(ctx context.Context, path, item, id string, n int) (record, error) {
	var m record
	if _, err := b.file(ctx, path, "metadata", &m); err != nil {
		return record{}, err
	}
	if _, err := time.Parse(time.RFC3339Nano, m.Created); err != nil {
		return record{}, badVersion
	}
	if n > 0 {
		if _, err := time.Parse(time.RFC3339Nano, m.Finished); err != nil {
			return record{}, badVersion
		}
	}
	if m.Parent != "" && !validID.MatchString(m.Parent) || m.BaseRevision < 0 || m.Parent == "" && m.BaseRevision != 0 ||
		m.RawWidth < 0 || m.RawHeight < 0 || (m.RawWidth == 0) != (m.RawHeight == 0) || m.RawWidth > 0 && m.Ext != ".png" {
		return record{}, badVersion
	}
	return m.validated(item, id, n)
}

// Hash bounded streams through the same handle used to inspect their format.
// The ZIP writer compares these hashes again while copying to the archive.
func (b *inventory) file(ctx context.Context, name, kind string, m *record) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	st, err := b.root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) && kind == "project" {
		return "", noProject
	}
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 {
		return "", fmt.Errorf("%s 缺失、为空或类型无效", filepath.Base(name))
	}
	if len(b.files) >= MaxBackupFiles || st.Size() > MaxBackupFileSize || b.bytes+st.Size() > MaxBackupBytes || m != nil && st.Size() > MaxBackupMetadata {
		return "", errors.New("编辑备份超出限制，最多 10 万个文件、合计 128 GiB、单文件 16 GiB、单份版本记录 32 KiB")
	}
	f, err := b.root.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err = CheckBackupFile(f); err != nil {
		return "", err
	}
	same := func(info os.FileInfo, err error) bool {
		return err == nil && info.Mode().IsRegular() && os.SameFile(st, info) && info.Size() == st.Size() && info.ModTime().Equal(st.ModTime())
	}
	if !same(f.Stat()) {
		return "", badPath
	}
	if kind == "result" && !resultFormat(f, st.Size(), filepath.Ext(name)) {
		return "", errors.New("工程的 JPEG 或 PNG 成片无效或不完整")
	}
	h := sha256.New()
	if b.buf == nil {
		b.buf = make([]byte, 256<<10)
	}
	remaining := st.Size()
	for remaining > 0 {
		if err = ctx.Err(); err != nil {
			return "", err
		}
		block := b.buf[:min(remaining, int64(len(b.buf)))]
		if _, err = io.ReadFull(f, block); err != nil {
			return "", err
		}
		h.Write(block)
		if m != nil {
			// A metadata file is limited to a single block.
			dec := json.NewDecoder(bytes.NewReader(block))
			dec.DisallowUnknownFields()
			if dec.Decode(m) != nil || dec.Decode(new(any)) != io.EOF {
				return "", badVersion
			}
		}
		remaining -= int64(len(block))
	}
	if !same(b.root.Lstat(name)) {
		return "", errors.New("备份期间工程文件发生变化，请先保存并重试")
	}
	sha := hex.EncodeToString(h.Sum(nil))
	path := filepath.ToSlash(name)
	item, _, _ := strings.Cut(path, "/")
	b.files = append(b.files, BackupFile{Path: path, Item: item, Kind: kind, Size: st.Size(), ModTime: st.ModTime().UnixNano(), SHA256: sha})
	b.bytes += st.Size()
	return sha, nil
}

// A bounded header probe and the format end marker catch wrong types and
// truncated outputs without allocating an untrusted full-resolution raster.
func resultFormat(f *os.File, size int64, ext string) bool {
	cfg, format, err := image.DecodeConfig(io.NewSectionReader(f, 0, 4<<20))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return false
	}
	var end string
	switch {
	case ext == ".jpg" && format == "jpeg":
		end = "\xff\xd9"
	case ext == ".png" && format == "png":
		end = "\x00\x00\x00\x00IEND\xae\x42\x60\x82"
	default:
		return false
	}
	buf := make([]byte, len(end))
	_, err = f.ReadAt(buf, size-int64(len(end)))
	return err == nil && string(buf) == end
}
