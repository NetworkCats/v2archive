// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package archive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"v2archive/internal/v2ex"
)

// TopicList returns a zero page on a cache miss.
func (s *Store) TopicList(ctx context.Context, page int) (v2ex.TopicList, error) {
	var list v2ex.TopicList
	var data []byte
	err := s.reader.QueryRowContext(ctx, "SELECT data FROM topic_lists WHERE page=? AND expires>?", page, time.Now().Unix()).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return list, nil
	}
	if err != nil {
		return list, err
	}
	err = json.Unmarshal(data, &list)
	return list, err
}

func (s *Store) CacheTopicList(ctx context.Context, list v2ex.TopicList, requestID int64) error {
	data, err := json.Marshal(list)
	if err != nil {
		return err
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now()
	expires := now.Add(10 * time.Minute).Unix()
	var conflict bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM topic_lists
		WHERE request_id>? AND (total<>? OR page=?))`, requestID, list.Total, list.Page).Scan(&conflict)
	if err != nil {
		return err
	}
	if conflict {
		// This response belongs only to its current readers. Do not evict
		// newer pages, publish stale hints, or force another upstream request.
		return nil
	}
	// Insertions and deletions shift offsets even on very old pages.
	_, err = tx.ExecContext(ctx, "DELETE FROM topic_lists WHERE total<>? OR expires<=?", list.Total, now.Unix())
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM topic_hints WHERE expires<=?", now.Unix()); err != nil {
		return err
	}
	// List requests are ordered by start. A topic request already in flight
	// when the list arrives can still be stale even if it started later.
	observed := s.Observe()
	_, err = tx.ExecContext(ctx, `INSERT INTO topic_hints(id,replies,request_id,observed_id,expires)
		SELECT json_extract(value,'$.ID'),json_extract(value,'$.Replies'),?,?,?
		FROM json_each(?, '$.Topics') WHERE type='object'
		ON CONFLICT(id) DO UPDATE SET replies=excluded.replies,request_id=excluded.request_id,
			observed_id=excluded.observed_id,expires=excluded.expires
		WHERE excluded.request_id>topic_hints.request_id`, requestID, observed, expires, string(data))
	if err != nil {
		return err
	}
	// A new reply can revive a years-old topic. Recheck the header and
	// previous last page on demand, leaving intervening pages untouched.
	_, err = tx.ExecContext(ctx, `UPDATE cached_pages AS p SET expires=0
		FROM topic_hints AS h JOIN cached_topics AS t ON t.id=h.id
		WHERE h.observed_id=? AND p.topic_id=t.id AND p.page IN (1,t.pages)
		AND h.replies>json_extract(t.topic,'$.Count')`, observed)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO topic_lists(page,total,request_id,expires,data) VALUES(?,?,?,?,?)",
		list.Page, list.Total, requestID, expires, data)
	if err != nil {
		return err
	}
	return tx.Commit()
}
