#!/usr/bin/env sh
set -eu
docker compose -p go-rest-api-test -f docker-compose.test.yml up -d --wait --wait-timeout 60
