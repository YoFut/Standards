# M6 开发进度记录

更新时间：2026-12-23  
当前分支：`dev`（未提交、未推送、未打标签、未发布）  
起点：`08f6818` + 保留的工作树既有修复；M6 全部可执行阶段已完成，真实多版本/跨平台缺口按验收规范标记为未验证/阻塞。

## 阶段完成情况

| 阶段 | 状态 | 交付与证据 |
|---|---|---|
| M6.0 基线、规则能力清单与诊断缺口 | 已完成 | 保留原有 62 条规则及既有未提交修复；新增 `docs/m6-capabilities.md`（62 条逐条能力/局限/夹具）；`internal/runner/production_test.go` 与既有 `go test ./...` 通过 |
| M6.1 解耦计划、三模式、无配置/单文件 | 已完成 | `cmd/yofut/m6_plan.go`、`cmd/yofut/m6_commands.go`、`internal/runner/{gobuiltin,cbuild,rustlex,rustnative,jsnative,m6meta}.go`；支持 `check PATH`、无配置推荐基础子集、`--mode basic/auto/native`、`lint --mode basic`、`--project`、`--timeout` |
| M6.2 schema 2 多工程与报告协议 | 已完成 | `internal/config/workspace.go`、`internal/workspace/discover.go`、`internal/report/report.go`、`cmd/yofut/m6*`；`projects/targets/resolution/capabilities/evidence` 与失败/覆盖原因码；`discover` 仅读声明性元数据 |
| M6.3 版本范围、能力探测、受信任选择与精确锁 | 已完成（模型/实现） | `internal/compat/{version,targets}.go`、`internal/config/{lock_v2,digest}.go`；`1.27`/`1.27.x` 同摘要，数字元组比较，`range`/`exact` 锁，`lock --update --strategy`，旧 schema 1 锁保持兼容并显式迁移 |
| M6.4 内置多语言解析器、作用域与别名、证据分层 | 已完成（语法级边界明确） | Go 使用标准库 `go/parser`、`go/ast`、`go/token` 本地导入别名/遮蔽；C/C++/Rust/JS/TS/JSX/TSX/Vue 使用仓内自研词法/模板分析器（离线单二进制、无新增第三方解析器依赖）；证据区分 `builtin` 语法级与 `native` 编译/类型级 |
| M6.5 Go 类型加载与 JS/TS/Vue 工具映射 | 部分完成 | Go 分离 CLI 构建版本（0.6.0-dev 注入）、go 工具版本、离线 `-mod=readonly`、临时最小加载、异常/超时/JSON 隔离；tsc/vue-tsc 适配器已实现（临时副本、`--noEmit`、诊断解析、项目 TypeScript 版本约束），本机未安装故真实 5.9/6.0/7.0.x/7.1.x 与 Vue 配对标 BLOCKED |
| M6.6 Cargo/编译数据库/PlatformIO | 已完成（受控目标证据） | 最近 `Cargo.toml` 向上发现、workspace/成员、`rust-toolchain.toml` 自定义/失配检测、build.rs/proc-macro 拒绝、隔离副本与 Clippy JSON；`compile_commands.json` 只接受 `arguments` 数组并拒绝 `@`/插件/输出/越界包含；PlatformIO 缺 Xtensa 工具报根因不冒用宿主 GCC |
| M6.7 doctor --deep、verify/锁共享计划、兼容矩阵与验收 | 已完成 | `doctor --deep` 复用执行计划并做 Go 最小加载/工具诊断协议；`verify` 复用计划；`compatibility matrix|check`；W01–W20 合成验收与 A/L/62 夹具全量通过；`scripts/accept.ps1`/`accept.sh` 更新 |
| M6.8 打包、跨平台与只读联调 | 已完成本地部分 | 新候选包输出至 `.tmp_overnight/m6-dist`（旧 `.tmp_overnight/dist` 未覆盖）；Windows 与 WSL Linux 解压运行通过；两个批准业务仓库只读验收完成，前后快照一致；私有证据仅保存在操作者批准的私有目录 |

## W01–W20 验收结果

