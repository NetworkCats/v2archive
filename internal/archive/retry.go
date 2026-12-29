// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package archive

import (
	"context"
	"time"

	"v2archive/internal/v2ex"
)

// Superseded reports whether a later successful request contradicts a miss.
// A list does not specify the page size, so increased activity permits a retry.
func (s *Store) Superseded(ctx context.Context, id int64, page int, missID int64) (bool, error) {
	var changed bool
	err := s.reader.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM cached_topics WHERE id=?1 AND observed_id>?3 AND pages>=?2
		UNION ALL
		SELECT 1 FROM topic_hints h LEFT JOIN cached_topics t ON t.id=h.id
		WHERE h.id=?1 AND h.observed_id>?3 AND (?2=1 OR t.id IS NULL OR h.replies>json_extract(t.topic,'$.Count'))
	)`, id, page, missID).Scan(&changed)
	return changed, err
}

const MissingRetry = 24 * time.Hour

// DeferRetry delays the next refresh of an expired page. A successful
// read of another page only contradicts a transient failure
// if pagination changed. Any new confirmation can contradict a 404.
func (s *Store) DeferRetry(ctx context.Context, id int64, page int, delay time.Duration, requestID int64, knownCount int) error {
	_, err := s.writer.ExecContext(ctx, `UPDATE cached_pages SET expires=? WHERE topic_id=? AND page=? AND expires<=?
		AND NOT EXISTS(SELECT 1 FROM topic_hints h JOIN cached_topics t ON t.id=h.id
			WHERE h.id=cached_pages.topic_id AND h.observed_id>? AND h.replies>json_extract(t.topic,'$.Count'))
		AND NOT EXISTS(SELECT 1 FROM cached_topics WHERE id=cached_pages.topic_id AND observed_id>?
			AND (? OR json_extract(topic,'$.Count')<>?))`,
		time.Now().Add(delay).Unix(), id, page, time.Now().Unix(), requestID, requestID, delay == MissingRetry, knownCount)
	return err
}

// KeepFallback can extend an expired partial copy after a failed gap
// retry. Never shorten a page, change the header or restore a removed page.
func (s *Store) KeepFallback(ctx context.Context, t v2ex.Thread, delay time.Duration) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `INSERT INTO cached_pages(topic_id,page,first_floor,expires)
		SELECT id, ?, ?, ? FROM cached_topics
		WHERE id=? AND pages>=? AND json_extract(topic,'$.Count')>=?
		ON CONFLICT(topic_id,page) DO UPDATE SET expires=excluded.expires
		WHERE cached_pages.expires<=? AND cached_pages.first_floor=excluded.first_floor
		AND (SELECT count(*) FROM cached_replies WHERE topic_id=? AND page=?)<?`,
		t.Page, t.First, time.Now().Add(delay).Unix(), t.Topic.ID, t.Page, t.First+len(t.Replies)-1,
		time.Now().Unix(), t.Topic.ID, t.Page, len(t.Replies))
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if err := writeReplies(ctx, tx, t); err != nil {
		return err
	}
	return tx.Commit()
}
