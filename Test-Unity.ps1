param(
    [Parameter(Mandatory)][string]$ProjectPath,
    [string]$UnityEditor = 'D:\PickleHeroesMobile\Toolchain\Editor\Unity.exe'
)
$ErrorActionPreference = 'Stop'
$project = (Resolve-Path -LiteralPath $ProjectPath).Path
$editor = (Resolve-Path -LiteralPath $UnityEditor).Path
if (!(Test-Path -LiteralPath (Join-Path $project 'Assets/PickleHeroes/RelaySnapshotChecks.cs'))) {
    throw 'The test project is missing RelaySnapshotChecks.cs'
}
if (Test-Path -LiteralPath (Join-Path $project 'Temp/UnityLockfile')) {
    throw 'Choose a closed Unity project or a separate testing copy'
}

Push-Location -LiteralPath $PSScriptRoot
$helper = $null
try {
    $out = Join-Path $PSScriptRoot '.local'
    [IO.Directory]::CreateDirectory($out) | Out-Null
    go build -o .local/editor-relay.exe .
    if ($LASTEXITCODE -ne 0) { throw 'Go compilation failed' }
    $tcpLog = Join-Path $out 'editor-relay.log'
    $log = Join-Path $out 'editor-tests.log'
    $helper = Start-Process -FilePath (Join-Path $out 'editor-relay.exe') -WindowStyle Hidden -PassThru -ArgumentList '-listen 127.0.0.1:0' -RedirectStandardError $tcpLog
    $port = $null
    for ($i=0; $i -lt 100 -and !$helper.HasExited; $i++) {
        $line = Get-Content -LiteralPath $tcpLog -TotalCount 1 -ErrorAction SilentlyContinue
        if ($line -match '127\.0\.0\.1:(\d+)$') { $port = $Matches[1]; break }
        Start-Sleep -Milliseconds 50
    }
    if (!$port) { throw "No local listener. Check $tcpLog" }

    # Run the editor test method only. There is no game build or export step.
    $arguments = "-batchmode -nographics -projectPath `"$project`" -executeMethod Pickle.RelaySnapshotChecks.Network -relayPort $port -logFile `"$log`" -quit"
    $run = Start-Process -FilePath $editor -WindowStyle Hidden -PassThru -ArgumentList $arguments
    $run.WaitForExit()
    $passes = @(Get-Content -Encoding utf8 -LiteralPath $log | Select-String '^RELAY (GUARD|SNAPSHOT|SOCKET) PASS' | ForEach-Object Line)
    $passes
    if ($run.ExitCode -ne 0 -or $passes.Count -lt 4) {
        Get-Content -Encoding utf8 -LiteralPath $log | Select-String 'error CS|Exception:|^InvalidOperation' | Select-Object -Last 10
        throw "Editor tests failed. Check $log"
    }
}
finally {
    if ($helper -and !$helper.HasExited) {
        Stop-Process -Id $helper.Id -ErrorAction SilentlyContinue
        $helper.WaitForExit()
    }
    Pop-Location
}
