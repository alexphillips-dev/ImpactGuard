$ErrorActionPreference = 'Stop'
Set-Location (Join-Path $PSScriptRoot '..')
& go test ./...
if ($LASTEXITCODE -ne 0) { throw 'Go tests failed' }
& go vet ./...
if ($LASTEXITCODE -ne 0) { throw 'Go vet failed' }
& go run ./cmd/impactguard validate -fixture fixtures/homelab.json
if ($LASTEXITCODE -ne 0) { throw 'Fixture validation failed' }
if (Get-Command node -ErrorAction SilentlyContinue) {
  & node --check internal/server/static/app.js
  if ($LASTEXITCODE -ne 0) { throw 'JavaScript syntax check failed' }
}
Write-Host 'Development checks passed (does not imply Unraid compatibility).'
