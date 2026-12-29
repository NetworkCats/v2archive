// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"errors"
	"net/http"
	"strconv"

	"go.uber.org/zap"

	"v2archive/internal/limit"
	"v2archive/internal/reader"
	"v2archive/internal/v2ex"
)

func requestedPage(r *http.Request) (int, bool) {
	params := r.URL.Query()
	if r.Method == http.MethodPost {
		params = r.PostForm
	}
	if !params.Has("p") {
		return 1, true
	}
	raw := params.Get("p")
	n, err := strconv.Atoi(raw)
	return n, err == nil && len(params["p"]) == 1 && n >= 1 && n <= 10000 && strconv.Itoa(n) == raw
}

func (s *Server) fetchError(w http.ResponseWriter, r *http.Request, err error) {
	var rate *limit.RateLimit
	switch {
	case errors.As(err, &rate):
		s.limited(w, r, rate.Wait, "此实例已达到 V2EX 请求上限")
	case errors.Is(err, reader.ErrCache):
		s.internal(w, r, err)
	case errors.Is(err, reader.ErrBusy):
		w.Header().Set("Retry-After", "5")
		s.render(w, r, http.StatusServiceUnavailable, "error", page{Message: "当前访问人数较多，请稍后重试。"})
	case errors.Is(err, v2ex.ErrForbidden):
		s.render(w, r, http.StatusForbidden, "error", page{Message: "V2EX 拒绝访问，请稍后重试。"})
	case errors.Is(err, v2ex.ErrNode):
		s.render(w, r, http.StatusUnprocessableEntity, "error", page{Message: "这个帖子不在水深火热节点。"})
	default:
		zap.L().Warn("V2EX fetch failed", zap.String("route", r.Pattern), zap.Error(err))
		s.render(w, r, http.StatusBadGateway, "error", page{Message: "暂时无法获取 V2EX 数据，请稍后重试。"})
	}
}
