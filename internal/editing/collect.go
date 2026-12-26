package editing

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"sync"
)

type CollectItem struct {
	plannedHash string
	ItemID      string `json:"itemId"`
	VersionID   string `json:"versionId"`
	Number      int    `json:"number"`
	Revision    int    `json:"revision"`
	Status      string `json:"status"`
	Message     string `json:"message"`
}

func (row CollectItem) result(status, message string) CollectItem {
	row.Status, row.Message = status, message
	return row
}

func (row CollectItem) failure(err error) CollectItem {
	switch {
	case errors.Is(err, errUnsaved):
		return row.result("unsaved", err.Error())
	case errors.Is(err, errUnchanged):
		if row.Revision == 0 {
			return row.result("unchanged", "与初始工程一致，本次跳过")
		}
		return row.result("unchanged", "已与上次收录一致，本次跳过")
	case errors.Is(err, errStaleRevision), errors.Is(err, errSourceChanged), errors.Is(err, errDraftChanged):
		return row.result("conflict", err.Error())
	case errors.Is(err, noProject):
		return row.result("missing", err.Error())
	default:
		return row.result("failed", err.Error())
	}
}

var errSourceChanged = errors.New("无法核对工程对应的原片")

func checkCollectSource(m record, hash string, err error) error {
	if err != nil {
		return fmt.Errorf("%w，%v", errSourceChanged, err)
	}
	if hash != m.Original {
		return fmt.Errorf("%w，原片内容与创建工程时不符", errSourceChanged)
	}
	return nil
}

// Only inspect the requested item's version directories. Unlike the gallery
// index, a batch must also report broken versions rather than hiding them.
func (s Store) PlanCollect(ctx context.Context, item string, src SourceCopy) []CollectItem {
	row := CollectItem{ItemID: item}
	dir, err := s.folder(item, "", false)
	var entries []os.DirEntry
	if err == nil {
		entries, err = os.ReadDir(dir)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return []CollectItem{row.failure(err)}
	}
	source := sync.OnceValues(func() (string, error) { return src(ctx, io.Discard) })
	var rows []CollectItem
	for _, entry := range entries {
		if !validID.MatchString(entry.Name()) {
			continue
		}
		if ctx.Err() != nil {
			return []CollectItem{row.failure(ctx.Err())}
		}
		rows = append(rows, s.collect(ctx, CollectItem{ItemID: item, VersionID: entry.Name()}, false, source))
	}
	if len(rows) == 0 {
		return []CollectItem{row.result("missing", "这张照片还没有编辑工程")}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Number > rows[j].Number })
	return rows
}

func (s Store) CollectOne(ctx context.Context, job CollectItem, src SourceCopy) CollectItem {
	if job.Status != "ready" || job.plannedHash == "" {
		return job.result("conflict", "请先重新预检该版本")
	}
	return s.collect(ctx, job, true, func() (string, error) { return src(ctx, io.Discard) })
}

// Commit inspects the same version again, then verifies the source after rendering.
func (s Store) collect(ctx context.Context, row CollectItem, commit bool, source func() (string, error)) CollectItem {
	item, id, expected := row.ItemID, row.VersionID, row.Revision
	if !validID.MatchString(id) {
		return row.result("missing", badVersion.Error())
	}
	dir, err := s.folder(item, id, false)
	if errors.Is(err, fs.ErrNotExist) {
		return row.result("missing", badVersion.Error())
	}
	if err != nil {
		return row.failure(err)
	}
	verified, err := s.verifyHistory(ctx, item, id)
	if err != nil {
		if current, _, e := s.lookup(item, id); e == nil {
			row.Number, row.Revision = current.Number, current.Revision
		}
		if errors.Is(err, noProject) {
			return row.failure(err)
		}
		return row.result("conflict", err.Error())
	}
	m := verified.record
	number := row.Number
	row.Number, row.Revision = m.Number, m.Revision
	if commit && (expected != m.Revision || number != m.Number) {
		return row.failure(errStaleRevision)
	}
	work := m.draft(dir)
	if !regular(work) {
		return row.failure(noProject)
	}
	verify := func() error {
		hash, err := source()
		return checkCollectSource(m, hash, err)
	}
	if err = verify(); err != nil {
		return row.failure(err)
	}
	if err = s.Engine.Available(); err != nil {
		return row.failure(err)
	}
	if err = s.checkCollectSaved(work); err != nil {
		return row.failure(err)
	}
	hash, err := projectHash(ctx, work, nil)
	if err != nil {
		return row.failure(err)
	}
	if commit && row.plannedHash != hash+verified.history {
		return row.result("conflict", "预检后工程或收录历史已改变，请核对并重新预检")
	}
	if m.unchanged(hash) {
		return row.failure(errUnchanged)
	}
	if !commit {
		row.plannedHash = hash + verified.history
		return row.result("ready", "工程已保存，可以收录")
	}
	saved, err := s.publish(ctx, m, dir, hash, func() error {
		current, err := s.verifyHistory(ctx, item, id)
		if err != nil || current != verified {
			return errStaleRevision
		}
		return verify()
	})
	if err != nil {
		return row.failure(err)
	}
	row.Revision = saved.Revision
	return row.result("saved", "已收录成片")
}
