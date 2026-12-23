# YoFut Standards

M6.3 在 M6.2 基础上实现[分阶段检查与发布证据](docs/m6.3.md)与 [Z01–Z24 验收](docs/m6.3-acceptance.md)：默认静态阶段、CI/发布增量、延期状态与惰性证据/输入读取、stages.json/schema2 阶段声明与锁迁移、调用图未知边与 ISR 发现、诊断去重、`evidence list/status/verify` 与原始记录强绑定、统一退出码与发布资格。迁移见 [M6.3 迁移说明](docs/m6.3-migration.md)，结果见 [M6.3 进度](docs/m6.3-progress.md)。候选版本 `0.6.3-dev`（未签名、未发布）。

M6.2 在 M6.1 基础上实现[本地分析计划](docs/m6.2-plans.md)、[M6.2 设计](docs/m6.2.md)与 [Y01–Y24 验收](docs/m6.2-acceptance.md)：严格计划加载与锁迁移、受限静态/数据流/控制流/ABI/构建产物操作、批准输入清单、缺失证据原因码与聚合、工具候选摘要与进度事件去重、PlatformIO 变量/自定义 board 多环境、Rust 隔离工具链自动发现与 GCC/G++ 证据增强。本地候选包为 `0.6.2-dev`（未签名、未发布）；执行结果与阻塞见 [M6.2 进度](docs/m6.2-progress.md)。

上一轮 M6.1 实现[本地工具与诊断可信度](docs/m6.1.md)与 [X01–X24 验收](docs/m6.1-acceptance.md)，进度见 [M6.1 进度](docs/m6.1-progress.md)。

M6 混合语言分析按[单 EXE 混合分析](docs/m6.md)、[版本范围](docs/compatibility.md)、[验收规范](docs/m6-acceptance.md)实现并完成 W01–W20 合成验收；历史候选包 `0.6.0-dev` 保留不覆盖。

本仓库定义开发机和 CI 上执行的工程规范。提供独立的 Go、Rust、C/C++、React、Vue 和 Node.js 预设，共登记 62 条公共规则（60 条 implemented、2 条 partial 并列出未覆盖条件，均由真实执行器与合成正反夹具验证；basic 模式全部规则具备内置语法级证据，auto/native 按能力叠加原生增强）。

| 阅读对象 | 从这里开始 |
|---|---|
| 项目维护者 | [规则执行、例外与升级](docs/policy.md) |
| 固件开发者 | [C/C++、Rust、PlatformIO](docs/firmware.md) |
| 服务与客户端开发者 | [Go、数据库、TypeScript、React、Vue 和 Node.js](docs/application.md) |
| 私有项目维护者 | [本地规则迁移与加载契约](docs/local-policy.md) |
| M6 使用与交接 | [M6 规范](docs/m6.md) → [兼容矩阵](docs/compatibility-report.md) → [规则能力清单](docs/m6-capabilities.md) → [M6 进度](docs/m6-progress.md) |
| 安装与分发 | [安装说明](docs/installation.md)（Windows/Linux 安装脚本、固定版本与 PATH 行为） |
| M6.3 使用与交接 | [M6.3 设计](docs/m6.3.md) → [接口约定](docs/interfaces.md) → [M6.3 验收](docs/m6.3-acceptance.md) → [M6.3 迁移](docs/m6.3-migration.md) → [M6.3 进度](docs/m6.3-progress.md) |
| M6.2 使用与交接 | [M6.2 设计](docs/m6.2.md) → [分析计划契约](docs/m6.2-plans.md) → [接口约定](docs/interfaces.md) → [M6.2 验收](docs/m6.2-acceptance.md) → [M6.2 进度](docs/m6.2-progress.md) |
| M6.1 使用与交接 | [M6.1 设计](docs/m6.1.md) → [接口约定](docs/interfaces.md) → [M6.1 验收](docs/m6.1-acceptance.md) → [M6.1 进度](docs/m6.1-progress.md) |
| 版本策略维护者 | [版本范围](docs/compatibility.md) → [targets.toml](compatibility/targets.toml) → 运行 `yofut compatibility matrix` |
| DeepSeek v4.1 flash-1214 | [接口约定](docs/interfaces.md) → [验收矩阵](docs/acceptance.md) → [开发进度](docs/progress.md) |

## 当前实现状态

