@echo off
setlocal
call scripts\test-db-up.bat
if errorlevel 1 exit /b %errorlevel%
if not defined TEST_POSTGRES_PORT set "TEST_POSTGRES_PORT=15433"
if not defined TEST_REDIS_PORT set "TEST_REDIS_PORT=16379"
set "TEST_DATABASE_URL=postgres://postgres:postgres@localhost:%TEST_POSTGRES_PORT%/go_lang_test?sslmode=disable"
set "TEST_REDIS_URL=redis://localhost:%TEST_REDIS_PORT%/0"
set "REQUIRE_INTEGRATION=1"
go test -count=1 ./...
exit /b %errorlevel%
