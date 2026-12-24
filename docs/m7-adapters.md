# M7 语言适配器实现与能力矩阵

> 实现位置：`internal/runner/{gosemantic,nativefacts,tscompiler,clangast,adapterrun}.go`

## 1. 能力矩阵

| 语言 | 适配器 | L1 | L2 | L3 | L4 | 状态 |
|---|---|---|---|---|---|---|
| Go | 内置 `go/packages` + `go/types` | complete | complete | complete（符号/类型/常量/调用目标） | partial（局部调用图边、动态未知边） | 已实现并测试 |
| Rust | `rust.diag` + Cargo Clippy JSON | partial | complete（批准工具） | unavailable | unavailable | L2 已实现；语义适配器走外部协议，未在本机实测真实引擎 |
| C/C++ | 目标 GCC `-fsyntax-only` | partial | complete（目标工具） | Clang AST 辅助 `partial` | unavailable | L2 与上下文已实现；Clang 解析已测试，实机 Clang 未验证 |
| TypeScript/JavaScript | 项目本地 tsc/vue-tsc；内嵌 TS Compiler API | partial/complete | complete（批准本地工具） | Compiler API 适配器 | partial 调用图 | 原生诊断已实现；适配器脚本与版本协商已测试，项目本地真实 TS 端到端未在本机验证 |

## 2. Go 语义适配器

入口：`analyzeGoEngine` → `analyzeGoAt` → `extractGoFacts`。

### 2.1 工程加载

- `go/packages` 加载模式包含 `NeedName|Files|CompiledGoFiles|Syntax|Types|TypesInfo|TypesSizes|Imports|Module`；
- 环境由执行策略 allowlist + `GOPROXY=off`、`GOTOOLCHAIN=local`、`GOFLAGS=-mod=readonly` 构成；
- 项目根存在 `go.work` 时显式设置 `GOWORK=<root>/go.work`，否则 `GOWORK=off`；
- 原始环境 `GOFLAGS` 中的 `-tags` 保留并写入上下文 `buildTags`；
- 支持多模块（`packages.NeedModule`）、replace（模块 Replace 与 go.mod 指令摘要）、GOOS/GOARCH、CGO 标记；
- 统一事实覆盖：测试文件计入 `excludedFiles`；被构建标签/平台约束排除或加载失败的生产文件计入 `unknownFiles` 并写 `tool_limit` 未知边。

### 2.2 上下文摘要

`context` 记录 `modulePath`（可多个）、`goVersion`、`goos/goarch`、`buildTags`、`cgo`、`goWorkDigest`、`replaceDigest`、`configDigest`（主模块 go.mod 内容）、`argumentsDigest`；`ext.go.toolVersion` 记录工具版本。上下文摘要进入执行证据与锁/证据链。

### 2.3 符号/调用/调用图

- 符号：包级函数/类型与方法（接收者类型进入稳定标识，如 `example.com/app.Reader.Expect` 与 `Client.Expect` 不同）；
- 调用：解析标识符、选择器、包限定函数、内置函数；同名方法按接收者类型区分；
- 未知边：接口方法分派、类型参数、函数值/函数字段调用、无法解析调用进入 `unknownEdges`，`Call.Target.Status = dynamic/unresolved`；
- 调用图：以函数为 `from`，解析目标为 `to`；动态目标记录 `to="<dynamic>", status="dynamic"`；包初始化表达式归入 `<package-init>`；
- 条目上限 20,000；触顶后 `resolvedCalls`/`resolvedSymbols` 降为 `partial` 并记录 `tool_limit`。

### 2.4 工具链版本策略

- 解析根 `go.mod`、`go.work` 及各 `use` 模块 `go.mod` 的 `go`/`toolchain` 指令，取最高要求；
- 当前选中 Go 工具主次版本低于要求 → 拒绝执行并记录 `toolchain_mismatch`（执行证据同样记录），提示批准更高版本，不自动下载；
- 目标要求不高于当前工具时正常执行。

### 2.5 失败模式

| 场景 | 行为 |
|---|---|
| Go 工具缺失/未批准 | `auto` 仅 L1 能力；`native` 记录工具故障 |
| 项目要求高于批准工具 | `toolchain_mismatch`；语义能力不可用 |
| 包加载/类型检查失败 | 保留编译诊断；语义能力降为 `partial`/`failed` |
| 动态分派/函数值 | 进入 `unknownEdges` 与动态调用图边 |

## 3. Rust 适配器

- 原生诊断（L2）：`runRustNative` 使用批准 cargo 在隔离副本中运行 `cargo clippy --offline --message-format=json --no-deps`，支持目标/自定义工具链配置，解析 JSON 诊断；
- 事实：`buildRustFacts` 记录适配器 `cargo-clippy`、cargo/rustc 版本、target、edition（解析 `Cargo.toml`）、配置摘要（`Cargo.toml`/`Cargo.lock`/`rust-toolchain.toml`/`.cargo/config.toml`）；能力为 `syntax/nativeDiagnostics complete`，类型/调用/常量/调用图 `unavailable`，未执行时记录 `tool_limit` 未知边；
- 语义适配器（L3）：不内置绑定 rust-analyzer 或 `rustc_private`；通过通用外部适配器协议接入已批准辅助程序。协议、协商、失败分类与合成 Rust 适配器（区分 `app::Reader::expect` 与 `core::option::Option::expect`）已测试。**本机未安装/未验证真实 rust-analyzer 或等价语义引擎，属未验证项。**

