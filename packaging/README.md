# YoFut Standards 本地候选包说明

本目录为 `0.1.0-dev` 本地测试产物，不是正式 GitHub Releases 发布物。

## 内容

- `yofut.exe`（Windows amd64）或 `yofut`（Linux amd64）：完整 CLI 可执行文件，内嵌公共规则、公共预设与合成夹具。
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
./yofut.exe docs check --root <Standards 仓库目录>
```

## 边界

- 工具默认离线运行，不执行被检查仓库的脚本，不写业务源码。
- 分析 Go 包需要本机 Go 工具链；C/C++ 规则需要 GCC；Rust 规则需要 Rust/Clippy 工具链。
- `starter-go` 报告不具发布资格；发布资格须由完整预设与强制证据满足。
- 本地规则通过 `.yofut.toml` 的 `[policy] directories` 显式启用，不会自动扫描相邻仓库。
- 本候选包仅用于本地验证，正式发布须由获批的 GitHub Releases 流程另行完成。