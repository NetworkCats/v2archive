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

// Save replaces one page and reconciles its bounds with the other cached
// pages in the same transaction.
func (s *Store) Save(ctx context.Context, t v2ex.Thread, requestID int64) error {
	if t.Page < 1 || t.Pages < t.Page || t.First < 1 || t.Topic.ID <= 0 || t.Topic.Created <= 0 {
		return v2ex.ErrIncomplete
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	id := t.Topic.ID
	confirmedPages := t.Pages
	old, err := loadTopic(ctx, tx, id)
	if err != nil {
		return err
	}
	action, err := old.reconcile(ctx, tx, &t, requestID)
	if err != nil || action == skipPage {
		return err
	}
	var expires int64
	if action == saveFresh {
		expires, err = pageExpiry(ctx, tx, t, requestID)
		if err != nil {
			return err
		}
	}
	data, err := json.Marshal(t.Topic)
	if err != nil {
		return err
	}
	// A response that did not see the current last page cannot confirm it.
	observed := old.observedID
	if confirmedPages >= t.Pages {
		observed = s.Observe()
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO cached_topics(id,pages,request_id,observed_id,topic) VALUES(?,?,?,?,?)
	ON CONFLICT(id) DO UPDATE SET pages=excluded.pages,request_id=excluded.request_id,
	observed_id=excluded.observed_id,topic=excluded.topic`, id, t.Pages, max(old.requestID, requestID), observed, string(data)); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO cached_pages(topic_id,page,first_floor,expires)
	VALUES(?,?,?,?) ON CONFLICT(topic_id,page)
	DO UPDATE SET first_floor=excluded.first_floor,expires=excluded.expires`, id, t.Page, t.First, expires); err != nil {
		return err
	}
	if err := writeReplies(ctx, tx, t); err != nil {
		return err
	}
	return tx.Commit()
}

type cachedTopic struct {
	topic                 v2ex.Topic
	pages                 int
	requestID, observedID int64
}

func loadTopic(ctx context.Context, tx *sql.Tx, id int64) (cachedTopic, error) {
	var old cachedTopic
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT topic,pages,request_id,observed_id
		FROM cached_topics WHERE id=?`, id).Scan(&raw, &old.pages, &old.requestID, &old.observedID)
	if errors.Is(err, sql.ErrNoRows) {
		return cachedTopic{}, nil
	}
	if err != nil {
		return cachedTopic{}, err
	}
	if err := json.Unmarshal(raw, &old.topic); err != nil {
		return cachedTopic{}, err
	}
	return old, nil
}

func pageExpiry(ctx context.Context, tx *sql.Tx, t v2ex.Thread, requestID int64) (int64, error) {
	// A list can notice a reply while even the first read is in flight.
	if t.Page == 1 || t.Page == t.Pages {
		var stale bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM topic_hints
			WHERE id=? AND observed_id>? AND replies>?)`, t.Topic.ID, requestID, t.Topic.Count).Scan(&stale)
		if err != nil || stale {
			return 0, err
		}
	}
	now := time.Now()
	return now.Add(topicTTL(now.Sub(time.Unix(t.Topic.Created, 0)))).Unix(), nil
}

// topicTTL uses the original publication date for all reply pages.
func topicTTL(age time.Duration) time.Duration {
	const day = 24 * time.Hour
	switch {
	case age < day:
		return 2 * time.Minute
	case age < 7*day:
		return 10 * time.Minute
	case age < 30*day:
		return time.Hour
	case age < 365*day:
		return 6 * time.Hour
	case age < 5*365*day:
		return 7 * day
	case age < 10*365*day:
		return 30 * day
	default:
		return 365 * day
	}
}

func writeReplies(ctx context.Context, tx *sql.Tx, t v2ex.Thread) error {
	id := t.Topic.ID
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO cached_replies(topic_id,page,floor,reply_id,username,reply)
	VALUES(?,?,?,?,?,?) ON CONFLICT(topic_id,page,floor)
	DO UPDATE SET reply_id=excluded.reply_id, username=excluded.username, reply=excluded.reply`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for i, r := range t.Replies {
		if r.TopicID != id || r.ID <= 0 {
			return v2ex.ErrIncomplete
		}
		floor := t.First + i
		if r.ThanksMissing {
			if err := tx.QueryRowContext(ctx, `SELECT json_extract(reply,'$.Thanks') FROM cached_replies WHERE topic_id=? AND page=? AND floor=? AND reply_id=?`, id, t.Page, floor, r.ID).Scan(&r.Thanks); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if _, err = stmt.ExecContext(ctx, id, t.Page, floor, r.ID, r.Member.Username, string(b)); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM cached_replies WHERE topic_id=? AND page=? AND (floor<? OR floor>=?)", id, t.Page, t.First, t.First+len(t.Replies))
	return err
}
