# YoFut Standards 安装脚本（Windows PowerShell 5.1 兼容版）：
# 从 GitHub Releases 校验并安装 yofut，可选配置用户 PATH。
# 本脚本以 UTF-8 BOM 保存以兼容 Windows PowerShell 5.1，请下载后通过文件执行
# （-File 或 .\install-pwsh5.ps1）；PowerShell 7+ 请使用默认脚本 install.ps1。
[CmdletBinding()]
param(
    [string]$Version = $env:YOFUT_VERSION,
    [string]$InstallDir = $env:YOFUT_INSTALL_DIR,
    [switch]$NoModifyPath,
    [switch]$Force,
    [Alias('h')]
    [switch]$Help
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$RepoUrl = if ($env:YOFUT_RELEASE_BASE) { $env:YOFUT_RELEASE_BASE } else { 'https://github.com/YoFut/Standards' }
$ApiUrl = if ($env:YOFUT_API_BASE) { $env:YOFUT_API_BASE } else { 'https://api.github.com/repos/YoFut/Standards' }

function Fail {
    param([string]$Message)
    [Console]::Error.WriteLine("错误: $Message")
    exit 2
}

function Show-Usage {
    @'
用法: install-pwsh5.ps1 [[-Version] <版本>] [[-InstallDir] <目录>] [-NoModifyPath] [-Force]

从 YoFut Standards GitHub Releases 下载并安装 yofut（Windows amd64）。
适用于 Windows PowerShell 5.1；PowerShell 7+ 请使用默认脚本 install.ps1。

参数:
  -Version <版本>       安装指定版本（如 0.6.3；CI 建议固定版本）
  -InstallDir <目录>    安装目录（默认 %USERPROFILE%\.local\bin）
  -NoModifyPath         不修改用户 PATH
  -Force                允许覆盖已存在的安装（默认即覆盖，保留兼容参数）
  -Help                 显示帮助

环境变量:
  YOFUT_VERSION, YOFUT_INSTALL_DIR, YOFUT_NO_MODIFY_PATH=1,
  YOFUT_RELEASE_BASE（用于镜像/离线测试，默认 GitHub 仓库地址）
'@ | Write-Host
}

if ($Help) {
    Show-Usage
    exit 0
}
if ($env:YOFUT_NO_MODIFY_PATH -eq '1') {
    $NoModifyPath = $true
}

try {
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
} catch {
}

if ($env:OS -ne 'Windows_NT') {
    Fail '当前脚本仅支持 Windows；Linux 请使用 install.sh'
}
$Arch = $env:PROCESSOR_ARCHITEW6432
if (-not $Arch) { $Arch = $env:PROCESSOR_ARCHITECTURE }
if ($Arch -ne 'AMD64') {
    Fail "当前仅提供 Windows amd64 产物；检测到架构 $Arch"
}

function Invoke-Download {
    param([string]$Uri, [string]$OutFile)
    $headers = @{ 'User-Agent' = 'yofut-installer' }
    Invoke-WebRequest -Uri $Uri -OutFile $OutFile -Headers $headers -UseBasicParsing -MaximumRedirection 5
}

function Get-Sha256Hex {
    param([string]$Path)
    $sha = [Security.Cryptography.SHA256]::Create()
    try {
        $stream = [IO.File]::OpenRead($Path)
        try {
            $bytes = $sha.ComputeHash($stream)
        } finally {
            $stream.Dispose()
        }
    } finally {
        $sha.Dispose()
    }
    return ([BitConverter]::ToString($bytes) -replace '-', '').ToLowerInvariant()
}

function Get-LatestTag {
    $headers = @{ 'User-Agent' = 'yofut-installer' }
    $resp = Invoke-WebRequest -Uri "$ApiUrl/releases/latest" -Headers $headers -UseBasicParsing -MaximumRedirection 5
    $content = $resp.Content
    if ($content -is [byte[]]) {
        $content = [Text.Encoding]::UTF8.GetString($content)
    }
    $obj = $content | ConvertFrom-Json
    if (-not $obj.tag_name) {
        throw '无法解析最新 Release 版本；请使用 -Version 指定版本'
    }
    return [string]$obj.tag_name
}

if (-not $Version) {
    try {
        $tag = Get-LatestTag
        $Version = $tag.TrimStart('v')
    } catch {
        Fail $_.Exception.Message
    }
} else {
    $Version = ([string]$Version).TrimStart('v')
}
if (-not $Version) {
    Fail '版本号不能为空'
}
$Tag = "v$Version"
$Asset = "yofut_${Version}_windows_amd64.zip"
$BaseUrl = "$RepoUrl/releases/download/$Tag"
if (-not $InstallDir) {
    $InstallDir = Join-Path $env:USERPROFILE '.local\bin'
}
if (-not $InstallDir.Trim()) {
    Fail '安装目录不能为空'
}

$tmp = Join-Path ([IO.Path]::GetTempPath()) ('yofut-install-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tmp -Force | Out-Null
try {
    $archivePath = Join-Path $tmp $Asset
    $sumsPath = Join-Path $tmp 'SHA256SUMS'
    Write-Host "正在下载 yofut $Version（windows_amd64）..."
    try {
        Invoke-Download -Uri "$BaseUrl/$Asset" -OutFile $archivePath
        Invoke-Download -Uri "$BaseUrl/SHA256SUMS" -OutFile $sumsPath
    } catch {
        throw "下载发布包或 SHA256SUMS 失败: $($_.Exception.Message)"
    }

    $sumLine = Get-Content -LiteralPath $sumsPath -Encoding UTF8 | Where-Object {
        $parts = ($_ -split '\s+', 2)
        if ($parts.Count -lt 2) { return $false }
        $name = $parts[1].Trim()
        if ($name.StartsWith('*')) { $name = $name.Substring(1) }
        return $name -eq $Asset
    } | Select-Object -First 1
    if (-not $sumLine) {
        throw "SHA256SUMS 中未找到 $Asset 的校验值"
    }
    $want = (($sumLine -split '\s+', 2)[0]).ToLowerInvariant()
    $got = Get-Sha256Hex -Path $archivePath
    if ($want -ne $got) {
        throw "发布包 SHA-256 校验失败（期望 $want，实际 $got）"
    }
    Write-Host 'SHA-256 校验通过'

    $extract = Join-Path $tmp 'extract'
    try { Add-Type -AssemblyName System.IO.Compression.FileSystem -ErrorAction SilentlyContinue } catch {}
    $zip = [IO.Compression.ZipFile]::OpenRead($archivePath)
    try {
        foreach ($entry in $zip.Entries) {
            $name = $entry.FullName -replace '\\', '/'
            if ($name.StartsWith('/') -or $name -match '(^|/)\.\.(/|$)' -or $name -match '^[A-Za-z]:') {
                throw "发布包包含不安全的路径: $name"
            }
        }
    } finally {
        $zip.Dispose()
    }
    if (Get-Command Expand-Archive -ErrorAction SilentlyContinue) {
        Expand-Archive -LiteralPath $archivePath -DestinationPath $extract -Force
    } else {
        [IO.Compression.ZipFile]::ExtractToDirectory($archivePath, $extract)
    }
    $bin = Get-ChildItem -LiteralPath $extract -Recurse -Filter 'yofut.exe' -File | Select-Object -First 1
    if (-not $bin) {
        throw '发布包中未找到 yofut.exe'
    }
    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    $target = Join-Path $InstallDir 'yofut.exe'
    $tempTarget = Join-Path $InstallDir (".yofut.tmp." + [Guid]::NewGuid().ToString('N'))
    Copy-Item -LiteralPath $bin.FullName -Destination $tempTarget -Force
    try {
        Move-Item -LiteralPath $tempTarget -Destination $target -Force
    } catch {
        Remove-Item -LiteralPath $tempTarget -Force -ErrorAction SilentlyContinue
        throw "无法写入 $target（可能正在运行）；请关闭后重试"
    }

    if (-not $NoModifyPath) {
        $normalized = $InstallDir.TrimEnd('\')
        $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
        $parts = @()
        if ($userPath) {
            $parts = @($userPath -split ';' | Where-Object { $_ -and $_.Trim() })
        }
        $already = $false
        foreach ($p in $parts) {
            if ($p.TrimEnd('\').Equals($normalized, [StringComparison]::OrdinalIgnoreCase)) {
                $already = $true
                break
            }
        }
        if (-not $already) {
            $newPath = if ($userPath -and $userPath.Trim()) { $userPath.TrimEnd(';') + ';' + $InstallDir } else { $InstallDir }
            [Environment]::SetEnvironmentVariable('Path', $newPath, 'User')
            Write-Host "已添加到用户 PATH: $InstallDir"
        } else {
            Write-Host "用户 PATH 已包含: $InstallDir"
        }
        $sessionParts = @($env:Path -split ';')
        $inSession = $false
        foreach ($p in $sessionParts) {
            if ($p -and $p.TrimEnd('\').Equals($normalized, [StringComparison]::OrdinalIgnoreCase)) {
                $inSession = $true
                break
            }
        }
        if (-not $inSession) {
            $env:Path = "$InstallDir;$env:Path"
        }
        try {
            $sig = '[DllImport("user32.dll", SetLastError=true, CharSet=CharSet.Unicode)] public static extern IntPtr SendMessageTimeout(IntPtr hWnd, uint Msg, UIntPtr wParam, string lParam, uint fuFlags, uint uTimeout, out UIntPtr lpdwResult);'
            $type = Add-Type -MemberDefinition $sig -Name 'YofutEnvBroadcast' -Namespace 'Win32' -PassThru -ErrorAction Stop
            $result = [UIntPtr]::Zero
            [void]$type::SendMessageTimeout([IntPtr]0xffff, 0x1A, [UIntPtr]::Zero, 'Environment', 2, 5000, [ref]$result)
        } catch {
        }
        Write-Host '请重新打开终端以使用更新后的 PATH。'
    } else {
        Write-Host "未修改 PATH；请将 $InstallDir 加入 PATH 后运行 yofut"
    }

    & $target version *> $null
    if ($LASTEXITCODE -ne 0) {
        Write-Warning "yofut 已复制到 $target，但执行 version 检查失败"
    } else {
        Write-Host "已安装 yofut $Version 到 $target"
    }
} catch {
    Fail $_.Exception.Message
} finally {
    Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue
}