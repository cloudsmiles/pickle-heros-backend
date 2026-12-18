param(
    [string]$MonoRoot = 'D:\PickleHeroesMobile\Toolchain\Editor\Data\MonoBleedingEdge',
    [string]$ClientSource = "$PSScriptRoot\..\Mobile\Project\Assets\PickleHeroes\RelayClient.cs",
    [switch]$Heartbeat
)
$ErrorActionPreference = 'Stop'
Push-Location -LiteralPath $PSScriptRoot
$helper = $null
$probe = Join-Path ([IO.Path]::GetTempPath()) ("PickleRelay-" + [Guid]::NewGuid().ToString('N') + ".exe")
try {
    $mono = Join-Path $MonoRoot 'bin\mono.exe'
    $compiler = Join-Path $MonoRoot 'lib\mono\4.5\csc.exe'
    $client = (Resolve-Path -LiteralPath $ClientSource).Path
    $out = Join-Path $PSScriptRoot '.local'
    [IO.Directory]::CreateDirectory($out) | Out-Null
    & $mono $compiler /nologo /langversion:7.3 /r:System.Web.Extensions.dll /out:.local/RelayProbe.exe $client interop/RelayProbe.cs
    if ($LASTEXITCODE -ne 0) { throw 'Client compilation failed' }
    go build -o .local/probe-relay.exe .
    if ($LASTEXITCODE -ne 0) { throw 'Go compilation failed' }
    $log = Join-Path $out 'probe-relay.log'
    $helper = Start-Process -FilePath (Join-Path $out 'probe-relay.exe') -WindowStyle Hidden -PassThru -ArgumentList '-listen 127.0.0.1:0' -RedirectStandardError $log
    $port = $null
    for ($i=0; $i -lt 100 -and !$helper.HasExited; $i++) {
        $line = Get-Content -LiteralPath $log -TotalCount 1 -ErrorAction SilentlyContinue
        if ($line -match '127\.0\.0\.1:(\d+)$') { $port = $Matches[1]; break }
        Start-Sleep -Milliseconds 50
    }
    if (!$port) { throw "No local listener. Check $log" }
    # Unity's bundled Windows Mono may reject a non-ASCII assembly path.
    Copy-Item -LiteralPath (Join-Path $out 'RelayProbe.exe') -Destination $probe
    $params = @($probe, $port)
    if ($Heartbeat) { $params += '--heartbeat' }
    & $mono @params
    if ($LASTEXITCODE -ne 0) { throw 'Client probe failed' }
}
finally {
    if ($helper -and !$helper.HasExited) {
        Stop-Process -Id $helper.Id -ErrorAction SilentlyContinue
        $helper.WaitForExit()
    }
    Remove-Item -LiteralPath $probe -ErrorAction SilentlyContinue
    Pop-Location
}
