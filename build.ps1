# Сборка всех бинарников проекта в папку bin/.
# Запуск: .\build.ps1

$ErrorActionPreference = "Stop"

$ROOT = Split-Path -Parent $MyInvocation.MyCommand.Definition
Set-Location $ROOT

New-Item -ItemType Directory -Path "bin" -Force | Out-Null

# -ldflags "-s -w" убирает отладочную информацию => бинарник в 2-3 раза меньше.
$ldflags = "-s -w"

Write-Host "==> building backend.exe"
go build -ldflags $ldflags -o "bin\backend.exe" ./backend
if ($LASTEXITCODE -ne 0) { throw "backend build failed" }

Write-Host "==> building gateway.exe"
go build -ldflags $ldflags -o "bin\gateway.exe" ./gateway
if ($LASTEXITCODE -ne 0) { throw "gateway build failed" }

Write-Host "==> building loadgen.exe"
go build -ldflags $ldflags -o "bin\loadgen.exe" ./loadgen
if ($LASTEXITCODE -ne 0) { throw "loadgen build failed" }

Write-Host ""
Write-Host "Done. Binaries in bin\:"
Get-ChildItem bin\*.exe | Format-Table Name, @{Name="Size, MB"; Expression={[math]::Round($_.Length / 1MB, 2)}}
