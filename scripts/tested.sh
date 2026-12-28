#!/usr/bin/env bash
# Run every test but the real-time e2e cases, and fail on any skip, since a skipped test is coverage that left silently.
set -euo pipefail

go test -race -json -skip '^TestEveryCaseCastsWhatItsReceiverCanPlay$' ./cmd/... ./internal/... ./services/... ./e2e/... | python3 scripts/tested.py
