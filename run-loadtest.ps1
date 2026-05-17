# Запускает один прогон нагрузочного теста.
# Запуск:
#   .\run-loadtest.ps1                                          # 6 rps, 20 сек
#   .\run-loadtest.ps1 -Rps 10 -Duration 60                     # своя нагрузка
#   .\run-loadtest.ps1 -Rps 6 -Duration 30 -Out demo_mm1.csv    # своё имя файла

param(
    [int]$Rps      = 6,
    [int]$Duration = 20,
    [int]$Concurrency = 20,
    [string]$Mix   = "light=50,medium=30,heavy=20",
    [string]$Url   = "http://localhost:8090/work",
    [string]$Out   = ""
)

$ErrorActionPreference = "Stop"

$ROOT = Split-Path -Parent $MyInvocation.MyCommand.Definition
Set-Location $ROOT

if (-not (Test-Path "bin\loadgen.exe")) {
    Write-Host "bin\loadgen.exe not found - building..."
    .\build.ps1
}

New-Item -ItemType Directory -Path "result_loadgen" -Force | Out-Null

if (-not $Out) {
    $Out = "result_loadgen\run_{0:yyyyMMdd_HHmmss}.csv" -f (Get-Date)
} elseif (-not $Out.Contains("\")) {
    $Out = "result_loadgen\$Out"
}

Write-Host "==> running loadtest"
Write-Host "    url:         $Url"
Write-Host "    rps:         $Rps"
Write-Host "    duration:    $Duration sec"
Write-Host "    concurrency: $Concurrency"
Write-Host "    mix:         $Mix"
Write-Host "    output:      $Out"
Write-Host ""

& "bin\loadgen.exe" `
    -url $Url `
    -rps $Rps `
    -duration $Duration `
    -concurrency $Concurrency `
    -mix $Mix `
    -out $Out
