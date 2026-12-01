#requires -Version 5.1
<#
.SYNOPSIS
    本地打包本项目 Wails v3 GUI 应用：wails3 build -> build/bin/<产物名>.exe，并部署到 D:\app_mgr\my

.DESCRIPTION
    用法:
        .\scripts\build-local.ps1                   # 标准打包 + 部署
        .\scripts\build-local.ps1 -Clean            # 清理输出目录和 frontend/dist
        .\scripts\build-local.ps1 -SkipFrontend     # 复用 frontend/dist，只重编 Go 资源与二进制
        .\scripts\build-local.ps1 -NoDeploy         # 只打包不部署
        .\scripts\build-local.ps1 -DeployDir D:\xxx # 自定义部署目录（默认 $env:app_output_dir，兜底 D:\app_mgr\my）
        .\scripts\build-local.ps1 -OutputDir dist   # 自定义输出目录（默认 build\bin）
        .\scripts\build-local.ps1 -DryRun           # 只预览不执行

    前置:
        go / wails3 CLI（v3.x）
        前端: node / npm（-SkipFrontend 时跳过前端构建）

    输出:
        build/bin/<wails.json#outputfilename>.exe   <- 打包产物（由 bin/<Taskfile#APP_NAME>.exe 重命名而来）
        D:\app_mgr\my\<同名>.exe                    <- 部署副本（拷贝前自动停止同名进程）

    说明:
        - Wails v3 的 `wails3 build` 会依次执行 generate bindings -> 前端构建 -> syso 资源 -> go build
        - 产物名优先取 wails.json#outputfilename，缺省取 Taskfile.yml#APP_NAME
        - 默认 DeployDir = D:\app_mgr\my；如需改为其他目录，调用时传 -DeployDir
    部署目录（app_output_dir）:
        取值优先级：-DeployDir 参数 > 环境变量 app_output_dir > 内置兜底 D:\app_mgr\my
        查看当前值：$env:app_output_dir
        修改：[Environment]::SetEnvironmentVariable('app_output_dir', 'D:\app_mgr\my', 'User')
#>

[CmdletBinding()]
param(
    [switch]$Clean,
    [switch]$SkipFrontend,
    [switch]$NoDeploy,
    [string]$DeployDir,       # 部署目录；留空则取环境变量 app_output_dir，兜底 D:\app_mgr\my
    [string]$OutputDir = "build\bin",
    [switch]$DryRun
)

$ErrorActionPreference = 'Stop'

# --- resolve deploy dir ------------------------------------------------------
# 部署目录取值优先级：-DeployDir 参数 > 环境变量 app_output_dir > 内置兜底目录
$FallbackDeployDir = "D:\app_mgr\my"
$envDeployDir = [Environment]::GetEnvironmentVariable('app_output_dir')
$envDeployDir = if ($null -ne $envDeployDir) { $envDeployDir.Trim() } else { '' }

if ($DeployDir) {
    $DeployDirSource = '-DeployDir 参数'
} elseif ($envDeployDir) {
    $DeployDir = $envDeployDir
    $DeployDirSource = '环境变量 app_output_dir'
} else {
    $DeployDir = $FallbackDeployDir
    $DeployDirSource = '脚本内置默认值'
}

