#!/usr/bin/env sh
set -eu
docker compose -p go-rest-api-test -f docker-compose.test.yml down -v
