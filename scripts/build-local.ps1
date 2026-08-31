#requires -Version 5.1
<#
.SYNOPSIS
    本地打包 我的音乐盒 Wails 应用，输出到 build/bin/ 并可选部署到指定目录。

.DESCRIPTION
    用法:
        .\scripts\build-local.ps1                       # 默认构建，输出到 build/bin/ 并部署
        .\scripts\build-local.ps1 -Clean                # 构建前清理 build/bin/
        .\scripts\build-local.ps1 -OutputDir dist       # 自定义构建输出目录
        .\scripts\build-local.ps1 -DeployDir E:\xxx     # 自定义部署目录（默认 E:\application\我的工具箱）
        .\scripts\build-local.ps1 -NoDeploy             # 只构建不部署
        .\scripts\build-local.ps1 -DryRun               # 只预览不执行

    产出:
        build/bin/我的音乐盒.exe                  <- Wails 桌面应用

    说明:
        - 通过 `wails build` 调用，前端先由 npm run build 打包，
          然后嵌入到 Go 二进制中。
        - 构建完成后默认会把 我的音乐盒.exe 复制到部署目录；
          复制前会先停止同名进程（避免文件占用）。
        - 如未安装 wails CLI，先执行: go install github.com/wailsapp/wails/v2/cmd/wails@v2.15.0
#>

[CmdletBinding()]
param(
    [switch]$Clean,
    [string]$OutputDir = "build\bin",
    [string]$DeployDir = "E:\application\我的工具箱",
    [switch]$NoDeploy,
    [switch]$DryRun
)

$ErrorActionPreference = 'Stop'

function Write-Step($t) { Write-Host "`n==> $t" -ForegroundColor Cyan }
function Write-Ok($t)   { Write-Host $t -ForegroundColor Green }
function Write-Warn($t) { Write-Host $t -ForegroundColor Yellow }

function Require-Command($cmd) {
    $ok = Get-Command $cmd -ErrorAction SilentlyContinue
    if (-not $ok) { throw "未找到命令: $cmd，请先安装并加入 PATH" }
}

# 停止指定名称（不带 .exe 后缀）的进程，不存在时静默跳过
function Stop-ExeProcess([string]$name) {
    $procs = Get-Process -Name $name -ErrorAction SilentlyContinue
    if ($procs) {
        Write-Host "  停止进程: $name (PID: $(($procs.Id) -join ', '))" -ForegroundColor Yellow
        $procs | Stop-Process -Force -ErrorAction SilentlyContinue
        Start-Sleep -Milliseconds 500
    }
}

$root     = Split-Path $PSScriptRoot -Parent
$binDir   = if ([System.IO.Path]::IsPathRooted($OutputDir)) { $OutputDir } else { Join-Path $root $OutputDir }
$exeName  = "我的音乐盒.exe"

# --- preflight ---------------------------------------------------------------
Write-Step "检查构建依赖"
Require-Command go
Require-Command wails
Require-Command npm
$goVer = (& go version).Trim()
$wailsVer = (& wails version).Trim()
Write-Host "  $goVer"
Write-Host "  $wailsVer"

# --- output dir --------------------------------------------------------------
if ($Clean -and (Test-Path $binDir)) {
    Write-Step "清理输出目录"
    Remove-Item -LiteralPath $binDir -Recurse -Force
}
if (-not (Test-Path $binDir)) {
    New-Item -ItemType Directory -Path $binDir -Force | Out-Null
}
Write-Host "输出目录: $binDir"

# --- build -------------------------------------------------------------------
Write-Step "构建 Wails 应用 (windows/amd64)"
if ($DryRun) {
    Write-Host "  (DRYRUN) wails build -platform windows/amd64 -trimpath -clean"
} else {
    Push-Location $root
    try {
        & wails build -platform windows/amd64 -trimpath -clean
        if ($LASTEXITCODE -ne 0) { throw "wails build 失败" }
    } finally {
        Pop-Location
    }
}

$out = Join-Path $binDir $exeName
if (-not $DryRun -and -not (Test-Path -LiteralPath $out)) {
    throw "构建完成但未找到产物: $out"
}
if (-not $DryRun) { Write-Ok "  ✓ 已生成: $out" }

# --- deploy ------------------------------------------------------------------
if ($NoDeploy) {
    Write-Warn "已跳过部署 (-NoDeploy)"
} elseif ($DeployDir) {
    Write-Step "部署到: $DeployDir"
    if (-not (Test-Path -LiteralPath $DeployDir)) {
        New-Item -ItemType Directory -Path $DeployDir -Force | Out-Null
    }
    $dst = Join-Path $DeployDir $exeName
    if ($DryRun) {
        Write-Host "  (DRYRUN) copy: $out -> $dst"
    } else {
        Stop-ExeProcess "我的音乐盒"
        Copy-Item -LiteralPath $out -Destination $dst -Force
        Write-Ok "  ✓ 已部署: $dst"
    }
}

# --- summary -----------------------------------------------------------------
Write-Step "构建完成"
if (Test-Path $binDir) {
    Get-ChildItem -LiteralPath $binDir -File | Sort-Object Name |
        Select-Object Name, @{n='Size(MB)';e={[math]::Round($_.Length/1MB,2)}} |
        Format-Table -AutoSize | Out-String | Write-Host
}

Write-Host "最终输出目录: $binDir" -ForegroundColor Green
