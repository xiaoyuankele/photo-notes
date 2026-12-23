#requires -Version 7.0
# Install the pinned upstream Windows x64 portable build. Does not start PhotoCraft.
[CmdletBinding()]
param([string]$Archive)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'project-env.ps1')
if (-not $IsWindows -or [Runtime.InteropServices.RuntimeInformation]::OSArchitecture -ne 'X64') {
    throw '此脚本只适用于 Windows x64。'
}

$version = '0.24.6'
$name = "photocraft-$version-windows-x64-portable.zip"
$source = "https://github.com/storytold/photocraft/releases/download/v$version/$name"
# Pinned against both the GitHub asset digest and v0.24.6/SHA256SUMS.txt.
$sha256 = '1ea07afe59fc0e750f3d6bc529fce1834fe36f7985e214e160e84cbe6300b5eb'
# Check an existing installation against the same signed binaries, without redownloading.
$binaryHashes = @{
    'photocraft.exe' = '677b6d07ea683637ebbde76a8f05372c5915aeb2ea89d27c76533de640844003'
    'photocraft-cli.exe' = 'd8f8418cd896618dda44d313d6ab6deaf95a17c90aaedcbfacebf10b586f5849'
}
$cache = Join-Path $projectCache 'photocraft'
$parent = Join-Path $projectRoot 'private/editors'
$destination = Join-Path $parent 'photocraft'

function Assert-PhotoCraftDirectory([string]$Path) {
    $entry = Get-Item -LiteralPath $Path -Force
    if (-not $entry.PSIsContainer -or ($entry.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        throw "目录无效或指向其他位置 $Path"
    }
}

function Assert-PhotoCraftBundle([string]$Path) {
    foreach ($file in 'photocraft.exe','photocraft-cli.exe','portable.txt','NOTICE','ATTRIBUTION.md','LICENSE-MIT','LICENSE-APACHE') {
        $target = Join-Path $Path $file
        if (-not (Test-Path -LiteralPath $target -PathType Leaf)) {
            throw "缺少 PhotoCraft 组件，未覆盖已有目录。请检查 $target"
        }
        $entry = Get-Item -LiteralPath $target -Force
        if ($entry.PSIsContainer -or ($entry.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw "文件无效 $target"
        }
        if ($entry.Extension -eq '.exe') {
            if ((Get-FileHash -LiteralPath $target -Algorithm SHA256).Hash -ne $binaryHashes[$file]) {
                throw "现有文件与 PhotoCraft $version 不符，未覆盖任何程序或数据。请检查 $target"
            }
            $signature = Get-AuthenticodeSignature -LiteralPath $target
            if ($signature.Status -ne 'Valid') {
                throw "签名验证失败 $file ($($signature.Status))"
            }
            Write-Host "$file  $($signature.SignerCertificate.Subject)"
        }
    }
}

foreach ($component in 'private','private/editors') {
    $directory = Join-Path $projectRoot $component
    [void][IO.Directory]::CreateDirectory($directory)
    Assert-PhotoCraftDirectory $directory
}
if (Test-Path -LiteralPath $destination) {
    Assert-PhotoCraftDirectory $destination
    Assert-PhotoCraftBundle $destination
    Write-Host "PhotoCraft 已存在，保留当前程序和数据 $destination"
    return
}
if (-not $Archive) {
    [void][IO.Directory]::CreateDirectory($cache)
    Assert-PhotoCraftDirectory $cache
    $Archive = Join-Path $cache $name
    if (-not (Test-Path -LiteralPath $Archive)) {
        $download = Join-Path $cache ([guid]::NewGuid().ToString('N') + '.part')
        try {
            Write-Host "下载官方便携包 $source"
            $ProgressPreference = 'SilentlyContinue'
            Invoke-WebRequest -Uri $source -OutFile $download -MaximumRetryCount 2
            if ((Get-FileHash -Algorithm SHA256 -LiteralPath $download).Hash -ne $sha256) {
                throw '下载包与官方 SHA-256 不符，已停止安装。'
            }
            [IO.File]::Move($download, $Archive)
        } finally {
            if (Test-Path -LiteralPath $download) { Remove-Item -LiteralPath $download }
        }
    }
}
$Archive = (Resolve-Path -LiteralPath $Archive).Path
$stream = [IO.File]::OpenRead($Archive)
$stage = Join-Path $projectTemp ('photocraft-' + [guid]::NewGuid().ToString('N'))
try {
    if ((Get-FileHash -InputStream $stream -Algorithm SHA256).Hash -ne $sha256) {
        throw "文件与官方 SHA-256 不符，请检查压缩包 $Archive"
    }
    $stream.Position = 0
    $bundle = [IO.Compression.ZipArchive]::new($stream, [IO.Compression.ZipArchiveMode]::Read)
    try {
        # All upstream binaries, notices and font licences are regular files at the archive root.
        foreach ($file in $bundle.Entries) {
            if ($file.FullName -notmatch '^[A-Za-z0-9][A-Za-z0-9._-]*$') {
                throw "异常的压缩包文件名 $($file.FullName)"
            }
        }
        Assert-PhotoCraftDirectory $projectTemp
        [void][IO.Directory]::CreateDirectory($stage)
        foreach ($file in $bundle.Entries) {
            [IO.Compression.ZipFileExtensions]::ExtractToFile($file, (Join-Path $stage $file.Name), $false)
        }
    } finally {
        $bundle.Dispose()
    }
    Assert-PhotoCraftBundle $stage
    [IO.Directory]::Move($stage, $destination)
    Write-Host "PhotoCraft $version 已安装 $destination"
} finally {
    $stream.Dispose()
    if (Test-Path -LiteralPath $stage) {
        # This staging folder is flat and private to this invocation.
        Assert-PhotoCraftDirectory $stage
        foreach ($entry in (Get-ChildItem -LiteralPath $stage -File)) {
            Remove-Item -LiteralPath $entry.FullName
        }
        Remove-Item -LiteralPath $stage
    }
}
