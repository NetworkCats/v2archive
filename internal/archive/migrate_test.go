// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package archive

import (
	"database/sql"
	"testing"
)

func TestInitSchema(t *testing.T) {
	for _, tc := range []struct {
		name, setup string
		wantErr     bool
		wantVersion int
		wantTables  string
	}{
		{"new", "", false, 1, "cached_pages,cached_replies,cached_topics,topic_hints,topic_lists"},
		{"rollback", "CREATE TABLE cached_replies(id INTEGER PRIMARY KEY)", true, 0, "cached_replies"},
		{"unsupported", "PRAGMA user_version = 2", true, 2, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			db.SetMaxOpenConns(1)
			if tc.setup != "" {
				if _, err := db.Exec(tc.setup); err != nil {
					t.Fatal(err)
				}
			}
			if err := initSchema(db); (err != nil) != tc.wantErr {
				t.Fatalf("unexpected initialization result: %v", err)
			}
			var version int
			var tables string
			if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRow("SELECT coalesce(group_concat(name ORDER BY name),'') FROM sqlite_schema WHERE type='table'").Scan(&tables); err != nil {
				t.Fatal(err)
			}
			if version != tc.wantVersion || tables != tc.wantTables {
				t.Fatalf("version=%d tables=%q, want version=%d tables=%q", version, tables, tc.wantVersion, tc.wantTables)
			}
		})
	}
}
