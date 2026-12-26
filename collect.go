package main

import (
	"context"
	"database/sql"
	"errors"
	"io"

	"photo.local/notes/internal/editing"
	"photo.local/notes/internal/photos"
)

type CollectItem = editing.CollectItem

type collectKey struct {
	item, version string
	revision      int
}

// Resolve only the requested gallery row. A stale selection or a RAW that
// cannot be developed should not abort the rest of a batch.
func (s *Studio) collectSource(id string) (editing.SourceCopy, CollectItem) {
	_, err := photos.ForEdit(s.db, id)
	if err == nil {
		// A scan or relocation can finish while the renderer is running.
		// Resolve the current row for each digest, including the final check.
		return func(ctx context.Context, dst io.Writer) (string, error) {
			src, err := photos.ForEdit(s.db, id)
			if err != nil {
				return "", err
			}
			return src.Copy(ctx, dst)
		}, CollectItem{}
	}
	row := CollectItem{ItemID: id, Status: "unsupported", Message: err.Error()}
	var found int
	if e := s.db.QueryRow("SELECT 1 FROM photo_items WHERE id=?", id).Scan(&found); errors.Is(e, sql.ErrNoRows) {
		row.Status = "missing"
	} else if e != nil {
		row.Status = "failed"
	}
	return nil, row
}

// PlanCollect never opens the editor, renders a project or modifies the
// gallery. Keep the caller's selection order, with each photo visited once.
func (s *Studio) PlanCollect(ids []string) ([]CollectItem, error) {
	editor, err := s.beginEditOperation()
	if err != nil {
		return nil, err
	}
	defer editor.active.Unlock()
	editor.planned = nil
	rows := make([]CollectItem, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if err := editor.ctx.Err(); err != nil {
			return nil, err
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		src, failure := s.collectSource(id)
		if src == nil {
			rows = append(rows, failure)
			continue
		}
		rows = append(rows, editor.store.PlanCollect(editor.ctx, id, src)...)
	}
	if err := editor.ctx.Err(); err != nil {
		return nil, err
	}
	// Keep the digest of each ready draft in this process only. A retry
	// must not silently publish another save made after the preview.
	editor.planned = make(map[collectKey]CollectItem)
	for _, row := range rows {
		if row.Status == "ready" {
			editor.planned[collectKey{row.ItemID, row.VersionID, row.Revision}] = row
		}
	}
	return rows, nil
}

// Only the latest in-process preview authorizes writes. A restart, a new
// selection or a completed item requires a fresh preview.
func (s *Studio) CollectOne(itemID, versionID string, revision int) (CollectItem, error) {
	editor, err := s.beginEditOperation()
	if err != nil {
		return CollectItem{}, err
	}
	defer editor.active.Unlock()
	key := collectKey{itemID, versionID, revision}
	job, ok := editor.planned[key]
	if !ok || job.Status != "ready" {
		return CollectItem{ItemID: itemID, VersionID: versionID, Revision: revision, Status: "conflict",
			Message: "该版本不在本次可收录清单中，请重新预检"}, nil
	}
	src, failure := s.collectSource(itemID)
	if src == nil {
		delete(editor.planned, key)
		failure.VersionID, failure.Revision = versionID, revision
		return failure, nil
	}
	result := editor.store.CollectOne(editor.ctx, job, src)
	if result.Status != "failed" {
		delete(editor.planned, key)
	}
	return result, nil
}
