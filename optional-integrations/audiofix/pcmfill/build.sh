#!/usr/bin/env bash
# Build pcmfill for Clova ON+ (linux/arm64, static) and run the host test.
set -euo pipefail
cd "$(dirname "$0")"
go vet ./...
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o pcmfill-amd64 .
python3 test_pcmfill.py ./pcmfill-amd64
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o pcmfill-arm64 .
sha256sum pcmfill-arm64
