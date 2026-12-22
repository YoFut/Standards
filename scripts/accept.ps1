# YoFut Standards 本地总验收脚本（Windows PowerShell）
# 用法：pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/accept.ps1
$ErrorActionPreference = "Stop"
$env:GOTOOLCHAIN = "local"
$Root = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
Set-Location $Root

function Invoke-Step {
    param([string]$Name, [scriptblock]$Action)
    Write-Host "== $Name =="
    & $Action
    if ($LASTEXITCODE -ne 0) {
        Write-Host "FAIL: $Name (exit=$LASTEXITCODE)"
        exit $LASTEXITCODE
    }
}

$unformatted = gofmt -l cmd internal tests examples
if ($unformatted) {
    Write-Host "FAIL: gofmt"
    $unformatted
    exit 2
}
Invoke-Step "go test ./..." { go test ./... -count=1 }
Invoke-Step "go vet ./..." { go vet ./... }
Invoke-Step "go build" { go build -o yofut.exe ./cmd/yofut }
Invoke-Step "docs check" { ./yofut.exe docs check }
Invoke-Step "version" { ./yofut.exe version }
Invoke-Step "rules" { ./yofut.exe rules | Out-Null }
Invoke-Step "explain" { ./yofut.exe explain YF-GO-009 | Out-Null }
Invoke-Step "contract self-check" {
    $tmp = Join-Path $Root ".tmp_overnight/contract-smoke"
    New-Item -ItemType Directory -Force $tmp | Out-Null
    [IO.File]::WriteAllBytes((Join-Path $tmp "v.bin"), [byte[]](1,2,3,4))
    $hash = (Get-FileHash -Algorithm SHA256 (Join-Path $tmp "v.bin")).Hash.ToLower()
    $manifest = "schema = 1`nname = `"smoke`"`nversion = 1`n`n[[vectors]]`nname = `"v`"`npath = `"v.bin`"`nsha256 = `"$hash`"`nsize = 4`n"
    [IO.File]::WriteAllText((Join-Path $tmp "contract.toml"), $manifest, [Text.UTF8Encoding]::new($false))
    ./yofut.exe contract verify --root $tmp --manifest contract.toml --expect-version 1 | Out-Null
}
Invoke-Step "compatibility check" { ./yofut.exe compatibility check | Out-Null }
Invoke-Step "package-local" {
    go run ./cmd/yofut-package -root . -out .tmp_overnight/m6.1-dist -version 0.6.1-dev | Out-Null
}
Invoke-Step "verify-distribution" {
    go run ./cmd/yofut-package -verify-only -out .tmp_overnight/m6.1-dist | Out-Null
}

