$ErrorActionPreference = 'Stop'
$go = (Get-Command go -ErrorAction SilentlyContinue)?.Source
if (-not $go -and (Test-Path (Join-Path $HOME '.claude/tools/go/bin/go.exe'))) { $go = Join-Path $HOME '.claude/tools/go/bin/go.exe' }
if (-not $go) { [Console]::Error.WriteLine('mayor.ps1: Go is missing; put go on PATH or install it under ~/.claude/tools/go'); exit 1 }

$temp = Join-Path ([IO.Path]::GetTempPath()) "jmayor-$([guid]::NewGuid())"
New-Item -ItemType Directory $temp | Out-Null
$exe = Join-Path $temp 'jmayor.exe'
try {
    & $go build -C (Join-Path $PSScriptRoot 'jplan') -ldflags '-s -w' -o $exe .
    if ($LASTEXITCODE -eq 0) { & $exe setup @args }
    $code = $LASTEXITCODE
} finally {
    Remove-Item $temp -Recurse -Force -ErrorAction SilentlyContinue
}
exit $code
