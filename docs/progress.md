# 开发进度记录

更新时间：2026-12-23
当前分支：`dev`  
当前阶段：M0、M1、M1.5、M2、M3、M4、M5 已通过本地验收；M6 混合分析实现与 W01–W20 合成验收见 [m6-progress.md](m6-progress.md)。正式发布与部分依赖外部工具链的验证尚未执行。

## 仓库与工具链核实

- Git 远端：`origin https://github.com/YoFut/Standards.git`，模块名 `github.com/YoFut/Standards`，许可证 Apache-2.0。
- 实际 Go 工具链：`go1.22.2 windows/amd64`，`go.mod` 固定 `go 1.22`，默认离线（`GOPROXY=off`、`GOTOOLCHAIN=local`、`GOWORK=off`）。
- 直接依赖：`github.com/BurntSushi/toml v1.5.0`、`golang.org/x/tools v0.23.0`；业务项目不引入检查器运行时依赖。
- 本机可用外部工具：`gcc`/`g++`（MinGW 15.2，用于 C/C++ 语法与告警检查）、`rustc`/`cargo`/`cargo-clippy` 1.96（Rust 检查）、Node 24/pnpm；WSL Ubuntu-24.04 可运行 Linux 二进制。
- 本机缺失工具：`tsc`/`vue-tsc`、Oxlint、PlatformIO/Xtensa 工具链、Clang/Clang-Tidy、实板设备。
- 完整自动化测试与验收在 `windows/amd64` 与 WSL `linux/amd64` 分别执行并通过；Linux 侧运行 `bash scripts/accept.sh`（含完整 `go test`/`go vet`/构建/打包/中文空格路径冒烟，日志 `.tmp_overnight/accept_linux.log`）。
- 定向 race 检查：`go test -race ./tests -run 'TestA05Go009AliasAndShadow|TestA07ToolAndLoadFailures|TestL01LocalLoadingIsolation' -count=1` 通过（19.12s）。

## 阶段完成情况

### M0　仓库与规则模型（已完成）

- 建立 `go.mod`、`cmd/yofut`、`internal/{config,catalog,runner,report}`、`rules`、`presets`、`fixtures`、`tests`。
- 内嵌资源入口 `assets.go` 使用包相对路径 `//go:embed rules/*/YF-*.toml presets/*.toml fixtures/YF-*`，二进制在项目目录与中文路径外仍可读取目录。
- 62 条公共规则均登记独立 ID（`rules/<类别>/<ID>.toml`），15 个公共预设支持继承、去重、强度合并与继承环检测。
- `rules`、`explain`、`docs generate/check`、`version` 可用；`docs/rules.generated.md` 由规则目录确定性生成，无时间戳与绝对路径。

### M1　最小可运行版本（已完成）

- 实现 `init`、`doctor`、`lint`、`check`、`verify`、`lock --update` 等命令；默认离线加载 Go 包并真实执行 `go/analysis`/`go/types` 检查（YF-GO-001/009）。
- 报告 JSON 单对象输出，含 `coverage`、`diagnostics`、`summary`、`tools`、`lockDigest`、`failures`、`skipped`、`exceptions.hits`、`baseline.hits` 与 `notice`，退出码 0/1/2 语义严格。
- 缺陷、工具缺失、包加载失败与覆盖不足均返回 2，不产生虚假 `passed`。

### M1.5　本地规则加载器（已完成）

- 依据 `docs/local-policy.md` 实现 L01–L06：`.yofut.toml` `[policy] directories` 受控目录、`.yofut/rules|profiles|fixtures` 加载、来源隔离、YF 前缀保护、本地 ID 校验、继承/冲突/降级/发布资格校验。
- 逐段 `Lstat` 与 `WalkDir` 拒绝符号链接、junction、绝对路径、盘符、UNC、`..`、重叠、缺失、空目录、不可读与未知字段；未启用 policy 时不读取 `.yofut/`。
- 本地锁新增 `localSources`（rulesDigest/presetsDigest/fixturesDigest）与 `adaptersDigest`，未启用时保持旧锁格式兼容；移除 policy 触发锁漂移；`lock --update` 显式更新。
- 本地执行器 `local.go.deny-call` 与缺失能力返回 2 的行为经合成夹具验证；公共文档、内嵌目录与二进制不包含本地私有规则或标记。

