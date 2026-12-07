@echo off
setlocal
cd /d "%~dp0.."
where go >nul 2>nul
if errorlevel 1 (
  echo Go is not installed or not on PATH. Install a maintained Go toolchain.
  exit /b 1
)
echo Starting ImpactGuard read-only development demo at http://127.0.0.1:8787

go run ./cmd/impactguard serve -fixture fixtures/homelab.json
endlocal
