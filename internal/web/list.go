// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"net/http"
	"net/netip"
	"strconv"
)

type listRedirect struct {
	ip   netip.Addr
	page int
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	number, ok := requestedPage(r)
	if !ok {
		s.render(w, r, http.StatusBadRequest, "error", page{Message: "请输入有效的页码。"})
		return
	}
	list, err := s.reader.CachedList(r.Context(), number)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	// A concurrent change to node offsets may prevent publication or evict
	// the page between POST and GET. Prefer any newer shared cache entry.
	key := listRedirect{s.clientIP(r), number}
	if r.Method == http.MethodGet && key.ip.IsValid() {
		if snapshot, ok := s.listRedirects.Take(key); ok && list.Page == 0 {
			list = snapshot
		}
	}
	if s.needsAuthorization(r, list.Page == 0) {
		challenge := page{Action: "list", Number: number, Input: "水深火热 · 第 " + strconv.Itoa(number) + " 页", Return: "/"}
		if !s.authorize(w, r, challenge) {
			return
		}
	}
	if list.Page == 0 {
		list, err = s.reader.RefreshList(r.Context(), number)
		if err != nil {
			s.fetchError(w, r, 0, number, err)
			return
		}
		if r.Method == http.MethodPost && key.ip.IsValid() {
			s.listRedirects.Put(key, list)
		}
	}
	if r.Method == http.MethodPost {
		redirect(w, r, "/go/flamewar"+pageQuery(int64(number)))
		return
	}
	s.render(w, r, http.StatusOK, "list", page{Title: "水深火热", List: list})
}

func totalCount(total int) string {
	s := strconv.Itoa(total)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
