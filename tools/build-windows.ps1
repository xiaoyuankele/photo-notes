# Run from the project with PowerShell 7. External tools are needed only to build.
$ErrorActionPreference = 'Stop'
Set-Location -LiteralPath (Split-Path -Parent $PSScriptRoot)
. (Join-Path $PSScriptRoot 'project-env.ps1')
$env:PHOTO_NOTES_HOME = Join-Path $projectTemp ('test-' + [guid]::NewGuid().ToString('N'))
$env:CGO_ENABLED = '0'
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
if (-not (Test-Path -LiteralPath 'frontend/node_modules') -or $args -contains '--clean-deps') {
  npm.cmd --prefix frontend ci --ignore-scripts --no-fund --no-audit
  if ($LASTEXITCODE -ne 0) { throw 'npm ci failed' }
}
npm.cmd --prefix frontend run build
if ($LASTEXITCODE -ne 0) { throw 'Frontend build failed' }
go run -mod=readonly ./tools/windows
if ($LASTEXITCODE -ne 0) { throw 'Windows resource generation failed' }
go test -count=1 -mod=readonly -timeout=90s ./...
if ($LASTEXITCODE -ne 0) { throw 'Go tests failed' }
go vet -mod=readonly ./...
if ($LASTEXITCODE -ne 0) { throw 'Go vet failed' }
New-Item -ItemType Directory -Path release -Force | Out-Null
go build -mod=readonly -tags production -trimpath -ldflags '-H windowsgui -s -w' -o 'release/摄影手记.exe' .
if ($LASTEXITCODE -ne 0) { throw 'Release build failed. Close the running app if necessary.' }
python -X utf8 tools/notices.py --tags production
if ($LASTEXITCODE -ne 0) { throw 'Dependency notices failed' }
python -X utf8 tools/notices.py --tags production --check
if ($LASTEXITCODE -ne 0) { throw 'Dependency notices could not be verified' }
Copy-Item -LiteralPath 'docs/桌面版上手.md' -Destination 'release/使用说明.md' -Force
Compress-Archive -LiteralPath 'release/摄影手记.exe','release/使用说明.md','release/THIRD-PARTY-NOTICES.txt' -DestinationPath 'release/摄影手记-0.4.1-Windows-x64.zip' -Force
Get-ChildItem -LiteralPath release | Select-Object Name,Length
