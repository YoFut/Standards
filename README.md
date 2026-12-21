# YoFut Standards

本仓库定义开发机和 CI 上执行的工程规范。提供独立的 Go、Rust、C/C++、React、Vue 和 Node.js 预设，共登记 62 条公共规则（当前 60 条已实际实现，2 条部分实现并列出未覆盖条件，均由真实执行器与合成正反夹具验证）。

| 阅读对象 | 从这里开始 |
|---|---|
| 项目维护者 | [规则执行、例外与升级](docs/policy.md) |
| 固件开发者 | [C/C++、Rust、PlatformIO](docs/firmware.md) |
| 服务与客户端开发者 | [Go、数据库、TypeScript、React、Vue 和 Node.js](docs/application.md) |
| 私有项目维护者 | [本地规则迁移与加载契约](docs/local-policy.md) |
| DeepSeek v4.1 flash-1214 | [开发任务书与首轮指令](docs/development.md) → [接口约定](docs/interfaces.md) → [验收矩阵](docs/acceptance.md) → [开发进度](docs/progress.md) |

## 当前实现状态

- **M0 已完成**：内嵌公共规则目录（`rules/`）、公共预设（`presets/`）、规则完整性校验、继承解析、`rules`、`explain`、`docs generate/check` 与自动生成的 [规则参考页](docs/rules.generated.md)。
- **M1 已完成**：`init`、`doctor`、`lint`、`check`、`verify`、`lock --update` 与 JSON 报告；`starter-go` 仅显式选择且禁止发布，YF-GO-001/009 使用 `go/analysis` 与 `go/types` 真实包加载。
- **M1.5 已完成**：显式 `[policy] directories` 本地规则加载，公共/私有规则与夹具物理隔离，路径/junction/链接/重叠校验与本地锁摘要扩展；L01–L06 已自动化验证。
- **M2–M4 已完成**：BASE、Go、数据库、TypeScript/JavaScript/React/Vue/Node.js、C/C++、Rust 规则引擎与可信执行器注册表；`baseline create/prune` 与精确例外/到期校验。当前 60 条 implemented、2 条 partial（TS001/TS003 缺少本机 tsc 编译诊断，已列未覆盖条件）。
- **M5 已完成可完成部分**：通用只读契约/黄金向量验证（`contract verify`）、GitHub/Gitea CI 与发布模板、本地候选包构建（Windows zip、Linux tar.gz、SHA256SUMS）与压缩包冒烟。Windows 与 Linux（WSL）运行时均已验证；正式 GitHub Release 发布尚未执行。

## 获取 CLI

计划仅通过 [GitHub Releases](https://github.com/YoFut/Standards/releases) 分发预编译程序，首批目标为 Windows 和 Linux 的 amd64。下载对应平台的压缩包并核验摘要，解压后直接运行或将所在目录加入 PATH。无需为各语言项目添加 Standards 依赖。分析 Go 包仍需本机 Go 工具链，其他预设所需工具由 `doctor` 检查。

发布流程尚待 M5 实现。下列命令供从源码构建和本地验证使用。

## 本机使用

```powershell
go build -o ./yofut.exe ./cmd/yofut
./yofut.exe version
./yofut.exe rules
./yofut.exe explain YF-GO-009
./yofut.exe docs check

# 在任一 Go 模块根初始化并检查
./yofut.exe init --preset starter-go --root <项目目录>
./yofut.exe doctor --root <项目目录>
./yofut.exe verify --root <项目目录>
./yofut.exe check --ci --frozen --format json --root <项目目录>

# 基线与只读契约验证
./yofut.exe baseline create --root <项目目录>
./yofut.exe baseline prune --root <项目目录>
./yofut.exe contract verify --root <项目或合成目录> --manifest <相对清单路径>

# 本地候选包（仅输出到已忽略的 .tmp_overnight/dist）
go run ./cmd/yofut-package -root . -out .tmp_overnight/dist -version 0.1.0-dev

# 本地总验收命令（Windows PowerShell；Linux 用 scripts/accept.sh）
pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/accept.ps1
```

- 配置文件固定为项目根 `.yofut.toml`，锁文件为 `.yofut.lock`（JSON）；锁文件记录规则目录、预设、配置摘要与工具版本/平台摘要，漂移时返回 2，需显式 `yofut lock --update`。
- 工具默认离线运行，不执行被检查仓库的脚本，不写业务源码；业务项目不链接本工具。
- 验收测试基于编译后的二进制黑盒执行：`go test ./...`（其中 `tests/` 覆盖 A01–A18、L01–L06 与全部 62 条规则正反夹具）。

## 使用边界

- 规则编号是开发输入，已逐条迁入 `rules/<类别>/<ID>.toml`。任何尚未实现的强制检查都不会报告为通过。
- 本仓库只分发主机工具、配置和测试数据。业务项目不链接检查器，不向浏览器分发检查器。编译选项改变、业务修复和运行时防护须单独评估体积与性能。
- 项目专用规则归各业务仓库维护。本地加载器待实现。工具不依赖绝对目录、模型、Skill 或聊天记录。
- 规范版本为草案 0.1，工具当前版本 `0.1.0-dev`；后续示例中的命令、包名和文件布局以实际模块名为准（`github.com/YoFut/Standards`）。

**交接方式**　将本仓库作为工作目录，把开发任务书开头的指令交给开发模型。每个阶段都要求提交可复现的测试证据。

## 许可证

本仓库自有代码、规则、文档与示例采用 [Apache-2.0](LICENSE)。第三方组件沿用其原许可。独立业务仓库的本地规则不随本项目分发。
