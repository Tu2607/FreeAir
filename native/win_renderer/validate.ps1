# Run on a visible Windows desktop beside the private, verified capture files.
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot
$manifest = Get-Content .\SHA256SUMS
foreach ($clip in 'native.h265','1080p.h265','720p.h265') {
    $hash = (Get-FileHash $clip).Hash
    if ($manifest -notcontains "$hash  $clip") { throw "Unverified recording: $clip" }
}
$logs = New-Item -ItemType Directory -Path ("results-" + (Get-Date -Format yyyyMMdd-HHmmss))
Write-Host "Results in $($logs.FullName)"
& .\annexb_splitter_test.exe
if ($LASTEXITCODE) { throw 'Splitter test failed' }
& .\hevc_pool_test.exe
if ($LASTEXITCODE) { throw 'Pool selection test failed' }
foreach ($phase in 'self-test','stress','soak') {
    $prefix = Join-Path $logs.FullName $phase
    $flags = if ($phase -eq 'soak') { '--loop --fullscreen' } else { "--$phase" }
    $limit = if ($phase -eq 'soak') { 1800 } else { 180 }
    Write-Host "Running $phase"
    $p = Start-Process .\renderer_smoke.exe -ArgumentList "native.h265 $flags" -PassThru -WorkingDirectory $PSScriptRoot -RedirectStandardOutput "$prefix.txt" -RedirectStandardError "$prefix-errors.txt"
    $clock = [Diagnostics.Stopwatch]::StartNew()
    try {
        while (!$p.HasExited -and $clock.Elapsed.TotalSeconds -lt $limit) {
            Start-Sleep -Milliseconds 900
            if ($p.HasExited) { break }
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
        if ($phase -eq 'soak' -and $p.HasExited) { throw 'Playback stopped early' }
        if ($phase -ne 'soak' -and !$p.HasExited) { throw "$phase timed out" }
    } finally {
        $p.Refresh()
        if (!$p.HasExited) { [void]$p.CloseMainWindow() }
        if (!$p.WaitForExit(10000)) { throw 'Close the player with Esc before continuing.' }
    }
    if ($p.ExitCode) { throw "$phase failed. See $prefix-errors.txt" }
    $arrays = Select-String -Path "$prefix-errors.txt" -Pattern '^Decoder array'
    if (!$arrays -or ($arrays | Where-Object { $_.Line -notmatch ', 8 surfaces$' })) {
        throw 'Unexpected decoder array'
    }
    if ($phase -eq 'soak') {
        $stats = Get-Content "$prefix.txt"
        if ($stats.Count -lt 1700 -or ($stats | Where-Object { $_ -notmatch 'dropped 0 hw 1 2560x1440' })) {
            throw 'Check soak log for stalls, drops or unexpected output'
        }
    } elseif (!(Select-String -Path "$prefix.txt" -SimpleMatch "PASS $phase")) {
        throw "Missing $phase completion"
    }
    if (Test-Path "$prefix.csv") {
        Import-Csv "$prefix.csv" | Measure-Object CombinedMiB -Average -Maximum | Format-List
    } else { Write-Warning "Missing memory samples for $phase" }
}
Write-Host "Playback checks completed. Return $($logs.FullName) for timing and memory review."
