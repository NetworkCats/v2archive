// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package archive keeps the latest successful V2EX responses in SQLite.
package archive

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync/atomic"

	_ "modernc.org/sqlite"
)

const maxReaders = 4

type Store struct {
	writer   *sql.DB
	reader   *sql.DB
	sequence atomic.Int64
}

// StartRequest orders requests before network I/O, independently of response
// order and wall clock adjustments. One instance owns the database.
func (s *Store) StartRequest() int64 { return s.sequence.Add(1) }

// Observe orders confirmations and misses by arrival, even if requests
// finished in a different order than they started.
func (s *Store) Observe() int64 { return s.sequence.Add(1) }

// Open initializes the archive and restores its request sequence.
func Open(path string) (*Store, error) {
	name, query, _ := strings.Cut(path, "?")
	params, err := url.ParseQuery(query)
	if err != nil {
		return nil, fmt.Errorf("parse archive options: %w", err)
	}
	// Apply connection-local settings to both pools, including reconnects.
	params.Set("_fk", "on")
	params.Set("_timeout", "5000")
	params.Set("_journal", "WAL")
	writer, err := sql.Open("sqlite", name+"?"+params.Encode())
	if err != nil {
		return nil, err
	}
	// Serialize each read-modify-write transaction from its first SELECT.
	writer.SetMaxOpenConns(1)
	if err := initSchema(writer); err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("open archive: %w", err)
	}
	reader, err := openReader(writer, name, params)
	if err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("open archive reader: %w", err)
	}
	s := &Store{writer: writer, reader: reader}
	var last int64
	err = reader.QueryRow(`SELECT coalesce(max(n),0) FROM (
		SELECT max(observed_id) AS n FROM cached_topics UNION ALL
		SELECT max(request_id) FROM topic_lists UNION ALL
		SELECT max(observed_id) FROM topic_hints)`).Scan(&last)
	if err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("restore archive sequence: %w", err)
	}
	s.sequence.Store(last)
	return s, nil
}

func openReader(writer *sql.DB, name string, params url.Values) (*sql.DB, error) {
	var mode string
	if err := writer.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		return nil, err
	}
	// In-memory and temporary databases cannot use WAL. Shared caches
	// also take table locks that can block readers during writes.
	if mode != "wal" || params.Get("cache") == "shared" {
		return writer, nil
	}
	params.Del("_journal")
	params.Set("_query_only", "on")
	reader, err := sql.Open("sqlite", name+"?"+params.Encode())
	if err != nil {
		return nil, err
	}
	reader.SetMaxOpenConns(maxReaders)
	reader.SetMaxIdleConns(maxReaders)
	return reader, nil
}

func (s *Store) Close() error {
	if s.reader == s.writer {
		return s.writer.Close()
	}
	return errors.Join(s.reader.Close(), s.writer.Close())
}
