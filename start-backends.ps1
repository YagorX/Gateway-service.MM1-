# Запускает три backend в фоне с тремя разными профилями.
# Логи каждого пишутся в runlogs\backend{1,2,3}.{out,err}.log.
# Запуск: .\start-backends.ps1

$ErrorActionPreference = "Stop"

$ROOT = Split-Path -Parent $MyInvocation.MyCommand.Definition
Set-Location $ROOT

if (-not (Test-Path "bin\backend.exe")) {
    Write-Host "bin\backend.exe not found - building..."
    .\build.ps1
}

New-Item -ItemType Directory -Path "runlogs" -Force | Out-Null

function Start-Backend($name, $profile, $port) {
    Write-Host ("==> starting {0} (profile={1}, port={2})" -f $name, $profile, $port)
    $p = Start-Process -FilePath "bin\backend.exe" `
                       -ArgumentList "-name",$name,"-profile",$profile,"-port",$port `
                       -RedirectStandardOutput "runlogs\$name.out.log" `
                       -RedirectStandardError  "runlogs\$name.err.log" `
                       -WindowStyle Hidden `
                       -PassThru
    return $p.Id
}

$pid1 = Start-Backend "backend1" "fast-sensitive" 8081
$pid2 = Start-Backend "backend2" "balanced"       8082
$pid3 = Start-Backend "backend3" "stable"         8083

@{ backend1 = $pid1; backend2 = $pid2; backend3 = $pid3 } |
    ConvertTo-Json | Set-Content -Path "runlogs\backend_pids.json" -Encoding UTF8

Start-Sleep -Seconds 1

Write-Host ""
Write-Host "PIDs: backend1=$pid1  backend2=$pid2  backend3=$pid3"
Write-Host "Stored in runlogs\backend_pids.json"
Write-Host ""
Write-Host "Verify:"
Write-Host "  curl http://localhost:8081/stats"
Write-Host "  curl http://localhost:8082/stats"
Write-Host "  curl http://localhost:8083/stats"
Write-Host ""
Write-Host "Stop:  .\stop-all.ps1"