## 4. C/C++ 适配器

- 原生诊断（L2）：目标 GCC（compile_commands.json / PlatformIO 环境 / 宿主 gcc）执行 `-fsyntax-only`，不以上述宿主编译器冒充交叉编译器；缺少目标工具时 `auto` 降级、`native` 故障；
- 事实：`buildCFacts` 记录编译器版本/摘要、目标三元组（`-dumpmachine` 或 PlatformIO）、`-std`、宏/include/参数摘要、compile_commands/platformio/board JSON 摘要、环境名；能力为 syntax/nativeDiagnostics（按执行）、target.context（目标已知时 complete）、类型/常量/调用 `unavailable`；
- 覆盖：目标工具未执行时候选翻译单元进入 `unknownFiles` 并说明原因；`tool_limit` 未知边提示常量求值/数组边界能力缺失；
- Clang AST 部分语义（L3）：
  - 规则 require `c/cpp.array.bound_kind`、`c/cpp.constant_evaluation` 或 `c/cpp.receiver.type` 时尝试运行已批准 Clang（`-fsyntax-only -Xclang -ast-dump=json`）；
  - 解析 `VarDecl/FieldDecl` 的 `ConstantArrayType`（`compile_time_constant` + 数值）、`VariableArrayType`（`runtime_value`）、不完整/未知（`unknown`）；
  - 显式记录 `context.ext.cpp.frontendEquivalence = partial`，能力保持 `partial`，发布要求 complete 时阻断；
  - Clang 不可用时只记录 skipped 执行与能力缺口，不伪造语义；
  - 本机无 Clang，未做真实工具端到端验证；AST 解析与叠加逻辑以合成 JSON 测试覆盖。

## 5. TypeScript / JavaScript 适配器

### 5.1 原生诊断

- 项目本地 `typescript`/`vue-tsc` 发现与审批沿用 M6 规则（多版本/子工程/pnpm 链接/包装器拒绝/隔离副本执行）；
- 事实：`buildJSFacts` 记录 tsc/vue-tsc/Node 版本、tsconfig/package/lock 摘要、语言（TS/Vue 存在时为 typescript）；能力 syntax/nativeDiagnostics 按执行结果，类型/调用/常量 unavailable。

### 5.2 TS Compiler API 适配器

- 触发条件：规则 `requires` 中出现 TS/JS 语言的 `call.resolved`、`receiver.type`、`call.graph`、`constant.evaluation` 或 `dataflow.provenance`；
- 运行方式：内嵌 JS 脚本写入系统临时目录，由已批准 Node 执行，加载项目本地 TypeScript（从项目 tools 解析的 tsc 入口推导模块目录）；工作目录为项目根，环境为执行策略 allowlist，超时/输出上限受策略约束；
- 输出：标准 `yofut.facts/v1` 响应包（`AdapterResponse`），包含符号（函数/类/接口/类型/方法）、调用（解析目标/来源/接收者类型）、接口/`any`/函数值调用的动态未知边；条目上限 3,000，触顶降为 partial 并记录 `tool_limit`；
- 版本协商：仅支持 TypeScript 5.x/6.x；7.x 原生架构与更旧版本显式失败（`toolchain_mismatch`），不假设 API 一致；无 Node 时 `runtime_missing`，无本地 TS 时 `tool_not_installed`；
- 事实叠加：语义适配器提供的 complete 能力覆盖原生诊断事实中的 unavailable 项，调用/符号/未知边与上下文摘要合并，保留基础覆盖计数；
- 本机有 Node 24，脚本已通过 `node --check`；未安装项目本地 TypeScript，真实项目端到端执行未验证。

## 6. 通用外部适配器协议

- `runExternalAdapter` 提供标准输入请求、标准输出响应、清单校验、语言/能力协商、执行策略（allowlist、离线、超时、输出上限、进程树）、失败分类与执行证据；
- 支持适配器类型：Rust 语义辅助程序、未来独立语言适配器二进制；
- 适配器必须由显式工具选择批准（路径/摘要），未批准时 skipped + `tool_not_installed`，不执行；
- 合成测试覆盖：成功（Rust Reader/Option expect 区分、执行证据）、协商不支持（`unsupported`）、未批准跳过、适配器显式失败（`tool_crashed`）、损坏输出（`corrupt_output`）、语言不匹配（`protocol_mismatch`）。

## 7. 已知未验证项

| 项 | 状态 |
|---|---|
| 真实 rust-analyzer / 等价 Rust 语义引擎 | BLOCKED / 未验证（仅合成适配器验证协议） |
| 真实 Clang AST 对实际 C/C++ 文件执行 | 未验证（本机无 Clang；合成 JSON 覆盖解析与门禁） |
| 真实项目本地 TypeScript 5/6/7 端到端 | 未验证（本机无项目本地 TS；版本门禁与脚本语法已测） |
| Xtensa 定制 Rust 工具链语义适配器 | 未验证（需项目方提供工具与批准） |
| Linux 平台真实工具矩阵 | 待 CI 环境执行；Windows 本机已执行单测与 Go/Node 相关测试 |