完整证据：`.tmp_overnight/m6_w3.log`、`.tmp_overnight/accept.log`（最终全量 `go test ./...`）；私有只读联调证据位于操作者私有目录（公共仓库不记录私有名称/路径/原始报告）。

| 编号 | 结果 | 平台 / 真实版本 / 说明 |
|---|---|---|
| W01 | PASS | Windows；候选 EXE 复制空目录、PATH 清空、basic：Go/C/C++/Rust/JS/TS/TSX/Vue 混合树正反例区分，零外部进程/零业务写入 |
| W02 | PASS | Windows；无配置目录、单文件、仅 `.yofut` 不自动加载、损坏配置、无锁 frozen 返回 2 |
| W03 | PASS | Windows；basic/auto/native/release 与移除工具：basic 保留结果，auto 列可选缺失不故障，native 缺强制能力退出 2，basic release 拒绝 |
| W04 | PASS | `internal/compat` 表驱动：1.27/1.27.x、7.x、7.1、精确版本、1.100>1.99、1.27.10>1.27.9、预览与畸形值拒绝 |
| W05 | PASS（本机 1.22.2 场景）/ BLOCKED（真实 Go 1.27.x 组合） | 选择模型验证 1.26.8 永不可选、策略 1.27 只选 1.27.x、无兼容工具不下载且 doctor --deep/check 同根因；本机无 Go 1.27.x 真实验证 |
| W06 | PASS | Windows；伪 go 退出 1/无效版本/休眠超时：仍输出完整 JSON、退出 2、保留非 Go 目标结果 |
| W07 | BLOCKED（1.27.x 实测）/ PASS（1.22.2 多模块别名与遮蔽） | 两个 go.mod + go.work + 导入别名/同名局部值在真实 Go 1.22.2 下通过；未伪造 1.27.x 通过 |
| W08 | PASS | Windows；schema 2 工作区 Go/nested React+Node 目标归属，`.mjs/.mts/.tsx` 覆盖，非 Go 工程不探测 Go 工具（伪 go 标记未触发） |
| W09 | BLOCKED | 本机无 tsc；已实测 native 缺 tsc 返回 2、auto 保留基础结果；TS 5.9/6.0/7.0.x/7.1.x 真实编译与跨文件诊断未执行 |
| W10 | BLOCKED（真实 vue-tsc 配对）/ PASS（内置位置） | React Hooks 与 Vue `v-html` 行号位置准确；Vue 2.7/3.4/3.5 与 vue-tsc/TS 真实配对未安装 |
| W11 | PASS | 根 PlatformIO、子目录 Rust、多 Cargo 成员发现与归属；外部 tests.rs 仅按 `#[cfg(test)] mod tests;` 排除；不报根 Cargo 清单缺失 |
| W12 | PASS | 合法编译数据库通过；`@` 响应文件/插件/输出参数/越界包含拒绝；交叉目标缺 Xtensa 工具与 PlatformIO 缺 SDK 报根因与影响文件数 |
| W13 | PASS | 旧 schema 1 锁兼容、schema 2 range 锁补丁不漂移、exact 锁版本/摘要漂移、配置/目标/规则漂移返回 2、显式 `--strategy` 迁移差异 |
| W14 | PASS | 项目内伪工具不执行、编译数据库无效 JSON/越界拒绝、符号链接工程根拒绝、过量输出受限、Clippy 无效 JSON 协议退出 2 |
| W15 | PASS | 两工程共享头文件按目标独立保留并稳定去重；重复运行诊断顺序稳定；报告无绝对路径 |
| W16 | PASS | 既有 A01–A18、L01–L06 测试全部通过；62 条公共规则在 auto 与 basic 夹具均正反例区分；规则注册与状态核对 |
| W17 | PASS（Windows）/ PASS（WSL Linux 运行时冒烟） | 新候选包 Windows zip 与 WSL Linux tar.gz 校验/解压/中文空格路径绝对路径调用 `version/rules/init/check basic/auto` 通过；尝试在 WSL 运行 `go test ./...` 时因 WSL 未安装 `rustc`，Rust 规则夹具 `lock --update` 返回 2（环境阻塞，不宣称完整 Linux 矩阵通过） |
| W18 | PASS（私有只读联调） | 两个批准业务仓库仅用解压候选 EXE 与绝对路径执行，前后 HEAD/工作区/配置/锁/源码清单摘要一致；私有规则 9+22 条全部 `planned` 保持 `unsupported`，无发布资格；旧锁未改写；私有报告与原始证据仅在私有目录 |
| W19 | PASS | `compatibility matrix/check`；补丁样本变化不改变适配器摘要；系列/能力变化改变摘要；已实测/真实失败/未实测（仅探测）/未实测分开；非法矩阵拒绝 |
| W20 | PASS | 无工具环境默认 auto 完成基础扫描；加入真实批准工具后出现 native 证据与工具版本且 YF-GO-009 计数不重复，源码不变 |

