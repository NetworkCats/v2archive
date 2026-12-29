#!/bin/sh
# SPDX-FileCopyrightText: 2026 V2Archive contributors
# SPDX-License-Identifier: AGPL-3.0-only

# Exercise the origin and an echo upstream in a disposable, isolated container.
set -eu
cd "$(dirname "$0")"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=archive.example.com \
    -out "$tmp/archive.example.com.pem" -keyout "$tmp/archive.example.com.key" 2>/dev/null
cat > "$tmp/echo.conf" <<'NGINX'
server {
    listen 127.0.0.1:8080;
    return 200 "$http_x_real_ip|$http_x_forwarded_for|$http_forwarded|$http_cf_connecting_ip";
}
NGINX
docker run --rm --network none \
    -v "$PWD/nginx.conf:/etc/nginx/conf.d/default.conf:ro" \
    -v "$tmp:/etc/nginx/ssl:ro" \
    -v "$tmp/echo.conf:/etc/nginx/conf.d/echo.conf:ro" \
    nginx:alpine sh -ec '
    nginx -t
    nginx
    check() {
        expected=$1
        shift
        actual=$(curl -ksS --noproxy "*" --resolve archive.example.com:443:127.0.0.1 \
            -H "X-Real-IP: 192.0.2.42" -H "X-Forwarded-For: 192.0.2.42" \
            -H "Forwarded: for=192.0.2.42" "$@" -w " %{response_code}" https://archive.example.com/)
        case "$expected" in
            400|421) actual=${actual##* } ;;
        esac
        if [ "$actual" != "$expected" ]; then
            echo "Expected $expected, got $actual" >&2
            exit 1
        fi
    }
    for ip in 203.0.113.5 2001:db8::5; do
        check "$ip||| 200" -H "CF-Connecting-IP: $ip"
    done
    check 400
    check 400 -H "CF-Connecting-IP: 999.0.0.1"
    check 400 -H "CF-Connecting-IP: 192.0.2.1:80"
    check 400 -H "CF-Connecting-IP: 192.0.2.1, 192.0.2.2"
    check 400 -H "CF-Connecting-IP: 192.0.2.1" -H "CF-Connecting-IP: 192.0.2.2"
    check 421 -H "Host: wrong.example.com" -H "CF-Connecting-IP: 192.0.2.1"
    echo "Origin checks passed"
'
