// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Command v2archive serves a read-only frontend of V2EX Flamewar topics.
package main

import (
	"context"
	"errors"
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"go.uber.org/zap"

	"v2archive/internal/archive"
	"v2archive/internal/reader"
	"v2archive/internal/sov2ex"
	"v2archive/internal/turnstile"
	"v2archive/internal/v2ex/scraper"
	"v2archive/internal/web"
)

func main() {
	cfg, err := loadConfig(os.Getenv)
	logConfig := zap.NewProductionConfig()
	logConfig.Sampling = nil
	if cfg.dev {
		logConfig = zap.NewDevelopmentConfig()
	}
	logConfig.DisableStacktrace = true
	logger := zap.Must(logConfig.Build())
	zap.ReplaceGlobals(logger)

	if err == nil {
		err = run(cfg)
	}
	if err != nil {
		logger.Error("server stopped", zap.Error(err))
	}
	_ = logger.Sync()
	if err != nil {
		os.Exit(1)
	}
}

func run(cfg config) error {
	logger := zap.L()
	if cfg.dev {
		logger.Warn("development mode: using Turnstile test keys, visitor rate limits disabled")
	}
	verify, err := turnstile.New(cfg.siteKey, cfg.secretKey, cfg.dev)
	if err != nil {
		return err
	}
	source, err := scraper.New(cfg.walletKey, cfg.dbPath+".cookies")
	if err != nil {
		return err
	}
	store, err := archive.Open(cfg.dbPath)
	if err != nil {
		return err
	}
	defer func() {
		if err := store.Close(); err != nil {
			logger.Error("closing database", zap.Error(err))
		}
	}()

	pages := reader.New(store, source, cfg.workers)
	handler := web.New(pages, sov2ex.New(), verify, web.Config{
		TrustedProxy: cfg.trustedProxy, DevMode: cfg.dev,
	})
	server, err := newHTTPServer(cfg.listenAddr, handler, logger)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	var login sync.WaitGroup
	login.Go(func() {
		loginCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := source.SignIn(loginCtx); err != nil && ctx.Err() == nil {
			logger.Warn("V2EX sign-in failed, will retry on next request", zap.Error(err))
		}
	})
	logger.Info("v2archive started",
		zap.String("address", listener.Addr().String()),
		zap.Int("v2ex_concurrency", cfg.workers),
		zap.Bool("turnstile", verify.SiteKey != ""),
	)
	serveErr := serve(ctx, server, listener)
	stop()

	// Drain active page requests before closing SQLite.
	drainCtx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	shutdownErr := shutdown(drainCtx, server)
	login.Wait()
	return errors.Join(serveErr, shutdownErr)
}
