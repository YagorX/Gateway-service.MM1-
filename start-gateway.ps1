# Запускает gateway в выбранном режиме (rr / mm1 / mm1plus).
# Запуск:
#   .\start-gateway.ps1                # mm1plus по умолчанию
#   .\start-gateway.ps1 -Mode rr
#   .\start-gateway.ps1 -Mode mm1

param(
    [ValidateSet("rr","mm1","mm1plus")]
    [string]$Mode = "mm1plus",
    [int]$Port = 8090
)

$ErrorActionPreference = "Stop"

$ROOT = Split-Path -Parent $MyInvocation.MyCommand.Definition
Set-Location $ROOT

if (-not (Test-Path "bin\gateway.exe")) {
    Write-Host "bin\gateway.exe not found - building..."
    .\build.ps1
}

New-Item -ItemType Directory -Path "runlogs" -Force | Out-Null

Write-Host "==> starting gateway (mode=$Mode, port=$Port)"

$p = Start-Process -FilePath "bin\gateway.exe" `
                   -ArgumentList "-mode",$Mode,"-port",$Port `
                   -RedirectStandardOutput "runlogs\gateway_$Mode.out.log" `
                   -RedirectStandardError  "runlogs\gateway_$Mode.err.log" `
                   -WindowStyle Hidden `
                   -PassThru

@{ pid = $p.Id; mode = $Mode; port = $Port } |
    ConvertTo-Json | Set-Content -Path "runlogs\gateway_pid.json" -Encoding UTF8

Start-Sleep -Seconds 1

Write-Host ""
Write-Host "Gateway PID: $($p.Id) (stored in runlogs\gateway_pid.json)"
Write-Host "URL:         http://localhost:$Port/work"
Write-Host "Stats:       http://localhost:$Port/stats"
Write-Host "Metrics:     http://localhost:$Port/metrics"
Write-Host ""
Write-Host "Stop:        .\stop-all.ps1"
