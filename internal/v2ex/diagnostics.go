// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package v2ex

import (
	"errors"

	"go.uber.org/zap"
)

// ParseError carries structural diagnostics without retaining the source document.
type ParseError struct {
	Field   string
	Details []zap.Field
}

func (e *ParseError) Error() string { return ErrIncomplete.Error() + ": " + e.Field }
func (e *ParseError) Unwrap() error { return ErrIncomplete }

// FetchFields uses the validated page key, never the request URL or form.
func FetchFields(id int64, page int, err error) []zap.Field {
	fields := []zap.Field{zap.Int("page", page), zap.Error(err)}
	if id > 0 {
		fields = append(fields, zap.Int64("topic_id", id))
	}
	if parse, ok := errors.AsType[*ParseError](err); ok {
		fields = append(fields, zap.String("parse_field", parse.Field))
		fields = append(fields, parse.Details...)
	}
	return fields
}
