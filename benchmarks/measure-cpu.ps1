
$logicalCPUs = [Environment]::ProcessorCount
$before = @{}

Get-Process | ForEach-Object {
    if ($null -ne $_.CPU) {
        $before[$_.Id] = $_.CPU
    }
}

$timer = [System.Diagnostics.Stopwatch]::StartNew()

Start-Sleep -Seconds 10

$processes = Get-Process
$timer.Stop()

$elapsed = $timer.Elapsed.TotalSeconds

$processes | ForEach-Object {
    if (
        $before.ContainsKey($_.Id) -and
        $null -ne $_.CPU
    ) {
        $delta = $_.CPU - $before[$_.Id]

        if ($delta -ge 0) {
            [PSCustomObject]@{
                Name = $_.ProcessName
                PID = $_.Id
                CPU_Percent = [math]::Round(
                    ($delta / $elapsed / $logicalCPUs) * 100,
                    2
                )
                RAM_MB = [math]::Round(
                    $_.WorkingSet64 / 1MB,
                    2
                )
            }
        }
    }
} |
    Sort-Object CPU_Percent -Descending |
    Select-Object -First 15 |
    ConvertTo-Csv -NoTypeInformation