# 去掉结尾多余的分隔符，避免拼出 "D:\app_mgr\my\\app.exe"；盘符根目录保留
$DeployDir = $DeployDir.Trim().TrimEnd('\', '/')
if ($DeployDir -match '^[A-Za-z]:$') { $DeployDir += '\' }

function Write-Step($t) { Write-Host "`n==> $t" -ForegroundColor Cyan }
function Write-Ok($t)   { Write-Host $t -ForegroundColor Green }
function Write-Warn($t) { Write-Host $t -ForegroundColor Yellow }

function Require-Command($cmd) {
    if (-not (Get-Command $cmd -ErrorAction SilentlyContinue)) {
        throw "未找到命令: $cmd，请先安装并加入 PATH"
    }
}

# 停止指定进程（不带 .exe 后缀），用于解锁目标 EXE
function Stop-ExeProcess([string]$name) {
    $procs = Get-Process -Name $name -ErrorAction SilentlyContinue
    if ($procs) {
        Write-Host "  停止进程: $name (PID: $(($procs.Id) -join ', '))" -ForegroundColor Yellow
        if ($DryRun) {
            Write-Host "  (DRYRUN) Stop-Process: $name"
        } else {
            $procs | Stop-Process -Force -ErrorAction SilentlyContinue
            Start-Sleep -Milliseconds 500
        }
    }
}

$root = Split-Path $PSScriptRoot -Parent

if ($Clean -and $SkipFrontend) {
    throw '-Clean 会删除 frontend/dist，不能与 -SkipFrontend 同时使用'
}

# --- 读取产物名 --------------------------------------------------------------
# v3 的 wails3 build 产出 bin/<Taskfile#APP_NAME>.exe；对外仍沿用 wails.json#outputfilename。
$taskfilePath = Join-Path $root 'Taskfile.yml'
if (-not (Test-Path -LiteralPath $taskfilePath)) { throw "未找到 Taskfile.yml: $taskfilePath" }
$appName = $null
$m = Select-String -LiteralPath $taskfilePath -Pattern '^\s*APP_NAME:\s*"([^"]+)"' | Select-Object -First 1
if ($m) { $appName = $m.Matches[0].Groups[1].Value }
if ([string]::IsNullOrWhiteSpace($appName)) { throw 'Taskfile.yml 缺少 APP_NAME 变量' }

$exeName = "$appName.exe"
$wailsJsonPath = Join-Path $root 'wails.json'
if (Test-Path -LiteralPath $wailsJsonPath) {
    $wailsJson = Get-Content -LiteralPath $wailsJsonPath -Encoding UTF8 -Raw | ConvertFrom-Json
    if ($wailsJson.outputfilename) { $exeName = "$($wailsJson.outputfilename).exe" }
}
Write-Host "构建名（Taskfile#APP_NAME）: $appName"
Write-Host "产物名（wails.json#outputfilename）: $exeName"

# --- preflight ---------------------------------------------------------------
Write-Step "检查构建环境"
$knownToolDirs = @(
    "E:\application\golang\go\bin",      # go 备选安装位
    "E:\application\nodejs",             # node / npm 备选安装位
    "$env:USERPROFILE\go\bin",           # wails3（go install 默认 GOBIN）
    "$env:ProgramFiles\nodejs",          # node 标准安装位
    "$env:LOCALAPPDATA\Programs\Go\bin"  # go 标准安装位
) | Where-Object { $_ -and (Test-Path -LiteralPath $_) }

$pathEntries = @($env:Path -split ';' | Where-Object { $_ } | ForEach-Object { $_.TrimEnd('\') })
$added = @()
foreach ($d in $knownToolDirs) {
    $norm = $d.TrimEnd('\')
    if ($pathEntries -notcontains $norm) {
        $env:Path = "$d;$env:Path"
        $added += $d
    }
}
if ($added.Count -gt 0) {
    Write-Warn "已自动追加 PATH: $($added -join '; ')"
}

Require-Command go
Require-Command wails3
Write-Host "  $(& go version)"
# wails3 version 把版本号打到 stderr，PS5.1 下 2>&1 会抛 NativeCommandError，用 cmd 包一层吞掉
Write-Host "  wails3 $(cmd /c 'wails3 version 2>nul')"

if (-not $SkipFrontend) {
    foreach ($c in @('node', 'npm')) {
        $cmd = Get-Command $c -ErrorAction SilentlyContinue
        if ($cmd) {
            Write-Host "  $c $((& $c --version 2>$null))  ($($cmd.Source))"
        } else {
            Write-Warn "  未找到 $c，前端构建会失败"
        }
    }
}

# --- output dir --------------------------------------------------------------
$binDir = if ([System.IO.Path]::IsPathRooted($OutputDir)) { $OutputDir } else { Join-Path $root $OutputDir }
if ($Clean) {
    foreach ($p in @($binDir, (Join-Path $root "frontend\dist"))) {
        if (Test-Path -LiteralPath $p) {
            Write-Step "清理: $p"
            if (-not $DryRun) { Remove-Item -LiteralPath $p -Recurse -Force }
        }
    }
}
if (-not (Test-Path -LiteralPath $binDir)) {
    if ($DryRun) {
        Write-Host "  (DRYRUN) 创建目录: $binDir"
    } else {
        New-Item -ItemType Directory -Path $binDir -Force | Out-Null
    }
}
Write-Host "输出目录: $binDir"

# --- build -------------------------------------------------------------------
Push-Location $root
try {
    if ($SkipFrontend) {
        # v3 没有 wails build -s；复用已构建的 frontend/dist，只做 syso 资源 + go build
        $distIndex = Join-Path $root 'frontend\dist\index.html'
        if (-not (Test-Path -LiteralPath $distIndex)) {
            throw "frontend/dist 不存在或为空，请去掉 -SkipFrontend 重新构建"
        }
        Write-Step "生成 Windows 资源并编译（复用 frontend/dist）"
        if ($DryRun) {
            Write-Host "  (DRYRUN) wails3 generate syso -arch amd64 ..."
            Write-Host "  (DRYRUN) go build -tags production ... -o bin\$appName.exe ."
        } else {
            & wails3 generate syso -arch amd64 -icon build\windows\icon.ico -manifest build\windows\wails.exe.manifest -info build\windows\info.json -out wails_windows_amd64.syso
            if ($LASTEXITCODE -ne 0) { throw "wails3 generate syso 失败 (exit=$LASTEXITCODE)" }
            & go build -tags production -trimpath -buildvcs=false -ldflags "-w -s -H windowsgui" -o "bin\$appName.exe" .
            if ($LASTEXITCODE -ne 0) { throw "go build 失败 (exit=$LASTEXITCODE)" }
        }
    } else {
        Write-Step "wails3 build"
        if ($DryRun) {
            Write-Host "  (DRYRUN) 在 $root 执行: wails3 build"
        } else {
            & wails3 build
            if ($LASTEXITCODE -ne 0) { throw "wails3 build 失败 (exit=$LASTEXITCODE)" }
        }
    }
} finally {
    Remove-Item -Force -ErrorAction SilentlyContinue (Join-Path $root 'wails_windows_amd64.syso')
    Pop-Location
}

# --- 归档到输出目录 ----------------------------------------------------------
$src = Join-Path $root "bin\$appName.exe"
$exe = Join-Path $binDir $exeName
if (-not $DryRun -and -not (Test-Path -LiteralPath $src)) {
    throw "未找到预期产物: $src"
}
if ($DryRun) {
    Write-Host "  (DRYRUN) 复制 $src -> $exe"
} else {
    $srcFull = [System.IO.Path]::GetFullPath($src)
    $exeFull = [System.IO.Path]::GetFullPath($exe)
    if (-not [string]::Equals($srcFull, $exeFull, [System.StringComparison]::OrdinalIgnoreCase)) {
        Copy-Item -LiteralPath $src -Destination $exe -Force
    }
    Write-Ok "  ✓ 已生成: $exe"
}

# --- deploy ------------------------------------------------------------------
if ($NoDeploy) {
    Write-Warn "已跳过部署 (-NoDeploy)"
} else {
    Write-Step "部署: $DeployDir  (来源: $DeployDirSource)"
    if (-not (Test-Path -LiteralPath $DeployDir)) {
        if ($DryRun) {
            Write-Host "  (DRYRUN) 创建目录: $DeployDir"
        } else {
            New-Item -ItemType Directory -Path $DeployDir -Force | Out-Null
        }
    }

    $baseName = [System.IO.Path]::GetFileNameWithoutExtension($exeName)
    Stop-ExeProcess $baseName

    if ($DryRun) {
        Write-Host "  (DRYRUN) Copy-Item $exe -> $(Join-Path $DeployDir $exeName)"
    } else {
        Copy-Item -LiteralPath $exe -Destination (Join-Path $DeployDir $exeName) -Force
        Write-Ok "  ✓ 已部署: $(Join-Path $DeployDir $exeName)"
    }
}

# --- summary -----------------------------------------------------------------
Write-Step "打包完成"
if (Test-Path -LiteralPath $binDir) {
    Get-ChildItem -LiteralPath $binDir -File | Sort-Object Name |
        Select-Object Name, @{n='Size(MB)';e={[math]::Round($_.Length/1MB,2)}} |
        Format-Table -AutoSize | Out-String | Write-Host
}
Write-Host "本地产物: $exe" -ForegroundColor Green
if (-not $NoDeploy -and $DeployDir) {
    Write-Host "部署位置: $(Join-Path $DeployDir $exeName)" -ForegroundColor Green
}
