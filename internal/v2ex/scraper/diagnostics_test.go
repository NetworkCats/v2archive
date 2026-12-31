// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package scraper

import (
	"errors"
	"strings"
	"testing"

	"go.uber.org/zap/zapcore"

	"v2archive/internal/v2ex"
)

func TestParseDiagnostics(t *testing.T) {
	missing := strings.NewReplacer(
		`id="r_102"`, `id="r_102" data-depth="3"`,
		`<i class="reply-tree-join" data-for="101"></i>`, "",
		"<p>reply</p>", "<p>private-body</p>",
	).Replace(testPage(1))
	for _, tc := range []struct {
		name, body, field string
		page              int
		want              map[string]any
	}{
		{"row before sorting", missing, "reply.parent missing", 1, map[string]any{
			"reply_row": int64(1), "floor": int64(2), "reply_id": int64(102), "depth": int64(3),
			"has_parent_attr": false, "join_count": int64(0), "rows": int64(2), "total": int64(3),
		}},
		{"invalid parent", strings.Replace(testPage(1), `data-for="101"`, `data-for="private-value"`, 1),
			"reply.parent id", 1, map[string]any{"join_count": int64(1)}},
		{"wrong page", testPage(1), "pagination.input", 2, map[string]any{"actual_page": int64(1)}},
		{"short last page", strings.Replace(testPage(2), "3 条回复", "4 条回复", 1), "page bounds", 2, map[string]any{
			"total": int64(4), "pages": int64(2), "rows": int64(1), "first_floor": int64(3),
			"last_floor": int64(3), "inferred_page_size": int64(2),
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := parseFixture(t, tc.body, tc.page)
			if err == nil {
				_, err = p.thread(tc.page)
			}
			if !errors.Is(err, v2ex.ErrIncomplete) {
				t.Fatal(err)
			}
			enc := zapcore.NewMapObjectEncoder()
			for _, field := range v2ex.FetchFields(7, tc.page, err) {
				field.AddTo(enc)
			}
			if enc.Fields["parse_field"] != tc.field {
				t.Fatal(enc.Fields)
			}
			for k, v := range tc.want {
				if enc.Fields[k] != v {
					t.Errorf("%s: got %v, want %v", k, enc.Fields[k], v)
				}
			}
			for _, value := range enc.Fields {
				if s, ok := value.(string); ok && strings.Contains(s, "private-") {
					t.Fatal("logged page data")
				}
			}
		})
	}
}
