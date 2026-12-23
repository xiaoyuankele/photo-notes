# Dot-source in a project terminal. No registry or user-level settings are changed.
$projectRoot = Split-Path -Parent $PSScriptRoot
$projectCache = Join-Path $projectRoot 'build/.cache'
$projectTemp = Join-Path $projectRoot 'build/.tmp'
$env:TEMP = $env:TMP = $env:TMPDIR = $env:GOTMPDIR = $projectTemp
$env:GOCACHE = Join-Path $projectCache 'go'
$env:npm_config_cache = Join-Path $projectCache 'npm'
$env:PYTHONDONTWRITEBYTECODE = '1'
$env:PIP_CACHE_DIR = Join-Path $projectCache 'pip'
$env:UV_CACHE_DIR = Join-Path $projectCache 'uv'
foreach ($directory in @($projectTemp, $env:GOCACHE, $env:npm_config_cache)) {
    [System.IO.Directory]::CreateDirectory($directory) | Out-Null
}
