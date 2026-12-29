// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strings"

	"go.uber.org/zap"
)

const maxFormBytes = 16 << 10

// Forms and their fetch counterparts share validation, authorization and
// rate limits. The API returns redirect destinations as JSON.
func post(mux *http.ServeMux, path string, handler http.HandlerFunc) {
	submit := func(w http.ResponseWriter, r *http.Request) {
		// Parse before dispatch. PostFormValue silently accepts partial forms.
		err := r.ParseForm()
		if media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); err == nil && media == "multipart/form-data" {
			err = r.ParseMultipartForm(maxFormBytes)
		}
		if err != nil {
			if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
				formError(w, r, http.StatusRequestEntityTooLarge, "提交的数据过大。")
			} else {
				formError(w, r, http.StatusBadRequest, "无效的表单数据。")
			}
			return
		}
		handler(w, r)
	}
	mux.HandleFunc("POST "+path, submit)
	mux.HandleFunc("POST /api"+path, submit)
}

func isAPI(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, "/api/") }

type response struct {
	Location  string `json:"location,omitempty"`
	Challenge string `json:"challenge,omitempty"`
	Message   string `json:"message,omitempty"`
}

func sendJSON(w http.ResponseWriter, status int, data response) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func formError(w http.ResponseWriter, r *http.Request, status int, message string) {
	if isAPI(r) {
		sendJSON(w, status, response{Message: message})
		return
	}
	http.Error(w, message, status)
}

func redirect(w http.ResponseWriter, r *http.Request, location string) {
	if isAPI(r) {
		sendJSON(w, http.StatusOK, response{Location: location})
		return
	}
	http.Redirect(w, r, location, http.StatusSeeOther)
}

func (s *Server) renderAPI(w http.ResponseWriter, status int, name string, p page) {
	// A failed automatic submission must not start another widget loop.
	if name != "challenge" || status == http.StatusForbidden {
		sendJSON(w, status, response{Message: p.Message})
		return
	}
	var b bytes.Buffer
	if err := s.templates.ExecuteTemplate(&b, "challenge-body", p); err != nil {
		zap.L().Error("render challenge", zap.Error(err))
		sendJSON(w, http.StatusInternalServerError, response{Message: "验证页面加载失败，请重试。"})
		return
	}
	sendJSON(w, status, response{Challenge: b.String()})
}
