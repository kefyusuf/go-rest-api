#!/usr/bin/env sh
set -eu
sh scripts/test-db-up.sh
TEST_DATABASE_URL="postgres://postgres:postgres@localhost:${TEST_POSTGRES_PORT:-15433}/go_lang_test?sslmode=disable" TEST_REDIS_URL="redis://localhost:${TEST_REDIS_PORT:-16379}/0" REQUIRE_INTEGRATION=1 go test -count=1 ./...
