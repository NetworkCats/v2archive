-- SPDX-FileCopyrightText: 2026 V2Archive contributors
-- SPDX-License-Identifier: AGPL-3.0-only

CREATE TABLE topic_lists (
    page INTEGER PRIMARY KEY,
    total INTEGER NOT NULL,
    request_id INTEGER NOT NULL,
    expires INTEGER NOT NULL,
    data BLOB NOT NULL
) STRICT;

-- Keep recent list observations even when a node insertion shifts the pages.
CREATE TABLE topic_hints (
    id INTEGER PRIMARY KEY,
    replies INTEGER NOT NULL,
    observed_id INTEGER NOT NULL,
    request_id INTEGER NOT NULL,
    expires INTEGER NOT NULL
) STRICT;

CREATE INDEX topic_hints_observed ON topic_hints(observed_id);
CREATE INDEX topic_hints_expiry ON topic_hints(expires);

CREATE TABLE cached_topics (
    id INTEGER PRIMARY KEY,
    pages INTEGER NOT NULL,
    request_id INTEGER NOT NULL,
    observed_id INTEGER NOT NULL,
    topic TEXT NOT NULL
) STRICT;

CREATE INDEX cached_topics_observed ON cached_topics(observed_id);

CREATE TABLE cached_pages (
    topic_id INTEGER NOT NULL REFERENCES cached_topics(id),
    page INTEGER NOT NULL,
    first_floor INTEGER NOT NULL,
    expires INTEGER NOT NULL,
    PRIMARY KEY(topic_id, page)
) STRICT, WITHOUT ROWID;

CREATE TABLE cached_replies (
    topic_id INTEGER NOT NULL,
    page INTEGER NOT NULL,
    floor INTEGER NOT NULL,
    reply_id INTEGER NOT NULL,
    username TEXT NOT NULL,
    reply TEXT NOT NULL,
    PRIMARY KEY(topic_id, page, floor),
    FOREIGN KEY(topic_id, page) REFERENCES cached_pages(topic_id, page) ON DELETE CASCADE
) STRICT, WITHOUT ROWID;

PRAGMA user_version = 1;