### M2/M3/M4　规则引擎、证据机制与通用契约（已完成）

- 引擎注册：`base.policy`（6）、`go.types`（16）、`js.ast`（21）、`c.ast`（10）、`rust.diag`（9），全部在 `runner.implementedChecks` 受信注册；`implemented` 声明不能绕过执行注册。
- 公共规则 62 条：60 条 `implemented`，2 条 `partial`（YF-TS-001、YF-TS-003 未覆盖 tsc 编译诊断）；每条规则均有正/反合成夹具并经真实二进制验证。
- 基线/例外：指纹不含行号（规则 + 路径 + 符号 + 规范化行片段），按出现次数匹配；仅 `error` 可基线化，`forbid` 不可基线化/豁免；过期、未匹配、非法记录返回 2；`baseline create/prune` 只读检查外部。
- 通用契约：`yofut contract verify --root ... --manifest ... --expect-version ...` 只读校验 TOML manifest 与向量摘要/大小/版本，不修改预期值。
- 完成 A09–A15、A17 自动化验收；C/C++ 调用本机 `gcc`/`g++ -fsyntax-only` 诊断，Rust 调用本机 `cargo clippy`（临时隔离目录，不写业务源码），JS/TS/Vue/React 采用自研词法与模板分析。

### M5　打包、接入示例与统一验收（已完成本地部分）

- `internal/packaging` 与 `cmd/yofut-package`：交叉构建 `windows/amd64` 与 `linux/amd64`，输出 `yofut_<version>_windows_amd64.zip`、`yofut_<version>_linux_amd64.tar.gz`、`SHA256SUMS`；归档含 `README.md`、`LICENSE`、`THIRD_PARTY_NOTICES.txt` 与可执行程序，校验路径安全、Linux 执行位、摘要一致与禁止合成私有标记。
- `examples/platformio/`：合成 PlatformIO 主机前置检查示例，只调用宿主机 `yofut`，不递归启动完整构建。
- `.github/workflows/` 与 `.gitea/workflows/`：相同检查命令（`go test ./...`、`go vet ./...`、`docs check`），发布工作流依赖完整检查，不含 `continue-on-error`；未推送远端、未触发远程工作流。
- `scripts/accept.ps1`、`scripts/accept.sh`：本地统一验收命令；Windows 解压（中文空格路径）与 WSL Linux 解压/初始化/检查冒烟均通过。

## 规则支持状态

- 总数 62：`implemented` 60，`partial` 2，`planned` 0。
- 引擎分布：`base.policy` 6、`go.types` 16、`js.ast` 21、`c.ast` 10、`rust.diag` 9。
- 夹具：`fixtures/<ID>/hit` 与 `fixtures/<ID>/pass` 覆盖全部 62 条规则；`TestAllRuleFixtures` 对每条规则验证命中与通过。
- 部分实现说明：
  - `YF-TS-001`：已检查实际生效 tsconfig 的 `strict`/`noImplicitReturns` 配置；未调用 `tsc`/`vue-tsc` 检查编译失败（本机未安装）。
  - `YF-TS-003`：已检查非空断言与可疑索引模式；未覆盖 `tsc` 编译期诊断（本机未安装）。

## 验收记录

平台：`windows/amd64`、Go `go1.22.2`；Linux 冒烟在 WSL Ubuntu-24.04。以下验收测试均包含于 `go test ./... -count=1`（退出码 0，日志 `.tmp_overnight/accept.log`）。

