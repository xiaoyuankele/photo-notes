package main

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"photo.local/notes/internal/editing"
)

type restoreBundle struct {
	full   bool
	covers map[string]bool
	files  map[string]backupEntry
}

var (
	errBadManifest    = errors.New("备份清单缺失、格式无效或与文件不符")
	errPreviewChanged = errors.New("预览中的工作区已变动，请重新选择备份")
)

// Match a bounded manifest to the ZIP directory before extracting any data.
// Paths are always taken from the checked directory, never from arbitrary JSON.
func readManifest(ctx context.Context, file *zip.File, files map[string]backupEntry) error {
	in, err := file.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	dec := json.NewDecoder(io.LimitReader(backupReader{ctx, in}, int64(file.UncompressedSize64)+1))
	dec.DisallowUnknownFields()
	// Stream the array so the number of records is bounded by the ZIP,
	// even when the supplied JSON claims millions of empty entries.
	token := func(want any) bool { got, e := dec.Token(); return e == nil && got == want }
	if !token(json.Delim('{')) || !token("format") || !token(backupFormat) || !token("files") || !token(json.Delim('[')) {
		return errBadManifest
	}
	for range len(files) {
		var entry backupEntry
		if err := dec.Decode(&entry); err != nil {
			return errBadManifest
		}
		original, ok := files[entry.Name]
		if !ok || original.Hash != "" || original.Size != entry.Size || len(entry.Hash) != 64 {
			return errBadManifest
		}
		files[entry.Name] = entry
	}
	if !token(json.Delim(']')) || !token(json.Delim('}')) || dec.Decode(new(any)) != io.EOF {
		return errBadManifest
	}
	return nil
}

func unpackBackup(ctx context.Context, path, dir string) (*restoreBundle, error) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return nil, errors.New("请选择本地的 ZIP 备份文件，不能使用链接")
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	if len(z.File) > maxEntryCount {
		return nil, errors.New("文件数量超出备份上限")
	}
	b := &restoreBundle{covers: map[string]bool{}, files: map[string]backupEntry{}}
	var limits backupLimits
	var manifest *zip.File
	for _, f := range z.File {
		if err := limits.accept(f.Name, int64(f.UncompressedSize64)); err != nil {
			return nil, err
		}
		if !f.Mode().IsRegular() || f.Flags&1 != 0 || b.files[f.Name].Size != 0 || f.Name == manifestName && manifest != nil {
			return nil, errors.New("备份条目重复、类型异常或已加密")
		}
		if f.Name == manifestName {
			manifest = f
			continue
		}
		b.files[f.Name] = backupEntry{Name: f.Name, Size: int64(f.UncompressedSize64)}
		if strings.HasPrefix(f.Name, "covers/") {
			b.covers[f.Name] = true
		}
	}
	if _, ok := b.files["studio.sqlite"]; !ok {
		return nil, errors.New("备份中没有 studio.sqlite")
	}
	if manifest != nil {
		b.full = true
		if err := readManifest(ctx, manifest, b.files); err != nil {
			return nil, err
		}
	} else if limits.edits != 0 || z.Comment == backupFormat {
		return nil, errBadManifest
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := root.Mkdir("covers", 0700); err != nil {
		return nil, err
	}
	for _, f := range z.File {
		if f == manifest {
			continue
		}
		entry := b.files[f.Name]
		if err := extractEntry(ctx, root, f, &entry); err != nil {
			return nil, err
		}
		b.files[f.Name] = entry
		if b.covers[f.Name] {
			if err := checkRestoredPreview(filepath.Join(dir, f.Name)); err != nil {
				return nil, err
			}
		}
	}
	return b, nil
}

func extractEntry(ctx context.Context, root *os.Root, f *zip.File, entry *backupEntry) error {
	path, err := filepath.Localize(f.Name)
	if err != nil {
		return err
	}
	if path == "studio.sqlite" {
		path = "input.sqlite"
	} else if err := root.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	hash, err := copyDigest(ctx, out, in, entry.Size)
	if err = errors.Join(err, out.Sync(), out.Close()); err != nil {
		return err
	}
	if entry.Hash != "" && hash != entry.Hash {
		return errBadManifest
	}
	entry.Hash = hash
	if strings.HasPrefix(f.Name, "edits/") {
		// Working vs. collected in the gallery also depends on mtime. ZIP
		// timestamps alone have insufficient precision for successive saves.
		stamp := time.Unix(0, entry.Modified)
		if err := root.Chtimes(path, stamp, stamp); err != nil {
			return err
		}
	}
	return nil
}

func (b *restoreBundle) validateEdits(ctx context.Context, db *sql.DB, dir string, stats *RestorePreview) error {
	if !b.full {
		return nil
	}
	store := editing.Store{Dir: filepath.Join(dir, "edits")}
	files, err := store.BackupFiles(ctx)
	if err != nil {
		return err
	}
	if len(files)+len(b.covers)+1 != len(b.files) {
		return errBadManifest
	}
	for _, file := range files {
		entry, ok := b.files["edits/"+file.Path]
		if !ok || entry.Hash != file.SHA256 || entry.Size != file.Size {
			return errBadManifest
		}
	}
	info, err := checkEditItems(db, files)
	if err != nil {
		return err
	}
	stats.HasEdits, stats.Projects, stats.Results, stats.Bytes = true, info.Projects, info.Results, info.Bytes
	return nil
}

// Confirm the exact preview, even if the original ZIP has since been moved.
// Include the newly built database (not the untrusted SQLite input), and
// reject injected WAL files, links, editor settings or extra documents.
func previewFile(ctx context.Context, root *os.Root, path string, size int64) (backupEntry, error) {
	st, err := root.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() != size {
		return backupEntry{}, errPreviewChanged
	}
	f, err := root.Open(path)
	if err != nil {
		return backupEntry{}, err
	}
	defer f.Close()
	if err := editing.CheckBackupFile(f); err != nil {
		return backupEntry{}, err
	}
	hash, err := copyDigest(ctx, nil, f, size)
	return backupEntry{Name: filepath.ToSlash(path), Size: size, Hash: hash, Modified: st.ModTime().UnixNano()}, err
}

func (b *restoreBundle) verify(ctx context.Context, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	seen := 0
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		entry, ok := b.files[name]
		if !ok {
			return errPreviewChanged
		}
		file, err := previewFile(ctx, root, filepath.FromSlash(name), entry.Size)
		if err != nil {
			return err
		}
		if file.Hash != entry.Hash {
			return errPreviewChanged
		}
		seen++
		return nil
	})
	if err == nil && seen != len(b.files) {
		return errPreviewChanged
	}
	return err
}
