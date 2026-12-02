<#
.SYNOPSIS
    GoWAF 内嵌 OWASP CRS 一键升级脚本。

.DESCRIPTION
    按顺序完成：拉取 crs/v4 依赖 -> go mod tidy -> 全量测试 -> 编译三平台二进制。
    CRS 是编译期内嵌在二进制里的，脚本跑完后仍需替换线上二进制并重启服务。

.PARAMETER Version
    目标版本，如 v4.32.0；缺省 latest 时自动取 Go 模块的最新 tag。

.PARAMETER SkipTest
    跳过 go test ./...（不建议，除非只做依赖变更验证）。

.PARAMETER SkipBuild
    跳过编译，只更新依赖并跑测试。

.EXAMPLE
    .\scripts\upgrade-crs.ps1
    .\scripts\upgrade-crs.ps1 -Version v4.32.0
    .\scripts\upgrade-crs.ps1 -Version v4.32.0 -SkipBuild
#>
[CmdletBinding()]
param(
    [string]$Version = 'latest',

    [switch]$SkipTest,

    [switch]$SkipBuild
)

$ErrorActionPreference = 'Stop'

$Module = 'github.com/corazawaf/coraza-coreruleset/crs/v4'
$Root = Split-Path -Parent $PSScriptRoot

function Write-Step([string]$Message) {
    Write-Host "`n==> $Message" -ForegroundColor Cyan
}

function Write-Ok([string]$Message) {
    Write-Host "    [OK] $Message" -ForegroundColor Green
}

function Invoke-Go {
    param([Parameter(Mandatory = $true)][string[]]$GoArgs)

    & go @GoArgs
    if ($LASTEXITCODE -ne 0) {
        throw "go $($GoArgs -join ' ') 失败（exit $LASTEXITCODE）"
    }
}

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    throw '找不到 go 命令，请先安装 Go 并加入 PATH'
}

if (-not (Test-Path (Join-Path $Root 'go.mod'))) {
    throw "找不到 go.mod：$Root"
}

Push-Location $Root
try {
    Write-Step '读取当前 CRS 版本'
    $currentRaw = & go list -m -f '{{.Version}}' $Module
    if ($LASTEXITCODE -ne 0) {
        throw "读取当前 CRS 版本失败（exit $LASTEXITCODE）"
    }
    $current = ($currentRaw | Select-Object -First 1).Trim()
    Write-Ok "当前版本：$current"

    if ($Version -eq 'latest') {
        Write-Step '查询 Go 模块最新版本'
        $versionsRaw = & go list -m -versions $Module
        if ($LASTEXITCODE -ne 0) {
            throw "查询 CRS 版本列表失败（exit $LASTEXITCODE）"
        }
        $versions = @($versionsRaw -split '\s+' | Where-Object { $_ -match '^v\d+\.\d+\.\d+' })
        if ($versions.Count -lt 2) {
            throw "无法从 go list 结果解析版本号：$versionsRaw"
        }
        $Version = $versions[-1]
    }

    if ($Version -notmatch '^v\d+\.\d+\.\d+') {
        throw "版本号格式不正确：$Version（示例：v4.32.0）"
    }
    Write-Ok "目标版本：$Version"

    Write-Step "更新依赖 $Module@$Version"
    Invoke-Go @('get', "$Module@$Version")
    Write-Ok 'go.mod / go.sum 已更新'

    Write-Step '整理依赖（go mod tidy）'
    Invoke-Go @('mod', 'tidy')
    Write-Ok 'go mod tidy 完成'

    if (-not $SkipTest) {
        Write-Step '全量测试（go test ./...）'
        Invoke-Go @('test', './...')
        Write-Ok '全量测试通过'
    }
    else {
        Write-Host '    [跳过] 全量测试（-SkipTest）' -ForegroundColor Yellow
    }

    if (-not $SkipBuild) {
        Write-Step '编译二进制（windows/amd64 + linux/amd64 + linux/arm64）'

        $ver = $null
        if (Get-Command git -ErrorAction SilentlyContinue) {
            $ver = (& git describe --tags --always --dirty 2>$null | Select-Object -First 1)
            if ($LASTEXITCODE -ne 0) { $ver = $null }
        }
        if ([string]::IsNullOrWhiteSpace($ver)) { $ver = 'dev' }
        $builtAt = (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ')
        $ldflags = "-s -w -X main.version=$ver -X main.buildTime=$builtAt"

        New-Item -ItemType Directory -Path (Join-Path $Root 'bin') -Force | Out-Null

        $oldCgo = $env:CGO_ENABLED
        $oldGoos = $env:GOOS
        $oldGoarch = $env:GOARCH
        try {
            $env:CGO_ENABLED = '0'
            $targets = @(
                @{ GOOS = 'windows'; GOARCH = 'amd64'; Out = 'bin/gowaf.exe' },
                @{ GOOS = 'linux'; GOARCH = 'amd64'; Out = 'bin/gowaf-linux-amd64' },
                @{ GOOS = 'linux'; GOARCH = 'arm64'; Out = 'bin/gowaf-linux-arm64' }
            )
            foreach ($target in $targets) {
                $env:GOOS = $target.GOOS
                $env:GOARCH = $target.GOARCH
                Write-Host "    building $($target.Out)..."
                Invoke-Go @('build', '-trimpath', '-ldflags', $ldflags, '-o', $target.Out, './cmd/gowaf')
                $sizeMb = [math]::Round((Get-Item (Join-Path $Root $target.Out)).Length / 1MB, 1)
                Write-Ok "$($target.Out)  $sizeMb MB"
            }
        }
        finally {
            $env:CGO_ENABLED = $oldCgo
            $env:GOOS = $oldGoos
            $env:GOARCH = $oldGoarch
        }
    }
    else {
        Write-Host '    [跳过] 编译（-SkipBuild）' -ForegroundColor Yellow
    }

    Write-Step '升级完成'
    if ($current -eq $Version) {
        Write-Host "    CRS 已是 $Version，本次仅完成依赖整理 / 测试 / 编译"
    }
    else {
        Write-Host "    CRS 已从 $current 升级到 $Version"
    }
    Write-Host "    Release: https://github.com/coreruleset/coreruleset/releases/tag/$Version"
    Write-Host '    请确认上游 Release 的 Breaking Changes，并在 CHANGELOG.md 记录本次升级。'
    Write-Host '    部署时替换二进制并重启服务；后台「检查更新」只读，不会热更新规则。'
}
finally {
    Pop-Location
}