| 验收 | 测试 / 命令 | 退出码 | 证据 / 结果 |
|---|---|---|---|
| A01 | `go test ./tests -run TestA01RuleCatalogValidation -v` | 0 | `tests/acceptance_m0_test.go`：规则目录结构、未知字段、重复 ID、非法层级、配置错误退出 2 |
| A02 | `go test ./tests -run TestA02EmbeddedCatalogOutsideRepo -v` | 0 | `tests/acceptance_m0_test.go`：中文路径外运行内嵌二进制 `rules`/`explain` 成功，未知 ID 退出 2 |
| A03 | `go test ./tests -run TestA03DocsGenerateDeterministic -v` | 0 | `tests/acceptance_m0_test.go`：文档生成确定性、人工修改后 `docs check` 退出 2 且不改文件 |
| A04 | `go test ./tests -run TestA04InitIdempotentAndRefuseOverwrite -v` | 0 | `tests/acceptance_m1_test.go`：`init` 幂等、冲突拒绝覆盖、不修改业务源码 |
| A05 | `go test ./tests -run TestA05Go009AliasAndShadow -v` | 0 | `tests/acceptance_m1_test.go`：导入别名、点导入、局部遮蔽与清除后的 YF-GO-009 行为 |
| A06 | `go test ./tests -run TestA06Go001ScopeExclusions -v` | 0 | `tests/acceptance_m1_test.go`：panic/os.Exit/log.Fatal 命中，测试与 `main.main` 豁免 |
| A07 | `go test ./tests -run TestA07ToolAndLoadFailures -v` | 0 | `tests/acceptance_m1_test.go`：工具缺失、损坏包/输出、故障与违规并存返回 2 |
| A08 | `go test ./tests -run TestA08ReleaseAndLockAndLinks -v` | 0 | `tests/acceptance_m1_test.go`：发布资格、锁漂移、降级、越界链接与 `lock --update` 行为 |
| A09 | `go test ./tests -run TestA09BaselineAndExceptions -v` | 0 | `tests/acceptance_m2plus_test.go`：基线行号移动/复制/换新、例外到期、forbid 禁止豁免 |
| A10 | `go test ./tests -run TestA10Transactions -v` | 0 | `tests/acceptance_m2plus_test.go`：事务外 DB 写、别名、条件更新、回滚合成场景 |
| A11 | `go test ./tests -run TestA11TenantIsolation -v` | 0 | `tests/acceptance_m2plus_test.go`：合成租户隔离与查询约束验证 |
| A12 | `go test ./tests -run TestA12SyntheticFrontends -v` | 0 | `tests/acceptance_m2plus_test.go`：React/Vue/Node 合成样本规则验证 |
| A13 | `go test ./tests -run TestA13MjsAndTsCoverage -v` | 0 | `tests/acceptance_m2plus_test.go`：`.mjs` 与 `.ts` 解析覆盖 |
| A14 | `go test ./tests -run TestA14CppRules -v` | 0 | `tests/acceptance_m2plus_test.go`：C/C++ 规则与编译器诊断合成验证 |
| A15 | `go test ./tests -run TestA15RustScopes -v` | 0 | `tests/acceptance_m2plus_test.go`：Rust 测试范围排除、FFI/ABI 边界与告警级别 |
| A16 | `go test ./tests -run TestA16HostFirmwareExample -v` | 0 | `tests/acceptance_m5_test.go`：PlatformIO 示例不递归完整构建 + 宿主机 C 回归；缺 PlatformIO/Xtensa 已明确记录未执行 |
| A17 | `go test ./tests -run TestA17ContractVectors -v` | 0 | `tests/acceptance_m2plus_test.go`：契约单字节篡改、版本不符、缺失文件、未知字段均退出 2 |
| A18 | `go test ./tests -run TestA18PackagingAndTemplates -v` | 0 | `tests/acceptance_m5_test.go`：归档构建/摘要/篡改拒绝/中文空格路径解压运行/权限/标记扫描/CI 模板 |
| L01 | `go test ./tests -run TestL01LocalLoadingIsolation -v` | 0 | `tests/local_rules_test.go`：无配置不读 `.yofut`、来源隔离、非法本地规则拒绝 |
| L02 | `go test ./tests -run TestL02LocalPresetInheritanceAndConflicts -v` | 0 | `tests/local_rules_test.go`：继承/循环/YF 伪造/重复 ID/检查器/降级/发布资格 |
| L03 | `go test ./tests -run TestL03LocalPathAndCommandSafety -v` | 0 | `tests/local_rules_test.go`：绝对路径、链接/junction、重叠、空目录、命令注入拒绝 |
| L04 | `go test ./tests -run TestL04LocalLockLifecycle -v` | 0 | `tests/local_rules_test.go`：本地来源/适配器摘要漂移、移除 policy、旧锁兼容 |
| L05 | `go test ./tests -run TestL05LocalExecutionAndCapability -v` | 0 | `tests/local_rules_test.go`：本地执行器 error/warn、缺失能力退出 2 |
| L06 | `go test ./tests -run TestL06PublicPrivateIsolation -v` | 0 | `tests/local_rules_test.go`：私有标记不进入公共文档、内嵌资源与二进制 |
| 全量规则夹具 | `go test ./tests -run TestAllRuleFixtures -v` | 0 | 62 条规则 hit/pass 夹具全部经真实二进制验证（含于 `go test ./...`） |