- **M6.1 已完成可完成部分**：`.yofut.trust.json` 显式信任审批（`trust list/approve-tool/approve-collector/revoke-tool`）；Go 工具链缓存枚举与版本决策（无下载、未批准不探测、拒绝预发布/伪装/越界链接）；项目本地 TypeScript 发现（TS 5/6/7、pnpm 链接、真实入口与运行时、拒绝脚本包装器）；嵌套工程图与排重；进程树终止与隔离执行证据；facts-v1 受限解释器、离线夹具验证与生产证据绑定（`facts verify`、锁 `evidenceDigest`）；报告分层计数与去重；PlatformIO 多环境/继承/board/MCU/交叉编译器优先级与 Arduino/ESP-IDF 头文件/宏/目标参数；交叉编译器未批准聚合警告；项目隔离 Rust 工具链（官方版本/通道、自定义别名显式批准、目标能力校验、RUSTUP_HOME/CARGO_HOME）；X01–X23 合成验收；X24 对私有仓的只读验收按候选包单独记录。真实多版本组合与外部授权目标以进度文档中的 BLOCKED/未验证项为准。
- **M6 已完成可完成部分**：单 EXE 混合分析（`basic/auto/native` 三模式、`check PATH`、`discover`、`doctor --deep`、`--project`、`--strategy` 锁、`compatibility`）；schema 2 多工程目标归属与报告协议；版本范围/能力探测/受信任工具选择；Go parser/ast 内置分析、C/C++/Rust/JS/TS/Vue 内置词法分析、tsc/vue-tsc/Go/GCC/Cargo Clippy 原生增强；W01–W20 合成验收与两个批准业务仓库只读联调已完成。真实多版本组合（Go 1.27.x、TS 5.9/6.0/7.x、vue-tsc、PlatformIO/Xtensa、Clang）本机缺失，按未验证/阻塞记录，详见 [M6 进度](docs/m6-progress.md)。
- **M0 已完成**：内嵌公共规则目录（`rules/`）、公共预设（`presets/`）、规则完整性校验、继承解析、`rules`、`explain`、`docs generate/check` 与自动生成的 [规则参考页](docs/rules.generated.md)。
- **M1 已完成**：`init`、`doctor`、`lint`、`check`、`verify`、`lock --update` 与 JSON 报告；`starter-go` 仅显式选择且禁止发布，YF-GO-001/009 使用 `go/analysis` 与 `go/types` 真实包加载。
- **M1.5 已完成**：显式 `[policy] directories` 本地规则加载，公共/私有规则与夹具物理隔离，路径/junction/链接/重叠校验与本地锁摘要扩展；L01–L06 已自动化验证。
- **M2–M4 已完成**：BASE、Go、数据库、TypeScript/JavaScript/React/Vue/Node.js、C/C++、Rust 规则引擎与可信执行器注册表；`baseline create/prune` 与精确例外/到期校验。当前 60 条 implemented、2 条 partial（TS001/TS003 缺少本机 tsc 编译诊断，已列未覆盖条件）。
- **M5 已完成可完成部分**：通用只读契约/黄金向量验证（`contract verify`）、GitHub/Gitea CI 与发布模板、本地候选包构建（Windows zip、Linux tar.gz、SHA256SUMS）与压缩包冒烟。Windows 与 Linux（WSL）运行时均已验证；正式 GitHub Release 发布尚未执行。

## 获取 CLI

