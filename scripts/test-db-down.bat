@echo off
docker compose -p go-rest-api-test -f docker-compose.test.yml down -v
exit /b %errorlevel%
