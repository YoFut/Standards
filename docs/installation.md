# 安装 yofut

`yofut` 通过 [GitHub Releases](https://github.com/YoFut/Standards/releases) 分发预编译二进制，首批支持 **Windows amd64** 与 **Linux amd64**。安装脚本只在安装时访问网络；安装后的 `yofut` 默认离线运行，不执行被检查仓库脚本，也不下载其他分析器。

## 1. 一键安装（最新正式版）

Linux amd64：

```sh
curl -LsSf https://github.com/YoFut/Standards/releases/latest/download/install.sh | sh
```

Windows PowerShell 7+（`pwsh`，默认脚本）：

```powershell
pwsh -ExecutionPolicy ByPass -c "irm https://github.com/YoFut/Standards/releases/latest/download/install.ps1 | iex"
```

Windows PowerShell 5.1（`powershell`，向后兼容脚本，需先下载再执行）：

```powershell
irm https://github.com/YoFut/Standards/releases/latest/download/install-pwsh5.ps1 -OutFile install-pwsh5.ps1
powershell -ExecutionPolicy ByPass -File .\install-pwsh5.ps1
```

Windows 默认脚本 `install.ps1` 面向 PowerShell 7+（无 BOM UTF-8，支持 `irm | iex` 管道执行）；`install-pwsh5.ps1` 作为向后兼容脚本提供给 Windows PowerShell 5.1（UTF-8 BOM，需下载后通过文件执行；BOM 会导致 `irm | iex` 解析失败）。两者参数与环境变量一致。

默认行为：

- 安装到用户目录：Linux `~/.local/bin/yofut`，Windows `%USERPROFILE%\.local\bin\yofut.exe`。
- 自动把安装目录加入**当前用户** PATH：
  - Windows 写入用户级 PATH（`HKCU`），当前会话立即生效并广播环境变更；不需要管理员权限，不改系统 PATH。
  - Linux 根据 `$SHELL` 更新 `~/.bashrc`、`~/.zshrc` 或 fish 配置，使用标记块幂等替换。
- 安装后执行 `yofut version` 冒烟检查。
- 修改 PATH 后请重新打开终端（或按脚本提示 `source` 对应配置文件）。

## 2. 固定版本安装（CI 推荐）

自动化和 CI 建议固定版本并校验发布摘要，不跟随 `latest`：

```sh
curl -LsSf -o install.sh \
  https://github.com/YoFut/Standards/releases/download/v0.6.3/install.sh
sh install.sh --version 0.6.3 --install-dir "$HOME/.local/bin" --no-modify-path
```

```powershell
# PowerShell 7+（默认脚本）
irm https://github.com/YoFut/Standards/releases/download/v0.6.3/install.ps1 -OutFile install.ps1
.\install.ps1 -Version 0.6.3 -InstallDir "$env:USERPROFILE\.local\bin" -NoModifyPath

# Windows PowerShell 5.1
irm https://github.com/YoFut/Standards/releases/download/v0.6.3/install-pwsh5.ps1 -OutFile install-pwsh5.ps1
.\install-pwsh5.ps1 -Version 0.6.3 -InstallDir "$env:USERPROFILE\.local\bin" -NoModifyPath
```

版本号通常省略 `v` 前缀（`0.6.3`，也接受 `v0.6.3`）。脚本会下载 `yofut_<版本>_<平台>.zip/tar.gz` 与 `SHA256SUMS`，先校验 SHA-256，再安全解压并原子替换可执行文件。

## 3. 参数与环境变量

| 参数 | 环境变量 | 说明 |
|---|---|---|
| `--version <版本>` / `-Version` | `YOFUT_VERSION` | 指定版本；未指定时解析最新正式 Release |
| `--install-dir <目录>` / `-InstallDir` | `YOFUT_INSTALL_DIR` | 安装目录，默认 `~/.local/bin`（Windows `%USERPROFILE%\.local\bin`） |
| `--no-modify-path` / `-NoModifyPath` | `YOFUT_NO_MODIFY_PATH=1` | 不修改用户 PATH |
| `--force` / `-Force` | — | 兼容参数；默认允许覆盖同一路径的旧版本 |
| `--help` / `-Help` | — | 显示帮助 |
| — | `YOFUT_RELEASE_BASE` | 覆盖发布下载地址（镜像/本地测试），默认 `https://github.com/YoFut/Standards` |
| — | `YOFUT_API_BASE` | 覆盖版本解析 API，默认 `https://api.github.com/repos/YoFut/Standards` |

## 4. 手动安装与摘要校验

不希望通过管道执行脚本时，可以手动下载安装：

```sh
# Linux amd64
curl -LO https://github.com/YoFut/Standards/releases/download/v0.6.3/yofut_0.6.3_linux_amd64.tar.gz
curl -LO https://github.com/YoFut/Standards/releases/download/v0.6.3/SHA256SUMS
sha256sum -c --ignore-missing SHA256SUMS
tar -xzf yofut_0.6.3_linux_amd64.tar.gz
install -m 755 yofut ~/.local/bin/yofut
```

Windows 下载 `yofut_0.6.3_windows_amd64.zip` 与 `SHA256SUMS`，在 PowerShell 中用 `Get-FileHash -Algorithm SHA256` 比对摘要后解压，将 `yofut.exe` 放到 PATH 目录。压缩包内含 `yofut(.exe)`、`README.md`、`LICENSE`、`THIRD_PARTY_NOTICES.txt`。

## 5. 升级、重装与卸载

- **升级/重装**：重新运行安装脚本并指定新版本即可，会原子替换现有可执行文件；正在运行的 Windows `yofut.exe` 需要先退出。
- **不修改 PATH 的重装**：附加 `--no-modify-path` / `-NoModifyPath`。
- **卸载**：删除安装的可执行文件，并从用户 PATH 移除安装目录；Linux 同时移除 shell 配置文件中的 `# >>> yofut installer >>>` 标记块。

## 6. 安全检查与故障排查

- 安装脚本只下载官方 Release 资产并核对 `SHA256SUMS`；摘要不一致直接退出，不安装。
- 解压前拒绝绝对路径、`..` 路径穿越或盘符路径；Windows 同时校验 ZIP 条目。
- 仅修改当前用户环境，不请求 `sudo`/管理员权限。
- 工具本身不做后台自动更新，也不会自动下载分析器/SDK。

| 问题 | 处理 |
|---|---|
| 安装后提示 `yofut: command not found` | 重新打开终端，或按提示 `source` 配置文件；确认安装目录已加入 PATH |
| 下载失败或 403 | 检查网络/代理与版本号是否存在；CI 使用固定版本 URL |
| SHA-256 校验失败 | 删除临时下载文件后重试；不要跳过校验 |
| 平台不支持 | 当前仅提供 Windows amd64 与 Linux amd64；其他平台会明确报错退出 |
| 在 PowerShell 7 中无法 `irm \| iex` 或脚本报错 | 使用默认脚本 `install.ps1`（PowerShell 7+，无 BOM，支持 `irm \| iex`）；`install-pwsh5.ps1` 仅用于 Windows PowerShell 5.1，需下载后以 `-File` 执行 |
| 需要离线机器安装 | 在可联网机器下载归档与 `SHA256SUMS`，离线核对摘要后手动解压 |

## 7. 版本与资产命名

- tag：`v<版本>`（例如 `v0.6.3`）。
- Windows：`yofut_<版本>_windows_amd64.zip`。
- Linux：`yofut_<版本>_linux_amd64.tar.gz`。
- 校验文件：`SHA256SUMS`（条目为归档文件名 + 小写 SHA-256）。
- 安装脚本：每个 Release 同时提供 `install.sh`、`install.ps1`（默认，PowerShell 7+）与 `install-pwsh5.ps1`（Windows PowerShell 5.1 向后兼容）。
- `/releases/latest/download/...` 只指向最新正式 Release；预发布版本需使用显式 tag URL 和 `--version`。