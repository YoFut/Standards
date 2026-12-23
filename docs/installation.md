# 安装 yofut

`yofut` 仅通过 [GitHub Releases](https://github.com/YoFut/Standards/releases) 分发预编译二进制，支持 Windows amd64 与 Linux amd64。安装脚本只在安装时访问网络；安装后的 `yofut` 保持离线运行，不执行被检查仓库脚本，也不下载其他分析器。

## 快速安装

Linux amd64：

```sh
curl -LsSf https://github.com/YoFut/Standards/releases/latest/download/install.sh | sh
```

Windows PowerShell：

```powershell
powershell -ExecutionPolicy ByPass -c "irm https://github.com/YoFut/Standards/releases/latest/download/install.ps1 | iex"
```

默认安装到用户目录 `~/.local/bin`（Windows 为 `%USERPROFILE%\.local\bin`），并尝试把该目录加入用户 PATH：

- Windows：更新用户级 PATH（`HKCU`），当前会话立即生效，并广播环境变更；不写系统级 PATH，不需要管理员权限。
- Linux：根据 `$SHELL` 更新 `~/.bashrc`、`~/.zshrc` 或 fish 配置，使用标记块幂等维护。
- 修改 PATH 后需要重新打开终端（或按脚本提示执行 `source`）。

## 固定版本与 CI

自动化/CI 建议固定版本，不跟随 latest：

```sh
curl -LsSf -o install.sh https://github.com/YoFut/Standards/releases/download/v0.6.3/install.sh
sh install.sh --version 0.6.3 --install-dir "$HOME/.local/bin" --no-modify-path
```

```powershell
irm https://github.com/YoFut/Standards/releases/download/v0.6.3/install.ps1 -OutFile install.ps1
.\install.ps1 -Version 0.6.3 -InstallDir "$env:USERPROFILE\.local\bin" -NoModifyPath
```

安装脚本会下载对应版本的压缩包与 `SHA256SUMS`，校验 SHA-256 后才解压安装；摘要不一致或平台/架构不受支持时立即失败。

## 参数与环境变量

| 参数 | 环境变量 | 说明 |
|---|---|---|
| `--version <版本>` / `-Version` | `YOFUT_VERSION` | 指定版本（`0.6.3`，也接受 `v0.6.3`）；未指定时解析最新正式 Release |
| `--install-dir <目录>` / `-InstallDir` | `YOFUT_INSTALL_DIR` | 安装目录，默认 `~/.local/bin`（Windows `%USERPROFILE%\.local\bin`） |
| `--no-modify-path` / `-NoModifyPath` | `YOFUT_NO_MODIFY_PATH=1` | 不修改用户 PATH |
| `--force` / `-Force` | — | 兼容参数；默认允许覆盖同一路径的旧版本 |
| `--help` / `-Help` | — | 显示帮助 |
| — | `YOFUT_RELEASE_BASE` | 覆盖发布下载基地址（镜像/离线测试），默认 `https://github.com/YoFut/Standards` |
| — | `YOFUT_API_BASE` | 覆盖版本解析 API 基地址，默认 `https://api.github.com/repos/YoFut/Standards` |

## 行为与边界

- 下载 → 校验 `SHA256SUMS` → 拒绝越界路径的解压 → 临时文件原子替换二进制 → 运行 `yofut version` 冒烟检查。
- PATH 只修改当前用户环境，不要求也不执行 `sudo`；安装目录已存在且 PATH 已包含时不重复追加。
- 重装/升级直接重新运行安装脚本即可；工具本身不做后台自动更新。
- 发布资产由 tag 工作流生成：`yofut_<版本>_windows_amd64.zip`、`yofut_<版本>_linux_amd64.tar.gz`、`SHA256SUMS` 与两份安装脚本。Linux 暂只支持 amd64，其他平台会在安装前明确拒绝。