### 实际命令与退出码（2026-12-22，Windows 11，GOTOOLCHAIN=local）

| 命令 | 退出码 |
|---|---|
| `gofmt -l cmd internal tests examples`（无输出） | 0 |
| `go test ./... -count=1` | 0 |
| `go vet ./...` | 0 |
| `go build -o yofut.exe ./cmd/yofut` | 0 |
| `./yofut.exe version` / `rules` / `explain YF-GO-009` / `docs check` | 0 |
| 契约自检（`contract verify --expect-version 1`） | 0 |
| `go run ./cmd/yofut-package -root . -out .tmp_overnight/dist -version 0.1.0-dev` | 0 |
| `go run ./cmd/yofut-package -verify-only -out .tmp_overnight/dist` | 0 |
| Windows 解压（中文空格路径）`version`/`rules`/`init`/`check` | 0 |
| Linux 归档解压（WSL，中文空格路径）`version`/`rules`/`doctor`/`init`/`check` | 0（`LINUX_SMOKE_OK`） |
| `pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/accept.ps1` | 0（`ACCEPTANCE_OK`，日志 `.tmp_overnight/accept.log`） |
| `bash scripts/accept.sh`（WSL linux/amd64） | 0（`ACCEPTANCE_OK`，日志 `.tmp_overnight/accept_linux.log`） |

### 本地候选发行包

路径：`.tmp_overnight/dist/`（本地测试产物，未签名，未发布）。

| 文件 | 大小（字节） | SHA-256 |
|---|---|---|
| `yofut_0.1.0-dev_linux_amd64.tar.gz` | 4532945 | `33dfa38d870d7466595267e9c58c8df91fabd9d5971235ebb72298119d3c05e4` |
| `yofut_0.1.0-dev_windows_amd64.zip` | 4625812 | `c3b5fe648f5e1f0e6c3776c53a3c18112ab22d9415602616fc611f2bcf133e96` |

## 未实现规则与未验证项

- 未实现规则：0 条；`planned` 状态 0 条。
- 部分实现（2 条）：YF-TS-001、YF-TS-003 未调用 `tsc`/`vue-tsc` 执行编译诊断（本机未安装 TypeScript 编译器），已在规则元数据 `uncovered` 中声明。
- 工具链缺口：Oxlint、PlatformIO/Xtensa、Clang/Clang-Tidy、实板未安装/连接；A16 仅验证宿主机接入与 C 回归，固件 A/B 构建、ELF/map 对照与实板验证未执行。
- 数据库事务验收为合成内存/桩证据（A10），未连接真实数据库执行回滚；A11 为合成租户隔离测试。
- 前端 React/Vue/Node 为合成静态样本与自研解析验证，未做浏览器 E2E 或真实打包器验证。
- Linux 侧已运行完整 `bash scripts/accept.sh`（含完整测试、vet、构建、打包与冒烟）；CI 模板未推送远端，未实际运行远程工作流。
- 正式发布、签名、GitHub Releases/Gitea 发布流程未执行（本次任务禁止推送与发布）。
- 本地候选包仅供本地测试，版本号固定 `0.1.0-dev`，未签名。

## 阻塞与下一阶段

- 阻塞项：无。
- 下一步可继续任务：安装或接入 `tsc`/`vue-tsc` 后实现 YF-TS-001/YF-TS-003 的编译诊断覆盖，并更新对应 `uncovered` 与规则参考；或补齐 PlatformIO/Xtensa 与真实数据库环境执行 A16/A10 的真实工具链验证。
- 复验命令：`pwsh -NoProfile -ExecutionPolicy Bypass -File scripts/accept.ps1`（期望输出 `ACCEPTANCE_OK`，退出码 0）。