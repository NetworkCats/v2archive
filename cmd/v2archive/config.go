// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"cmp"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"v2archive/internal/reader"
)

type config struct {
	listenAddr, dbPath string
	dev                bool
	workers            int
	trustedProxy       netip.Prefix
	siteKey, secretKey string
	walletKey          string
}

func loadConfig(getenv func(string) string) (config, error) {
	var c config
	var err error
	c.dev, err = strconv.ParseBool(cmp.Or(getenv("DEV_MODE"), "false"))
	if err != nil {
		return c, fmt.Errorf("DEV_MODE: %w", err)
	}
	c.workers, err = strconv.Atoi(cmp.Or(getenv("V2EX_CONCURRENCY"), strconv.Itoa(reader.DefaultWorkers)))
	if err != nil || c.workers < 1 || c.workers > reader.MaxWorkers {
		return c, fmt.Errorf("V2EX_CONCURRENCY must be between 1 and %d", reader.MaxWorkers)
	}
	if raw := getenv("TRUSTED_PROXY"); raw != "" {
		c.trustedProxy, err = netip.ParsePrefix(raw)
		if err != nil {
			return c, fmt.Errorf("TRUSTED_PROXY: %w", err)
		}
	}
	c.listenAddr = cmp.Or(getenv("LISTEN_ADDR"), "127.0.0.1:8080")
	c.dbPath = cmp.Or(getenv("DB_PATH"), "v2archive.db")
	c.siteKey = getenv("TURNSTILE_SITE_KEY")
	c.secretKey = getenv("TURNSTILE_SECRET_KEY")
	c.walletKey = strings.TrimSpace(getenv("SOLANA_PRIVATE_KEY"))
	if c.walletKey == "" {
		return c, errors.New("SOLANA_PRIVATE_KEY is required for V2EX sign-in")
	}
	return c, nil
}
