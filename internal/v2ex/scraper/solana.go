// SPDX-FileCopyrightText: 2026 V2Archive contributors
// SPDX-License-Identifier: AGPL-3.0-only

package scraper

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/mr-tron/base58"
)

const edge = "https://edge.v2ex.com"

var (
	errKey     = errors.New("invalid SOLANA_PRIVATE_KEY: expected a Base58 seed or Solana keypair, or a JSON byte array")
	errLogin   = errors.New("V2EX Solana sign-in failed")
	validNonce = regexp.MustCompile("^[a-zA-Z0-9]{8,128}$")
)

type wallet struct {
	key     ed25519.PrivateKey
	address string
}

func parseWallet(raw string) (wallet, error) {
	raw = strings.TrimSpace(raw)
	var b []byte
	var err error
	if strings.HasPrefix(raw, "[") {
		err = json.Unmarshal([]byte(raw), &b)
	} else {
		b, err = base58.Decode(raw)
	}
	if err != nil || (len(b) != ed25519.SeedSize && len(b) != ed25519.PrivateKeySize) {
		return wallet{}, errKey
	}
	key := ed25519.NewKeyFromSeed(b[:ed25519.SeedSize])
	if len(b) == ed25519.PrivateKeySize && !bytes.Equal(key, b) {
		return wallet{}, errKey
	}
	return wallet{key, base58.Encode(key.Public().(ed25519.PublicKey))}, nil
}

// Only sign V2EX's fixed SIWS challenge. Never sign an opaque server payload.
func (w wallet) sign(data []byte, now time.Time) ([]byte, error) {
	var n struct {
		Domain, URI, Statement, Version, ChainID, Nonce, IssuedAt, ExpirationTime string
	}
	if json.Unmarshal(data, &n) != nil || n.Domain != "edge.v2ex.com" || n.URI != edge+"/signin" ||
		n.Statement != "Sign in to V2EX with your Solana wallet." || n.Version != "1" || n.ChainID != "mainnet" || !validNonce.MatchString(n.Nonce) {
		return nil, errLogin
	}
	start, err := time.Parse(time.RFC3339, n.IssuedAt)
	end, endErr := time.Parse(time.RFC3339, n.ExpirationTime)
	if err != nil || endErr != nil || start.After(now.Add(time.Minute)) || !end.After(now) || !end.After(start) || end.Sub(start) > 10*time.Minute {
		return nil, errLogin
	}
	message := fmt.Sprintf(`%s wants you to sign in with your Solana account:
%s

%s

URI: %s
Version: %s
Chain ID: %s
Nonce: %s
Issued At: %s
Expiration Time: %s`, n.Domain, w.address, n.Statement, n.URI, n.Version, n.ChainID, n.Nonce, n.IssuedAt, n.ExpirationTime)
	return json.Marshal(map[string]string{
		"public_key": w.address, "mode": "siws", "message": message,
		"signature": hex.EncodeToString(ed25519.Sign(w.key, []byte(message))),
	})
}
