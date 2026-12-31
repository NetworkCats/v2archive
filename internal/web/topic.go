// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"errors"
	"net/http"
	"strconv"

	"v2archive/internal/v2ex"
)

const repliesRoute = "GET /replies/{id}"

func (s *Server) topic(w http.ResponseWriter, r *http.Request) {
	id, ok := v2ex.ParseID(r.PathValue("id"))
	number, valid := requestedPage(r)
	if !ok || !valid {
		http.NotFound(w, r)
		return
	}
	p, err := s.reader.CachedTopic(r.Context(), id, number)
	missing := errors.Is(err, v2ex.ErrMissing)
	if err != nil && !missing {
		s.internal(w, r, err)
		return
	}
	fetch := !missing && !p.Fresh()
	if s.needsAuthorization(r, fetch) {
		challenge := page{Action: "topic", ID: id, Number: number, Input: "水深火热 · 帖子 #" + strconv.FormatInt(id, 10), Return: "/go/flamewar"}
		if !s.authorize(w, r, challenge) {
			return
		}
	}
	if fetch {
		p, err = s.reader.RefreshTopic(r.Context(), id, number)
	}
	if errors.Is(err, v2ex.ErrMissing) {
		s.unavailable(w, r, id, number)
		return
	}
	if err != nil {
		s.fetchError(w, r, id, number, err)
		return
	}
	if r.Method == http.MethodPost {
		redirect(w, r, topicPath(id, number))
		return
	}
	name := "topic"
	if r.Pattern == repliesRoute {
		name = "replies"
	}
	s.render(w, r, http.StatusOK, name, page{ID: id, Title: p.Topic.Title, Thread: p})
}

func topicPath(id int64, number int) string {
	return "/t/" + strconv.FormatInt(id, 10) + pageQuery(int64(number))
}

func (s *Server) unavailable(w http.ResponseWriter, r *http.Request, id int64, number int) {
	n, err := s.reader.FirstCachedPage(r.Context(), id)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if n > 0 && r.Pattern != repliesRoute {
		redirect(w, r, topicPath(id, n))
		return
	}
	if r.Method == http.MethodPost {
		redirect(w, r, topicPath(id, number))
		return
	}
	s.render(w, r, http.StatusOK, "error", page{Message: "V2EX 未返回此帖，本站也没有缓存该页。"})
}
