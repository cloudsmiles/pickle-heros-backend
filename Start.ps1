param([string]$Listen = '127.0.0.1:7777')
$ErrorActionPreference = 'Stop'
Push-Location -LiteralPath $PSScriptRoot
try {
    go run . -listen $Listen
    if ($LASTEXITCODE -ne 0) { throw "Go relay stopped with code $LASTEXITCODE" }
}
finally { Pop-Location }