## 版本兼容矩阵（实测与未验证分开）

| 对象 | 本机真实运行 | 证据 | 未验证/阻塞 |
|---|---|---|---|
| Go | 1.22.2（Windows；WSL 运行候选二进制） | `go test ./...`、W05/W06/W07/W17/W18 | 1.23–1.27.x（含 1.26.8/1.26.9/1.27.4/1.27.5）未安装；Go 1.27.x 标记未验证 |
| TypeScript | 无 | — | 5.9、6.0、7.0.x、7.1.x 全部未实测（BLOCKED） |
| Node.js | 24.22.1（版本探测）；pnpm 10.26.2 | `compatibility matrix` 探测、W18 | 18.x/20.x/22.x/26.x 未实测 |
| React/JSX/TSX | 合成 JSX/TSX（无框架运行时） | W01/W08/W10 | 17.x/18.x/19.3 真实构建未验证 |
| Vue SFC | 合成 SFC | W01/W10/W11 | 2.7/3.4/3.5、vue-tsc/TS 配对未验证 |
| Rust/Cargo/Clippy | rustc/cargo/clippy 1.96.0（Windows） | W14、A15、W18（自定义工具链识别） | 1.75/1.80/1.85/1.90/1.95/1.100 与 Xtensa 定制线未实测 |
| GCC/G++ | 15.2.0（MinGW，Windows） | W12、A14、W18（宿主工具不冒充交叉工具） | 8.x/10–14/16.x、Clang 14.x–23.x 与 Xtensa 交叉编译器未实测 |
| 平台 | Windows 11 amd64 全量测试；WSL Ubuntu-24.04 候选二进制冒烟 | accept 日志、`.tmp_overnight/m6_linux_go_test.log` | macOS/arm64 未验证；WSL 缺少 rustc 导致 Linux 全量测试阻塞（Rust 规则夹具无法生成锁） |

## 实际命令与退出码（2026-12-23，Windows 11，GOTOOLCHAIN=local）

| 命令 | 退出码 |
|---|---|
| `gofmt -l cmd internal tests examples`（无输出） | 0 |
| `go test ./... -count=1` | 0 |
| `go vet ./...` | 0 |
| `go build ./...` / `go build -o yofut.exe ./cmd/yofut` | 0 |
| `./yofut.exe docs check` | 0 |
| `./yofut.exe compatibility check` | 0 |
| `yofut-package -root . -out .tmp_overnight/m6-dist -version 0.6.0-dev` | 0 |
| `yofut-package -verify-only -out .tmp_overnight/m6-dist` | 0 |
| 解压候选 EXE（Windows）：`version/rules/init/check --mode basic/auto` | 0 |
| 解压候选 EXE（WSL Linux，中文空格目录）：`version/rules/init/check --mode basic/auto` | 0（`LINUX_SMOKE_OK`） |
| 私有只读联调：两仓 `version/discover/rules` | 0 |
| 私有只读联调：两仓 `doctor --deep` / `verify` | 固件 doctor=2 verify=0；服务 doctor=2 verify=2（真实缺口见私有报告） |
| 私有只读联调：两仓 `check --mode basic/auto/native` 与 `--ci --frozen --format json` | 均 2（缺失实现的强制私有规则与/或工具约束；无发布资格） |
| `pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/accept.ps1` | 见 `.tmp_overnight/accept.log` |

## 候选包（最终）

