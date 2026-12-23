# YoFut Standards 发布包说明

本目录说明 `yofut` 发布归档的内容与使用方式（打包时通过 `-ldflags` 注入 CLI 版本）。正式发布物由仓库 tag `v*` 的发布工作流上传到 GitHub Releases；本地构建产物仅用于验证，不代表正式发布。

## 归档内容

- `yofut.exe`（Windows amd64）或 `yofut`（Linux amd64）：单执行文件完整 CLI，内嵌公共规则、公共预设、合成夹具与兼容目标矩阵；内部解析器与工具适配代码全部随主程序编译，不需要独立适配包。
- `README.md`：本说明。
- `LICENSE`：Apache-2.0 许可证。
- `THIRD_PARTY_NOTICES.txt`：第三方依赖与许可声明。

## 使用

```powershell
./yofut.exe version
./yofut.exe rules
./yofut.exe explain YF-GO-009
./yofut.exe init --preset starter-go --root <项目目录>
./yofut.exe check --ci --frozen --format json --root <项目目录>
./yofut.exe check --mode basic --format json --root <目录或单文件>
./yofut.exe discover --format json --root <工作区目录>
./yofut.exe doctor --deep --mode auto --format json --root <目录>
./yofut.exe compatibility matrix
./yofut.exe docs check --root <Standards 仓库目录>
```

## 边界

- 工具默认离线运行，不执行被检查仓库的脚本，不写业务源码；本地分析计划（plans/<ID>.json）与分析操作只读取源码与明确批准的输入清单/生产证据，不执行规则代码。
- `basic` 模式纯内置、零外部进程；`auto` 模式复用本机已批准工具作为可选增强；`native` 模式要求匹配的原生工具可用，不自动下载 SDK 或执行项目脚本。
- `starter-go` 报告不具发布资格；发布资格须由完整预设与强制证据满足。
- 本地规则通过 `.yofut.toml` 的 `[policy] directories` 显式启用，不会自动扫描相邻仓库。
- 发布归档同时提供 `SHA256SUMS`；请先校验摘要再解压。
- 安装脚本（`install.sh` / `install.ps1` / `install-pwsh5.ps1`）随 Release 一并发布，使用说明见 `docs/installation.md`。