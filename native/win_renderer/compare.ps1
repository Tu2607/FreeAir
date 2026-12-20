# Run from the extracted experiment directory on a visible Windows desktop.
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot
if ((Get-FileHash .\replay1.h265).Hash -ne 'ac00a251856b4fee241052912ce713c3ea51cedd69351131b59b3780a0d72aed') {
    throw 'Expected the verified one-reference replay1.h265 next to compare.ps1.'
}
$logs = New-Item -ItemType Directory -Path ("results-" + (Get-Date -Format yyyyMMdd-HHmmss))
foreach ($mode in 'baseline','eight') {
    $player = ".\$mode\renderer_smoke.exe"
    $prefix = Join-Path $logs.FullName $mode
    Write-Host "Testing $mode"
    & ".\$mode\annexb_splitter_test.exe"
    if ($LASTEXITCODE) { throw 'Splitter test failed' }
    $test = Start-Process $player -ArgumentList "replay1.h265 --self-test" -Wait -PassThru -WorkingDirectory $PSScriptRoot -RedirectStandardOutput "$prefix-test.txt" -RedirectStandardError "$prefix-test-errors.txt"
    if ($test.ExitCode) { throw "Self-test failed. Check $prefix-test-errors.txt" }
    $p = Start-Process $player -ArgumentList 'replay1.h265 --loop --fullscreen' -PassThru -WorkingDirectory $PSScriptRoot -RedirectStandardOutput "$prefix.txt" -RedirectStandardError "$prefix-array.txt"
    $clock = [Diagnostics.Stopwatch]::StartNew()
    try {
        while ($clock.Elapsed.TotalSeconds -lt 45) {
            Start-Sleep -Milliseconds 900
            if ($p.HasExited) { throw "Playback stopped early. Check $prefix-array.txt" }
            $cpu = Get-CimInstance Win32_PerfFormattedData_PerfProc_Process -Filter "IDProcess=$($p.Id)"
            $gpu = Get-CimInstance Win32_PerfFormattedData_GPUPerformanceCounters_GPUProcessMemory |
                Where-Object Name -like "pid_$($p.Id)_*"
            if (!$cpu -or !$gpu) { continue }
            $dedicated = ($gpu | Measure-Object DedicatedUsage -Sum).Sum
            if (!$dedicated) { continue }
            [pscustomobject]@{
                Seconds = [math]::Round($clock.Elapsed.TotalSeconds,2)
                PrivateBytesResident = $cpu.WorkingSetPrivate
                DedicatedBytes = $dedicated
                CombinedMiB = [math]::Round(($cpu.WorkingSetPrivate + $dedicated) / 1MB,2)
            } | Export-Csv "$prefix.csv" -Append -NoTypeInformation
        }
    } finally {
        $p.Refresh()
        if (!$p.HasExited) { [void]$p.CloseMainWindow() }
        if (!$p.WaitForExit(10000)) { throw 'Close the player with Esc before continuing.' }
    }
    if ($p.ExitCode) { throw "Playback failed. Check $prefix-array.txt" }
    Get-Content "$prefix-array.txt"
    if (Test-Path "$prefix.csv") {
        Import-Csv "$prefix.csv" | Where-Object { [double]$_.Seconds -ge 10 } |
            Measure-Object CombinedMiB -Average -Maximum | Format-List
    } else { Write-Warning 'No memory samples. Check Task Manager manually.' }
}
Write-Host "Results in $($logs.FullName)"
