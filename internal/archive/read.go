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

type ReplyRef struct {
	ID          int64
	Username    string
	Floor, Page int
}

type Page struct {
	v2ex.Thread
	Expires    int64
	Earlier    []ReplyRef
	Incomplete bool
	floors     []int
}

// Fresh reports whether the page can be served without revalidation.
func (p Page) Fresh() bool { return p.Page != 0 && p.Expires > time.Now().Unix() }

func (p Page) Floor(i int) int { return p.floors[i] }

// Recover the page size from floor offsets, including when page one used
// to be the last page. No other page needs to be fetched to check coverage.
func expectedLastFloor(ctx context.Context, tx *sql.Tx, t v2ex.Thread) (int, error) {
	if t.Page == t.Pages {
		return t.Topic.Count, nil
	}
	if t.Page > 1 {
		return t.Page * ((t.First - 1) / (t.Page - 1)), nil
	}
	// Without a later page, the highest cached first-page floor is a
	// lower bound, even if the first page used to be the last one.
	var size int
	err := tx.QueryRowContext(ctx, `SELECT coalesce(
		(SELECT (first_floor-1)/(page-1) FROM cached_pages WHERE topic_id=?1 AND page>1 LIMIT 1),
		(SELECT max(floor) FROM cached_replies WHERE topic_id=?1 AND page=1),
		0)`, t.Topic.ID).Scan(&size)
	return size, err
}

// Read keeps expired data available as a fallback. Only cached earlier
// references are needed to connect replies across page boundaries.
func (s *Store) Read(ctx context.Context, id int64, number int) (Page, error) {
	var p Page
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return p, err
	}
	defer func() { _ = tx.Rollback() }()
	var raw []byte
	err = tx.QueryRowContext(ctx, `SELECT t.topic,t.pages,p.page,p.first_floor,p.expires
	FROM cached_topics t JOIN cached_pages p ON p.topic_id=t.id WHERE t.id=? AND p.page=?`, id, number).Scan(&raw, &p.Pages, &p.Page, &p.First, &p.Expires)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(raw, &p.Topic); err != nil {
		return p, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT page,floor,reply_id,username,CASE WHEN page=?2 THEN reply ELSE '' END
	FROM cached_replies WHERE topic_id=?1 AND page<=?2 ORDER BY page,floor`, id, number)
	if err != nil {
		return p, err
	}
	defer func() { _ = rows.Close() }()
	seen := make(map[int64]bool)
	for rows.Next() {
		var ref ReplyRef
		if err := rows.Scan(&ref.Page, &ref.Floor, &ref.ID, &ref.Username, &raw); err != nil {
			return p, err
		}
		// A stale page may overlap a refreshed earlier page after deletions.
		// Preserve real floor numbers even when a duplicate must be skipped.
		if seen[ref.ID] {
			continue
		}
		seen[ref.ID] = true
		if ref.Page < number {
			p.Earlier = append(p.Earlier, ref)
			continue
		}
		var r v2ex.Reply
		if err := json.Unmarshal(raw, &r); err != nil {
			return p, err
		}
		p.floors = append(p.floors, ref.Floor)
		p.Replies = append(p.Replies, r)
	}
	if err := rows.Err(); err != nil {
		return p, err
	}
	last, err := expectedLastFloor(ctx, tx, p.Thread)
	p.Incomplete = p.First+len(p.Replies)-1 < last
	return p, err
}

func (s *Store) FirstCachedPage(ctx context.Context, id int64) (int, error) {
	var n int
	err := s.reader.QueryRowContext(ctx, "SELECT coalesce(min(page),0) FROM cached_pages WHERE topic_id=?", id).Scan(&n)
	return n, err
}