Write-Host "== Windows 解压冒烟（中文空格路径）=="
$smoke = Join-Path ([IO.Path]::GetTempPath()) ("yofut 解压冒烟 " + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force $smoke | Out-Null
Expand-Archive -Path ".tmp_overnight/m6.1-dist/yofut_0.6.1-dev_windows_amd64.zip" -DestinationPath $smoke -Force
& (Join-Path $smoke "yofut.exe") version | Out-Null
if ($LASTEXITCODE -ne 0) { Write-Host "FAIL: Windows 解压 version"; exit $LASTEXITCODE }
& (Join-Path $smoke "yofut.exe") rules | Out-Null
if ($LASTEXITCODE -ne 0) { Write-Host "FAIL: Windows 解压 rules"; exit $LASTEXITCODE }
$proj = Join-Path ([IO.Path]::GetTempPath()) ("yofut 项目 " + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force $proj | Out-Null
[IO.File]::WriteAllText((Join-Path $proj "go.mod"), "module example.com/smoke`n`ngo 1.22`n", [Text.UTF8Encoding]::new($false))
[IO.File]::WriteAllText((Join-Path $proj "service.go"), "package service`n`nfunc Serve() error { return nil }`n", [Text.UTF8Encoding]::new($false))
& (Join-Path $smoke "yofut.exe") init --preset starter-go --root $proj | Out-Null
if ($LASTEXITCODE -ne 0) { Write-Host "FAIL: 包内 init"; exit $LASTEXITCODE }
& (Join-Path $smoke "yofut.exe") doctor --root $proj | Out-Null
if ($LASTEXITCODE -ne 0) { Write-Host "FAIL: 包内 doctor"; exit $LASTEXITCODE }
& (Join-Path $smoke "yofut.exe") check --ci --frozen --format json --root $proj | Out-Null
if ($LASTEXITCODE -ne 0) { Write-Host "FAIL: 包内 check"; exit $LASTEXITCODE }
& (Join-Path $smoke "yofut.exe") check --mode basic --format json --root $proj | Out-Null
if ($LASTEXITCODE -ne 0) { Write-Host "FAIL: 包内 basic check"; exit $LASTEXITCODE }
& (Join-Path $smoke "yofut.exe") doctor --deep --mode auto --format json --root $proj | Out-Null
if ($LASTEXITCODE -ne 0) { Write-Host "FAIL: 包内 doctor --deep"; exit $LASTEXITCODE }
Remove-Item -Recurse -Force $smoke, $proj -ErrorAction SilentlyContinue

Write-Host "== Linux 归档冒烟（WSL 可用时）=="
$wsl = Get-Command wsl -ErrorAction SilentlyContinue
if ($wsl) {
    $distro = if ($env:YOFUT_WSL_DISTRO) { $env:YOFUT_WSL_DISTRO } else { "Ubuntu-24.04" }
    $archiveWin = (Resolve-Path ".tmp_overnight/m6.1-dist/yofut_0.6.1-dev_linux_amd64.tar.gz").Path -replace '\\', '/'
    $archiveUnix = (& wsl -d $distro -- wslpath -a -u "$archiveWin").Trim()
    $script = @'
set -e
rm -rf "/tmp/yofut 验收冒烟"
mkdir -p "/tmp/yofut 验收冒烟"
cp "__ARCHIVE__" "/tmp/yofut 验收冒烟/"
cd "/tmp/yofut 验收冒烟"
tar -xzf "$(basename "__ARCHIVE__")"
test -x ./yofut
./yofut version >/dev/null
./yofut rules >/dev/null
rm -rf "/tmp/yofut 验收项目"
mkdir -p "/tmp/yofut 验收项目"
printf 'module example.com/smoke\n\ngo 1.22\n' > "/tmp/yofut 验收项目/go.mod"
printf 'package service\n\nfunc Serve() error { return nil }\n' > "/tmp/yofut 验收项目/service.go"
./yofut init --preset starter-go --root "/tmp/yofut 验收项目" >/dev/null
./yofut doctor --root "/tmp/yofut 验收项目" >/dev/null
./yofut check --ci --frozen --format json --root "/tmp/yofut 验收项目" >/dev/null
./yofut check --mode basic --format json --root "/tmp/yofut 验收项目" >/dev/null
./yofut doctor --deep --mode auto --format json --root "/tmp/yofut 验收项目" >/dev/null
echo LINUX_SMOKE_OK
'@
    $script = $script.Replace('__ARCHIVE__', $archiveUnix).Replace("`r`n", "`n")
    $scriptPath = Join-Path $Root ".tmp_overnight/linux-smoke.sh"
    [IO.File]::WriteAllText($scriptPath, $script, [Text.UTF8Encoding]::new($false))
    $scriptWin = $scriptPath -replace '\\', '/'
    $scriptUnix = (& wsl -d $distro -- wslpath -a -u "$scriptWin").Trim()
    $out = & wsl -d $distro -- bash "$scriptUnix"
    if ($LASTEXITCODE -ne 0) { Write-Host "FAIL: Linux WSL 冒烟"; Write-Host ($out -join "`n"); exit 2 }
    Write-Host ($out -join "`n")
}
Write-Host "ACCEPTANCE_OK"
exit 0