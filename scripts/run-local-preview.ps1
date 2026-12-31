# SolarOS Local Windows Preview Launcher
# Starts SolarOS Hub (Command Deck + Custom Media UI) and Local AI Indexer quietly on Windows for instant testing!
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$go = "$env:USERPROFILE\.local\go-toolchain\go\bin\go.exe"
if (-not (Test-Path $go)) { $go = "go" }

Set-Location $repo
Write-Host "==> Starting SolarOS AI Indexer on http://127.0.0.1:7075 ..." -ForegroundColor Cyan
$aiProc = Start-Process -FilePath python -ArgumentList "ai-engine/indexer/server.py","--listen","127.0.0.1","--port","7075","--db","$env:TEMP\solar-ai-preview.db" -PassThru -NoNewWindow

try {
    Write-Host "==> Starting SolarOS Command Deck on http://localhost:7070 (Media UI: http://localhost:7070/watch)" -ForegroundColor Yellow
    & $go run ./cmd/solar-hub --listen :7070 --db "$env:TEMP\solar-preview.db" --state "$env:TEMP\solar-cluster.json"
} finally {
    if ($aiProc -and -not $aiProc.HasExited) { Stop-Process -Id $aiProc.Id -Force }
}