新候选包目录：`.tmp_overnight/m6-dist/`（旧 `.tmp_overnight/dist/` 未覆盖）。本地产物未签名、版本 `0.6.0-dev`，不具正式发布效力。

| 文件 | 大小（字节） | SHA-256 |
|---|---|---|
| `yofut_0.6.0-dev_windows_amd64.zip` | 4977699 | `eed8b1b561939faa26e57157e5c8cbe7b2ee39b22930404cb4def0f43696b125` |
| `yofut_0.6.0-dev_linux_amd64.tar.gz` | 4879412 | `5c6604802bb55cdf1dd4fb9c74045434e784e335cccaef5f72a17ce021a7b6ea` |

## 未完成、未验证与人工决定项

- 真实 Go 1.27.x（1.27.4/1.27.5）与 1.23–1.26 系列未安装：版本策略模型已单测，真实原生组合标 BLOCKED。
- TypeScript 5.9/6.0/7.0.x/7.1.x、vue-tsc/Vue 2.7/3.x 真实编译与配对未安装：适配器已实现但未真实运行，W09/W10 标 BLOCKED。
- Oxlint、PlatformIO/Xtensa 工具链、Clang/Clang-Tidy、实板未安装；ESP32 目标与自定义 Rust 工具链在私有联调中明确报能力缺口。
- Rust 1.75–1.100 代表线和 edition 2018/2024 未实测；本机仅 1.96.0。
- React 17/18/19 真实构建器、Node 18/20/22/26、pnpm workspace 锁定版本未实测。
- Windows 全量测试与 WSL Linux 候选二进制冒烟通过；WSL 因未安装 rustc 无法执行 Rust 规则夹具的完整 `go test ./...`（记录为环境阻塞，未伪装为通过）。
- 两仓私有规则仍为 `planned`：真实实现需在各业务仓库内维护负向测试与可信执行器，公共仓库不得硬编码私有 ID。
- 正式发布、签名、GitHub Releases/Gitea 发布流程未执行（本任务禁止推送/发布；候选包仅本地测试产物）。

## 终端交互增强（后续增量）

- 新增 `internal/progress` 事件模型（Plan/Target/Engine/Diagnostic/Failure/Capability）与 `internal/console` 渲染层。
- `runner` 通过可选 `Observer` 发出结构化事件，不改变 `Result`/覆盖/退出码语义；`check`/`lint` 文本模式串行流式输出到 stderr，最终分组报告写 stdout；JSON 模式保持单对象、无颜色、无进度。
- 支持 `--color auto|always|never`、`--progress auto|tty|plain|none`、`--group-by rule|file|kind`、`--width auto|N`、`--max-issues N`、`--verbose`、`--quiet`、`--no-color`、`--no-progress`；`--help`、`version`/`rules`/`explain`/`docs`/`init`/`doctor`/`verify`/`discover`/`lock`/`baseline`/`contract`/`compatibility`/`check` 文本输出统一复用调色板，JSON 与非 TTY 保持纯净。
- 宽度感知排版：Windows Console API / Linux TIOCGWINSZ / COLUMNS / 回退 100；CJK 按 2 列；规则级折叠（标题与修复只显示一次，逐条命中紧凑定位并中间省略长路径），file/kind 分组紧凑行；标题/说明/修复/能力提示/覆盖信息均随宽度换行。
- 测试：`internal/console/console_test.go`、`internal/console/width_test.go`（显示宽度、CJK 换行、中间省略、折叠与行宽上限）与 `tests/m6_ux_test.go`（JSON 纯净性、非 TTY 无色、流式行、分组/截断/quiet/非法参数、全命令颜色与 `--width 60` 行宽验收）。

## 断点与下一条动作

- 全部可执行阶段已完成；复验命令：`pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/accept.ps1`（期望 `ACCEPTANCE_OK`，退出码 0）。
- 下一条人工任务：在具备 Go 1.27.x、TypeScript 5.9/6.0/7.x、vue-tsc、PlatformIO/Xtensa、Clang 的独立环境更新 `compatibility/targets.toml` 实测证据并运行矩阵生成器；为两个业务仓库实现私有规则执行器（仅在业务仓库私有开发），然后用新候选包重新进行只读联调。