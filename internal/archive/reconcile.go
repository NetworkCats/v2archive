// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package archive

import (
	"context"
	"database/sql"

	"v2archive/internal/v2ex"
)

// PageGap identifies a former last page that no longer covers its range.
type PageGap struct{ Count int }

func (*PageGap) Error() string { return "reply page no longer covers its expected floors" }

type pageAction uint8

const (
	skipPage pageAction = iota
	saveFresh
	saveExpired
)

// reconcile runs inside the save transaction, before replacing any replies.
func (old cachedTopic) reconcile(ctx context.Context, tx *sql.Tx, t *v2ex.Thread, requestID int64) (pageAction, error) {
	if old.pages == 0 {
		return saveFresh, nil
	}
	late := old.requestID > requestID
	if err := mergeTopic(&t.Topic, old.topic, late); err != nil {
		return skipPage, err
	}
	// The scraper can only infer the first page's size from the rows it
	// received. Check it against cached bounds before trimming any replies.
	if t.Page == 1 && t.Pages > 1 {
		last, err := expectedLastFloor(ctx, tx, *t)
		if err != nil {
			return skipPage, err
		}
		if len(t.Replies) < last {
			return skipPage, v2ex.ErrIncomplete
		}
	}
	switch {
	case late && old.topic.Count != t.Topic.Count:
		return old.reconcileLate(ctx, tx, t)
	case old.topic.Count > t.Topic.Count || old.pages > t.Pages:
		return saveFresh, shrink(ctx, tx, *t, old.topic.Count-t.Topic.Count)
	case old.topic.Count < t.Topic.Count:
		_, err := tx.ExecContext(ctx, "UPDATE cached_pages SET expires=0 WHERE topic_id=? AND page=?", t.Topic.ID, old.pages)
		return saveFresh, err
	}
	return saveFresh, nil
}

// A late response can fill a missing page, but cannot undo a newer count.
func (old cachedTopic) reconcileLate(ctx context.Context, tx *sql.Tx, t *v2ex.Thread) (pageAction, error) {
	if t.Page > old.pages {
		return skipPage, nil
	}
	shrank := old.topic.Count < t.Topic.Count
	wasLast := t.Page == t.Pages
	t.Topic.Count, t.Pages = old.topic.Count, old.pages
	if shrank {
		// Preserve rows already realigned by a shrink. A previously unseen
		// page may still be useful as a fallback up to the new last floor.
		var cached bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM cached_pages
			WHERE topic_id=? AND page=?)`, t.Topic.ID, t.Page).Scan(&cached)
		if err != nil || cached {
			return skipPage, err
		}
		remaining := max(0, t.Topic.Count-t.First+1)
		t.Replies = t.Replies[:min(len(t.Replies), remaining)]
		return saveExpired, nil
	}
	if wasLast {
		last, err := expectedLastFloor(ctx, tx, *t)
		if err != nil {
			return skipPage, err
		}
		if t.First+len(t.Replies)-1 < last {
			return skipPage, &PageGap{Count: t.Topic.Count}
		}
	}
	return saveFresh, nil
}

// Only a successfully parsed topic confirms a shrink. A 404 by itself
// never deletes the last readable copy.
func shrink(ctx context.Context, tx *sql.Tx, t v2ex.Thread, removed int) error {
	if err := realignReplies(ctx, tx, t, removed); err != nil {
		return err
	}
	id := t.Topic.ID
	if _, err := tx.ExecContext(ctx, "DELETE FROM cached_pages WHERE topic_id=? AND page>?", id, t.Pages); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM cached_replies WHERE topic_id=? AND page=? AND floor>?", id, t.Pages, t.Topic.Count); err != nil {
		return err
	}
	// A removal can shift every subsequent floor.
	_, err := tx.ExecContext(ctx, "UPDATE cached_pages SET expires=0 WHERE topic_id=?", id)
	return err
}

// If the last reply on the refreshed page moved up by the entire decrease,
// the cached suffix can move with it. Do this before trimming the old tail.
// Without a matching boundary, leave the expired rows at their known floors.
func realignReplies(ctx context.Context, tx *sql.Tx, t v2ex.Thread, removed int) error {
	size := len(t.Replies)
	if removed <= 0 || t.Page >= t.Pages || size == 0 {
		return nil
	}
	id := t.Topic.ID
	boundary := t.First + size - 1 + removed
	var matched bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM cached_replies
		WHERE topic_id=? AND page=? AND floor=? AND reply_id=?)`,
		id, (boundary-1)/size+1, boundary, t.Replies[size-1].ID).Scan(&matched)
	if err != nil || !matched {
		return err
	}
	// Stage the old floors as negative keys so overlapping ranges cannot
	// overwrite one another. Only move replies to previously cached pages.
	if _, err := tx.ExecContext(ctx, "UPDATE cached_replies SET floor=-floor WHERE topic_id=? AND page>?", id, t.Page); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE cached_replies AS r
		SET page=(-floor-?1-1)/?2+1, floor=-floor-?1
		WHERE topic_id=?3 AND floor < -?4 AND EXISTS (
			SELECT 1 FROM cached_pages WHERE topic_id=?3 AND page=(-r.floor-?1-1)/?2+1
		)`, removed, size, id, boundary); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM cached_replies WHERE topic_id=? AND floor<0", id)
	return err
}

// Every page can carry topic updates. Prefer the latest request and fill
// only missing fields from the other response. Reconcile counts separately.
func mergeTopic(t *v2ex.Topic, old v2ex.Topic, late bool) error {
	if t.Created != old.Created || t.Member.Username != old.Member.Username {
		return v2ex.ErrIncomplete
	}
	if late {
		count := t.Count
		*t, old = old, *t
		t.Count = count
	}
	if t.Title == "" {
		t.Title = old.Title
	}
	if t.Member.Avatar == "" {
		t.Member.Avatar = old.Member.Avatar
	}
	// Do not pair new plain text with HTML from a different revision.
	if t.HTML == "" && (t.Content == "" || t.Content == old.Content) {
		t.HTML, t.Content = old.HTML, old.Content
	}
	d, fallback := &t.Details, old.Details
	d.Native = d.Native || fallback.Native
	if d.Modified == 0 {
		d.Modified = fallback.Modified
	}
	// Appendices are numbered. Keep edits to the supplied prefix if the
	// response omits later entries.
	if n := len(d.Appendices); n < len(fallback.Appendices) {
		d.Appendices = append(d.Appendices[:n:n], fallback.Appendices[n:]...)
	}
	if len(d.Tags) == 0 {
		d.Tags = fallback.Tags
	}
	if d.Missing.Views {
		d.Views, d.Missing.Views = fallback.Views, fallback.Missing.Views
	}
	if d.Missing.Upvotes {
		d.Upvotes, d.Missing.Upvotes = fallback.Upvotes, fallback.Missing.Upvotes
	}
	if d.Missing.Thanks {
		d.Thanks, d.Missing.Thanks = fallback.Thanks, fallback.Missing.Thanks
	}
	if d.Missing.Favorites {
		d.Favorites, d.Missing.Favorites = fallback.Favorites, fallback.Missing.Favorites
	}
	return nil
}
