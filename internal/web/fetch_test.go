// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"v2archive/internal/v2ex"
)

func captureFetchLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	encoder := zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig())
	logger := zap.New(zapcore.NewCore(encoder, zapcore.AddSync(&buf), zap.WarnLevel))
	t.Cleanup(zap.ReplaceGlobals(logger))
	return &buf
}

func TestFetchLogs(t *testing.T) {
	h, src := setup(t, testOptions{})
	logs := captureFetchLogs(t)
	src.err = &v2ex.ParseError{Field: "reply.parent missing", Details: []zap.Field{zap.Int("floor", 13)}}
	form := url.Values{"p": {"2"}, "cf-turnstile-response": {"private-token"}}
	w := request(t, h, "POST", "/api/t/42?p=9&key=private-query", form, 502)
	if strings.Contains(w.Body.String(), "reply.parent") {
		t.Fatal("exposed parser details to the visitor")
	}
	src.listStub.err = v2ex.ErrIncomplete
	request(t, h, "GET", "/go/flamewar?p=4", nil, 502)
	src.err = v2ex.ErrForbidden
	request(t, h, "GET", "/replies/43", nil, 403)
	if strings.Contains(logs.String(), "private-") {
		t.Fatal("logged raw form or query data")
	}
	dec := json.NewDecoder(logs)
	for _, want := range []map[string]any{
		{"route": "POST /api/t/{id}", "page": 2.0, "topic_id": 42.0, "status": 502.0, "parse_field": "reply.parent missing", "floor": 13.0},
		{"route": "GET /go/flamewar", "page": 4.0, "status": 502.0},
		{"route": "GET /replies/{id}", "page": 1.0, "topic_id": 43.0, "status": 403.0},
	} {
		var got map[string]any
		if err := dec.Decode(&got); err != nil {
			t.Fatal(err)
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s: got %v, want %v", k, got[k], v)
			}
		}
		if got["topic_id"] != want["topic_id"] || got["level"] != "warn" || got["error"] == nil {
			t.Fatal(got)
		}
	}
	if dec.More() {
		t.Fatal("unexpected extra logs")
	}
}

func TestCanceledFetchLog(t *testing.T) {
	h, _ := setup(t, testOptions{})
	logs := captureFetchLogs(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r := httptest.NewRequestWithContext(ctx, "GET", "/t/42", nil)
	h.fetchError(httptest.NewRecorder(), r, 42, 1, context.Canceled)
	if logs.Len() != 0 {
		t.Fatal("client cancellation logged as an upstream failure")
	}
}

func TestIncompleteRefreshLog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, src := setup(t, testOptions{})
		logs := captureFetchLogs(t)
		request(t, h, "GET", "/t/42", nil, 200)
		time.Sleep(2 * time.Minute)
		src.err = &v2ex.ParseError{Field: "page bounds"}
		request(t, h, "GET", "/t/42", nil, 200)
		request(t, h, "GET", "/t/42", nil, 200)
		var got map[string]any
		if err := json.Unmarshal(logs.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got["cache_fallback"] != true || got["topic_id"] != 42.0 || got["page"] != 1.0 || got["parse_field"] != "page bounds" {
			t.Fatal(got)
		}
	})
}
