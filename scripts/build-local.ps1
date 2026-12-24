#requires -Version 7.0
# 默认生成 Rust + GPUI 版。-Wails 或原有的 -SkipFrontend 使用旧版构建流程。
[CmdletBinding()]
param(
    [switch]$Wails,
    [switch]$Clean,
    [switch]$SkipFrontend,
    [switch]$NoDeploy,
    [string]$DeployDir,
    [string]$OutputDir = "build\bin",
    [switch]$DryRun
)
$ErrorActionPreference = 'Stop'
if ($Wails -or $SkipFrontend) {
    $null = $PSBoundParameters.Remove('Wails')
    & "$PSScriptRoot\build-wails.ps1" @PSBoundParameters
    return
}

function Copy-MusicPlayer([string]$Source, [string]$Destination) {
    if ($Source -eq $Destination) { return }
    if ($DryRun) { Write-Host "[预览] $Source -> $Destination"; return }
    $directory = Split-Path -Parent $Destination
    New-Item -ItemType Directory -Path $directory -Force | Out-Null
    # 只关闭即将被替换的程序，让它先保存进度。
    foreach ($process in Get-Process -Name '我的音乐盒-GPUI' -ErrorAction SilentlyContinue) {
        if ($process.Path -eq $Destination) {
            if (-not $process.CloseMainWindow() -or -not $process.WaitForExit(5000)) {
                throw "请先关闭正在运行的 $Destination"
            }
        }
    }
    Copy-Item -LiteralPath $Source -Destination $Destination -Force
    Write-Host "已生成 $Destination" -ForegroundColor Green
}

$root = Split-Path -Parent $PSScriptRoot
Push-Location $root
try {
    if (-not $DeployDir) { $DeployDir = $env:app_output_dir }
    if ([string]::IsNullOrWhiteSpace($DeployDir)) { $DeployDir = "D:\app_mgr\my" }
    $name = "我的音乐盒-GPUI.exe"
    $metadata = cargo metadata --locked --format-version 1 --no-deps
    if ($LASTEXITCODE -ne 0) { throw "cargo metadata 失败 (exit=$LASTEXITCODE)" }
    $target = ($metadata | ConvertFrom-Json).target_directory
    if ($Clean -and -not $DryRun) {
        cargo clean -p my-music-gpui --release
        if ($LASTEXITCODE -ne 0) { throw "cargo clean 失败 (exit=$LASTEXITCODE)" }
    }
    Write-Host "cargo build --release --locked"
    if (-not $DryRun) {
        cargo build --release --locked
        if ($LASTEXITCODE -ne 0) { throw "cargo build 失败 (exit=$LASTEXITCODE)" }
    }
    $source = Join-Path $target "release\my-music-gpui.exe"
    $output = [IO.Path]::GetFullPath((Join-Path $OutputDir $name), $root)
    Copy-MusicPlayer $source $output
    if (-not $NoDeploy) {
        Copy-MusicPlayer $output ([IO.Path]::GetFullPath((Join-Path $DeployDir $name), $root))
    }
} finally {
    Pop-Location
}
