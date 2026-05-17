# Останавливает все запущенные через start-backends.ps1 / start-gateway.ps1 процессы.
# Запуск: .\stop-all.ps1

$ErrorActionPreference = "SilentlyContinue"

$ROOT = Split-Path -Parent $MyInvocation.MyCommand.Definition
Set-Location $ROOT

function Stop-PidsFromJson($path) {
    if (-not (Test-Path $path)) { return }
    $data = Get-Content $path -Raw | ConvertFrom-Json
    $data.PSObject.Properties | ForEach-Object {
        $name   = $_.Name
        $value  = $_.Value
        # PID может лежать как сам ключ-PID (start-backends), так и в поле "pid" (start-gateway).
        # Игнорируем нечисловые поля (mode/port и т.п.).
        if ($value -isnot [int] -and $value -isnot [long]) { return }
        $p = Get-Process -Id $value -ErrorAction SilentlyContinue
        if ($p) {
            Write-Host ("==> stopping {0} (pid={1})" -f $name, $value)
            Stop-Process -Id $value -Force
        }
    }
    Remove-Item $path -Force -ErrorAction SilentlyContinue
}

Stop-PidsFromJson "runlogs\backend_pids.json"
Stop-PidsFromJson "runlogs\gateway_pid.json"

# На всякий случай добиваем оставшиеся процессы по имени.
foreach ($name in @("backend","gateway","loadgen")) {
    Get-Process -Name $name -ErrorAction SilentlyContinue | ForEach-Object {
        Write-Host ("==> stopping leftover {0} (pid={1})" -f $name, $_.Id)
        Stop-Process -Id $_.Id -Force
    }
}

Write-Host ""
Write-Host "All stopped."