仅通过 [GitHub Releases](https://github.com/YoFut/Standards/releases) 分发预编译程序，首批目标为 Windows 和 Linux 的 amd64。可使用自动安装脚本下载、校验 `SHA256SUMS` 并配置用户 PATH（只修改用户环境，无需管理员权限）：

```sh
# Linux amd64
curl -LsSf https://github.com/YoFut/Standards/releases/latest/download/install.sh | sh

# 固定版本（CI 建议）
curl -LsSf -o install.sh https://github.com/YoFut/Standards/releases/download/v0.6.3/install.sh
sh install.sh --version 0.6.3 --no-modify-path
```

```powershell
# Windows PowerShell
powershell -ExecutionPolicy ByPass -c "irm https://github.com/YoFut/Standards/releases/latest/download/install.ps1 | iex"

# 固定版本
.\install.ps1 -Version 0.6.3 -NoModifyPath
```

安装参数、环境变量、PATH 行为与安全边界见 [安装说明](docs/installation.md)。也可下载对应平台压缩包并核验摘要后手动解压或加入 PATH。无需为各语言项目添加 Standards 依赖。分析 Go 包仍需本机 Go 工具链，其他预设所需工具由 `doctor` 检查。

下列命令供从源码构建和本地验证使用。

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

# M6 混合模式与发现
./yofut.exe discover --format json --root <工作区目录>
./yofut.exe check --mode basic --format json --root <目录或单文件>
./yofut.exe check --mode auto --format json --root <目录>
./yofut.exe check --mode native --format json --root <目录>
./yofut.exe check --project <目标名> --mode auto --format json --root <工作区目录>

# 终端交互（文本模式；JSON 模式始终保持单对象且无颜色/进度）
./yofut.exe --help --color auto
./yofut.exe check --format text --color auto --progress auto --group-by rule --width auto --root <目录>
./yofut.exe check --format text --color always --progress plain --width 100 --verbose --root <目录>
./yofut.exe check --format text --quiet --max-issues 50 --root <目录>

./yofut.exe doctor --deep --mode auto --format json --root <目录>
./yofut.exe lock --update --strategy range --root <schema2 工作区>
./yofut.exe compatibility check
./yofut.exe compatibility matrix

# M6.1 信任审批、facts 夹具与嵌入式工具链
./yofut.exe trust list --root <工作区>
./yofut.exe trust approve-tool go <缓存 go 可执行路径> --root <工作区>
./yofut.exe trust approve-tool typescript <真实 tsc 入口路径> --root <工作区>
./yofut.exe trust approve-tool gcc <交叉编译器路径> --root <工作区>
./yofut.exe trust approve-tool rustc <rustc 路径> --root <工作区>
./yofut.exe trust approve-collector <采集器名> <sha256:摘要> --root <工作区>
./yofut.exe facts verify --root <含本地 facts-v1 规则的目录>
./yofut.exe facts verify --rule <规则ID> --format json --root <目录>

# 基线与只读契约验证
./yofut.exe baseline create --root <项目目录>
./yofut.exe baseline prune --root <项目目录>
./yofut.exe contract verify --root <项目或合成目录> --manifest <相对清单路径>

# 本地候选包（输出到独立目录，不覆盖旧对照包）
go run ./cmd/yofut-package -root . -out .tmp_overnight/m6.2-dist -version 0.6.2-dev

# 本地总验收命令（Windows PowerShell；Linux 用 scripts/accept.sh）
pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/accept.ps1
```

- 配置文件固定为项目根 `.yofut.toml`（schema 1 单工程或 schema 2 多工程），锁文件为 `.yofut.lock`（JSON）；schema 1 旧锁保持既有精确语义，schema 2 支持 `range`（系列策略、补丁不漂移）与 `exact`（固定版本/摘要）策略；漂移返回 2，需显式 `yofut lock --update [--strategy range|exact]`。
- M6 混合分析与工具使用方式见 [M6 规范](docs/m6.md) 与下节命令：`basic` 纯内置零外部进程，`auto` 基础+可选批准工具，`native` 要求所选原生能力可用。
- 工具默认离线运行，不执行被检查仓库的脚本，不写业务源码；业务项目不链接本工具。
- 终端交互：`--color auto|always|never`（遵循 `NO_COLOR`/`FORCE_COLOR`/CI；`--help`、`version`/`rules`/`explain`/`docs`/`init`/`doctor`/`verify`/`discover`/`lock`/`baseline`/`contract`/`compatibility`/`check` 文本输出统一着色）、`--progress auto|tty|plain|none`（串行阶段流式输出到 stderr，非 TTY 自动 plain）、`--group-by rule|file|kind`、`--width auto|N`（终端显示宽度，CJK 按 2 列计算；默认读取终端宽度，回退 100）、`--max-issues N`、`--verbose`、`--quiet`。默认 `rule` 分组采用规则级折叠：标题与修复说明只显示一次，逐条命中仅列 `路径:行:列 + 符号`，长路径中间省略；文本最终报告写 stdout，JSON 模式不输出颜色或进度。
- 验收测试基于编译后的二进制黑盒执行：`go test ./...`（其中 `tests/` 覆盖 A01–A18、L01–L06、W01–W20 与全部 62 条规则正反夹具的 auto 与 basic 模式）。
- 规则能力清单见 [docs/m6-capabilities.md](docs/m6-capabilities.md)，兼容性状态见 [docs/compatibility-report.md](docs/compatibility-report.md)，未验证与阻塞项见 [docs/m6-progress.md](docs/m6-progress.md)。

## 使用边界

- 规则编号是开发输入，已逐条迁入 `rules/<类别>/<ID>.toml`。任何尚未实现的强制检查都不会报告为通过。
- 本仓库只分发主机工具、配置和测试数据。业务项目不链接检查器，不向浏览器分发检查器。编译选项改变、业务修复和运行时防护须单独评估体积与性能。
- 项目专用规则归各业务仓库维护。本地加载器待实现。工具不依赖绝对目录、模型、Skill 或聊天记录。
- 规范版本为草案 0.1，当前候选包版本 `0.6.3-dev`（未签名本地测试产物）；后续示例中的命令、包名和文件布局以实际模块名为准（`github.com/YoFut/Standards`）。

**交接方式**　将本仓库作为工作目录，把开发任务书开头的指令交给开发模型。每个阶段都要求提交可复现的测试证据。

## 许可证

本仓库自有代码、规则、文档与示例采用 [Apache-2.0](LICENSE)。第三方组件沿用其原许可。独立业务仓库的本地规则不随本项目分发。
