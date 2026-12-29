// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"v2archive/internal/limit"
	"v2archive/internal/sov2ex"
	"v2archive/internal/v2ex"
)

// Searcher provides full-text results and reports upstream cooldowns.
type Searcher interface {
	Available() error
	Search(context.Context, string, int) (sov2ex.Results, error)
}

type searchPage struct {
	sov2ex.Results
	owner  netip.Addr
	Query  string
	Number int
	More   bool
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.PostForm.Get("q"))
	if r.PostForm.Get("lookup") == "1" {
		if id, ok := v2ex.TopicID(query); ok {
			u, _ := url.Parse(query)
			redirect(w, r, "/t/"+strconv.FormatInt(id, 10)+pageQuery(pageNumber(u)))
			return
		}
	}
	number := 1
	if value := r.PostForm.Get("p"); value != "" {
		number, _ = strconv.Atoi(value)
	}
	if query == "" || !utf8.ValidString(query) || utf8.RuneCountInString(query) > 100 || number < 1 || number > sov2ex.MaxPage {
		s.render(w, r, http.StatusBadRequest, "error", page{Message: "请输入 1 至 100 个字符的搜索词和有效页码。"})
		return
	}
	if err := s.searcher.Available(); err != nil {
		s.searchError(w, r, err)
		return
	}
	challenge := page{Action: "search", Input: query, Search: searchPage{Number: number}, Return: returnPath(r.PostForm.Get("return"))}
	if !s.authorize(w, r, challenge) {
		return
	}
	results, err := s.searcher.Search(r.Context(), query, number)
	if err != nil {
		s.searchError(w, r, err)
		return
	}
	// Use a private, short-lived result URL so Back and Reload do not repeat
	// the search or put keywords into proxy access logs.
	key := rand.Text()
	s.searches.Put(key, searchPage{
		Results: results, owner: s.clientIP(r), Query: query, Number: number,
		More: number < sov2ex.MaxPage && number*sov2ex.PageSize < results.Total && len(results.Topics) > 0,
	})
	redirect(w, r, "/search/"+key)
}

func (s *Server) searchError(w http.ResponseWriter, r *http.Request, err error) {
	var rate *limit.RateLimit
	if errors.As(err, &rate) {
		s.limited(w, r, rate.Wait, "此实例已达到 SOV2EX 搜索请求上限")
		return
	}
	s.render(w, r, http.StatusBadGateway, "error", page{Message: "暂时无法获取 SOV2EX 搜索结果，请稍后重试。"})
}

func (s *Server) results(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	result, ok := s.searches.Get(key)
	if !ok || result.owner != s.clientIP(r) {
		s.render(w, r, http.StatusGone, "error", page{Message: "搜索结果已过期或不可用，请重新搜索。"})
		return
	}
	s.render(w, r, http.StatusOK, "search", page{Title: "全文搜索", Search: result})
}
