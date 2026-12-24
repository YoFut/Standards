# 开发接口约定

M6 新增的模式、工具探测、锁与报告契约已实现，规范见[混合分析设计](m6.md)，进度与未验证项见[m6-progress.md](m6-progress.md)；下文保留既有接口基线并补充 M6 实际契约。

## 文件和信任边界

- rules/<类别>/<ID>.toml 为迁移后的规则源。presets/*.toml 组合规则，业务仓库的专用预设按[本地加载契约](local-policy.md)解析，公共发布不内嵌。配置仅引用内置检查器 ID，不能定义 shell 命令。插件、工具和批准摘要来自受保护版本，不从 PR 加载可执行插件。
- 项目根目录使用 .yofut.toml 与 .yofut.lock。锁文件用 JSON，含 schema、CLI 版本、规则目录 SHA-256、预设与配置摘要、工具版本及各平台允许的摘要；显式启用本地规则时另含 `localSources`（各本地根规则/预设/夹具摘要）与 `adaptersDigest`，未启用时保持旧格式兼容。摘要计算基于排序后的相对路径和内容，文本统一 LF，无时间戳、绝对路径或本机缓存名。排除锁文件自身。锁用于复现，可信来源由发布渠道另行验证。
- 路径相对项目根，输出统一为 /。拒绝绝对 include、.. 越界和指向外部的链接。跨仓只允许操作者显式提供的第二根目录，配置不得自行扩大访问范围。机密文件不进入报告，检查器不打印环境变量和原始凭据。

### 规则样例

~~~toml
schema = 1
id = "YF-GO-009"
title = "服务代码不直接打印"
languages = ["go"]
severity = "warn"
status = "implemented"
scope = "production"
engine = "go.types"
check = "go.direct-print"
reason = "直接打印绕过统一日志处理"
remedy = "改用项目批准的结构化日志"
positive = "fixtures/YF-GO-009/hit"
negative = "fixtures/YF-GO-009/pass"

[params]
symbols = ["fmt.Print", "fmt.Printf", "fmt.Println"]
~~~

样例描述 M1 完成后的状态。status 可取 planned、partial、implemented。后两种必须提供正反夹具，partial 还须列出未覆盖条件。规则级别为 forbid、error、warn、off。ID 唯一，格式为组织前缀、类别、三位数字。禁止同一文件多个规则或未登记 engine。positive 为应命中，negative 为应通过。

### 预设与业务配置

~~~toml
# presets/starter-go.toml
schema = 1
name = "starter-go"
extends = []
rules = ["YF-GO-001", "YF-GO-009"]
release = false
~~~

~~~toml
# .yofut.toml
schema = 1
extends = ["starter-go"]

[project]
name = "demo"
include = ["**/*.go"]
exclude = ["vendor/**"]

[rules]
"YF-GO-009" = "warn"
~~~

** 匹配零到多级目录，根目录 main.go 必须命中。规则覆盖表只调级别，不替换检查器。冻结模式下配置变动先报漂移，显式重新生成锁后再运行。例外和基线的语义按 policy.md，文件名为 .yofut.exceptions.toml 与 .yofut.baseline.json；`baseline create/prune` 已实现，普通 check 只读应用基线并按指纹出现次数匹配，禁止基线化 forbid/tool 故障。`[policy] directories` 本地加载器按 local-policy.md 已实现。

## M6 多工程配置与报告（已实现）

- 配置 `schema = 2`：`[workspace] name/extends` 与 `[[projects]] name/root/kind/extends/include/exclude/[projects.toolchain]/[projects.rules]`；相对 root 不得越出工作区，拒绝盘符/UNC/`..`/符号链接/junction；未声明 toolchain 的工具按 `auto`。
- 锁：schema 1 旧锁保持既有精确语义与字段；schema 2 锁增加 `strategy`（`range` 规范化为系列策略摘要，补丁变化不改锁；`exact` 固定工具版本与平台摘要）、`targets`（名称/路径/类型/预设/范围/规范化 toolchain/策略摘要）、`toolPolicies`、`capabilitiesDigest`；`lock --update --strategy range|exact` 显式写入或迁移，差异输出包含 schema 变化；`--release --frozen` 仅允许精确锁或旧 schema 1 锁。
- 分析模式：`--mode basic|auto|native`（`check` 默认 `auto`，`lint` 默认 `basic`）；`basic` 零外部进程/零网络/零业务写入且不探测工具；`auto` 先基础后可选批准原生增强（缺失可选项单列，不伪造通过）；`native` 强制所选规则需要的原生能力，已启动工具失败保留基础结果并返回 2。
- 位置参数：`check PATH` 或 `check --root PATH` 二者互斥；PATH 为目录时按工作区/项目发现，为文件时仅扫描该文件且不扩大配置作用域；`--project NAME` 仅检查指定目标，不允许与 `--release` 组合；`--timeout <秒>` 为单目标执行超时。
- 报告 JSON 保留 `schema=1`、`mode`、`coverage/diagnostics/failures/skipped/tools/lockDigest/notice` 等旧字段，新增 `analysisMode`、`projects`、`targets`、`resolution`、`capabilities`、`evidence`；失败与覆盖带稳定原因码（`parse_error`、`no_matching_files`、`unsupported_rule`、`tool_not_installed`、`version_conflict`、`tool_crashed`、`tool_timeout`、`coverage_missing`、`config_error`、`lock_drift` 等）；证据区分 `builtin`（语法级）与 `native`（编译/类型级）。
- 命令新增：`discover`（只读声明性发现，输出目标/归属/判据/冲突）、`doctor --deep`（共享执行计划、Go 最小加载与工具诊断协议）、`compatibility matrix|check`（矩阵生成/校验，不联网）。

## CLI

| 接口 | 必需行为 |
|---|---|
| yofut version | 输出工具、内嵌规则版本和平台 |
| yofut init --preset starter-go | 在指定根生成配置与锁。已有不同内容时拒绝覆盖，不运行安装 |
| yofut doctor | 检查工具可用性、版本、文件覆盖和目标环境，不自动下载 |
| yofut rules | 列出最终等级、预设来源、实现状态和检查器 |
| yofut explain YF-GO-009 | 输出规则原因、修复方式、命中与通过示例 |
| yofut verify | 校验配置、锁、预设、例外和适配器可用性 |
| yofut lint | 仅快速静态检查，报告不具发布资格 |
| yofut check | 执行所选预设全部要求，starter 可验收但不能发布 |
| yofut check --ci --frozen --format json | 离线、无交互、严格锁定，输出单个 JSON 对象 |
| yofut check --release --frozen | 强制完整发布证据，拒绝 starter、缺失强制项及仅快速报告 |
| yofut docs generate / yofut docs check | 分别生成参考页、只读核验生成结果 |
| yofut baseline create / yofut baseline prune | 显式生成待审记录、仅移除消失项，普通运行不得写回 |
| yofut contract verify --manifest <相对路径> | 只读校验通用契约与黄金向量摘要，拒绝版本不符/缺证据/篡改，不自动更新预期 |
| yofut lock --update | 显式生成锁差异，不更新业务工具链或安装包 |

全局参数 --root 指定工作根，默认当前目录。--format 支持 text 和 json。文本模式新增终端交互参数：`--color auto|always|never`（默认 auto，遵循 NO_COLOR/FORCE_COLOR/TERM=dumb/CI）、`--progress auto|tty|plain|none`（默认 auto；TTY 动态行实时显示任务百分比、经过时间、当前目标/引擎与文件/包级子阶段，不使用进度条；非 TTY/CI 每阶段一行并以 10 秒心跳回显，JSON 模式始终关闭）、`--group-by rule|file|kind`（默认 rule；错误/阻断先于警告）、`--width auto|N`（默认 auto 读取终端列数，CJK 宽度 2，回退 100）、`--max-issues N`（0 不截断）、`--verbose`（实时逐条诊断并取消截断）、`--quiet`（仅错误/故障与摘要）、`--no-color`/`--no-progress`。默认 rule 分组为规则级折叠（规则标题/修复只显示一次，逐条命中为紧凑定位行，长路径中间省略），file/kind 分组使用紧凑行；帮助与各文本子命令统一使用调色板，JSON 与非 TTY 默认无色。流式进度与诊断计数写 stderr，最终文本报告写 stdout；JSON 模式 stdout 仍为单个 JSON 对象且不混入 ANSI 或进度。--ci 不改变 warn 级别。退出码 0 表示所请求检查成功，可含警告；1 表示规则违反；2 表示调用、配置、锁、覆盖、工具或内部故障。优先级 2 高于 1 高于 0。示例与 CI 应调用编译后的程序验证退出码，go run 可能改变退出码。

### JSON 报告样例

~~~json
{
  "schema": 1,
  "mode": "check",
  "releaseEligible": false,
  "exitCode": 0,
  "coverage": [
    {"id":"YF-GO-001","state":"passed","files":1},
    {"id":"YF-GO-009","state":"findings","files":1}
  ],
  "diagnostics": [
    {
      "id":"YF-GO-009",
      "severity":"warn",
      "path":"service.go",
      "line":8,
      "column":3,
      "symbol":"Serve",
      "message":"服务代码不直接打印",
      "remedy":"改用批准的结构化日志",
      "engine":"go.types"
    }
  ],
  "summary":{"forbid":0,"error":0,"warn":1,"failures":0}
}
~~~

位置从 1 开始，列统一为 UTF-8 字节位置，适配器转换 UTF-16 等原始坐标。缺少位置的全局诊断省略位置字段。按路径、行、列、ID、符号排序。JSON 模式 stdout 不混入日志。完整报告另含工具版本、锁摘要、失败原因、跳过项、例外与基线命中计数。coverage 状态为 passed、findings、failed、skipped、unsupported、not_applicable。仅完整 release 模式且所有强制证据满足才可将 releaseEligible 设为 true。

## 检查器调用约定

1. 加载规则和目标文件，构建不可变执行计划。按工具、工作根和目标合并调用，避免每条规则启动一次编译器。
2. 原生适配器接收 context、目标、已批准可执行文件及参数数组。用独立进程和超时，禁止 shell 拼接。以限量输出解析结构化结果，截断、解析失败、启动异常和超时一律为工具故障。
3. 只在已知的工具退出码与完整诊断一致时映射为规则违反。未知错误不可当作 warn。保留已有项目编译错误和原生拒绝项。不能因为只识别部分原生规则就吞掉其他编译失败。
4. 不可信源码的编译、构建脚本、测试须在隔离的无生产秘密环境执行。静态检查不得隐式运行仓库脚本。完整检查调用事先审阅和锁定的测试入口，写入隔离缓存或临时副本。
5. 路径归一、诊断去重、基线与例外匹配后输出。重复结果按同一语法位置及规则去重，不同位置不得合并。工具故障同时保留已收集的违规。

## M6.1 本地工具、facts-v1 与嵌入式工具链

### 信任审批与工具发现

- `.yofut.trust.json`（schema=1）保存 `tools[{name,path,digest,version?}]` 与 `collectors[{name,digest}]`；摘要格式为 `sha256:<64 hex>`，文件严格 JSON（拒绝未知字段/尾随内容）。工具审批绑定 `EvalSymlinks` 后的真实路径与文件内容摘要，路径或摘要变更必须重新审批。
- 命令：`yofut trust list [--format json]`、`yofut trust approve-tool <名称> <路径>`、`yofut trust approve-collector <名称> <sha256:摘要>`、`yofut trust revoke-tool <名称> [路径]`。`trust list` 文本模式带颜色，JSON 模式纯净。
- Go 工具优先级：配置显式精确策略 > 已批准 `golang.org/toolchain@v*/bin/go[.exe]` 缓存 > 系统 PATH。缓存根来自 `GOMODCACHE`、`GOPATH/pkg/mod` 或受信 PATH go 的 `go env GOMODCACHE`；只枚举匹配当前 `GOOS/GOARCH`、完整稳定版本且名称规范的目录，未批准候选只报告不探测，目录版本与真实 `go version` 不一致或链接越界拒绝。auto 策略默认限定在项目 go 下限/toolchain 建议系列内选择最高稳定补丁，跨系列隐式升级拒绝；显式精确/系列策略优先，错误时不静默回落。全程 `GOPROXY=off GOTOOLCHAIN=local`，不下载。
- TypeScript 本地发现：从目标根向工作区根查找 `node_modules/typescript`（支持 pnpm 链接真实路径），解析 package.json `bin.tsc` 真实入口，拒绝 `.cmd/.bat/shell` 包装器与脚本包装器；区分 TS 5/6 与 7 诊断格式；JS 入口通过 node 运行时执行，原生入口校验 PE/ELF/Mach-O 魔数。未批准只报告候选（`resolution.status=unapproved_candidate`），批准绑定真实入口路径与摘要；`package.json` 的 TypeScript 约束（精确/同系列/主版本）不可被 PATH 旧版本悄悄替代。
- 环境隔离：所有探测与执行带超时、输出上限与离线最小环境；超时/取消时终止整个进程树（Windows `taskkill /T /F`，Unix 进程组），隔离临时副本与缓存执行后清理。

### 执行证据与报告字段

- `report.executions[]`：`tool`、`operation`、`requestedMode`、`actualMode`、`toolVersion`、`toolDigest`、`runtime`/`runtimeDigest`、`entry`、`source`、`toolchainTarget`、`files`、`startedAt`/`finishedAt`/`durationMs`、`exitCode`、`parseStatus`、`validDiagnostics`、`failureCode`、`reason`。`parseStatus` 区分 `ok`/`ok_zero`/`diagnostics`/`partial_failure`/`skipped`/`timeout`/`output_limit`/`corrupt_output`/`crashed_empty`/`failed`/`invalid_json`。
- `report.coverage[].category` 取值 `planned`/`partial`/`not_executed`/`execution_failed`/`violation`/`passed`；`summary` 新增 `violations`、`planned`、`partial`、`notRun`、`executionFailed` 独立计数，文本详细与 JSON 使用同一组计数。
- `report.degraded[]` 记录 auto 模式可选增强缺失时的降级；`report.observations[]` 记录 PlatformIO/Rust 环境与工具链树；`report.warnings[]` 为聚合工具链警告（同一目标/引擎/标题仅输出一次）。
- 报告在 Finalize 前对完全重复的故障、覆盖、诊断、跳过项、降级与执行记录去重；默认文本按规则折叠并提示展开命令，JSON/`--verbose` 保留全部位置。

### facts-v1 本地规则契约

- 本地规则保留 schema=1 与 check/engine/severity/scope，扩展 `[params]`：`evaluator = "facts-v1"` 仅允许本地来源；公共规则使用 evaluator 会被拒绝。`params` 仅接受 `evaluator`、`cases`、`assertions`/`assertions_json`，其余键拒绝。
- `params.cases` 非空唯一场景数组（上限 256）；`params.assertions` 非空表数组（每项仅 `case,field,op,value`），或等价的 `params.assertions_json = '''[...]'''` JSON 字符串（两者互斥，私有规则兼容形式）；`op` 为 `eq/ne/le/ge/same/different`；`eq/ne` 值为布尔/字符串/有符号 64 位整数；`le/ge` 值必须为有符号 64 位整数；`same/different` 值为同记录字段名。每个场景至少一条断言。浮点、隐式转换、未知操作一律拒绝。
- 夹具：`positive/negative` 必须指向 `fixtures/<ID>/hit` 与 `pass`，目录内 `facts.json` 仅用于离线自测；`yofut facts verify [--rule ID]` 校验命中夹具产生命中且证据完整、通过夹具无命中且证据完整，并输出规则 ID/场景/字段。生产执行绝不读取夹具。
- 输入 JSON：`{"records":[{"case":"sample","actual":1}]}`；严格限制大小 1 MiB、深度 16、记录 10000、字符串 4096、节点 200000；重复键、浮点、整数溢出、错型、缺字段、未知场景、缺必需场景、未知操作均记为证据不完整，保留其他已发现命中。
- 生产证据文件：`.yofut/evidence/<规则ID>.json`，schema=1，字段：`rule`、`ruleDigest`（本地规则 TOML 的 sha256）、`collector`+`collectorDigest`（必须由 `trust approve-collector` 批准）、`project`/`target`、`sourceDigest`（目标匹配源码集合的稳定摘要）、`tool`+`toolDigest`、`scenarios`（必须覆盖全部 cases）、`artifact{path,digest}`（必须位于 `.yofut/evidence/artifacts/`，不得引用 fixtures，真实路径/摘要匹配）、`facts`。任何字段缺失/错型/过期/不匹配/越界/未批准采集器/缺少证据都使证据不完整：覆盖状态为 `partial`，必需规则产生 coverage 故障并阻断；命中仍保留。证据目录摘要写入锁文件 `evidenceDigest`，变更导致冻结检查漂移，必须显式 `lock --update`。
- 解释器、证据验证与来源适配分离；`internal/facts` 不执行规则代码、不访问网络、不读取夹具。

### 配置扩展：隔离 Rust/嵌入式工具链

- schema 2 支持工作区级 `[toolchains.<name>]`（`name` 为 `rust`/`gcc`/`clang`），字段：`provider`、`channel`、`target`、`path`、`rustup_home`、`cargo_home`、`allow_custom`（严格解码；schema 1 拒绝该表）。`rustup_home`/`cargo_home` 必须为工作区内安全相对目录（拒绝 `..`、绝对路径、符号链接），`path` 为工作区相对或绝对显式工具链路径；工具链配置纳入 schema 2 配置摘要。
- Rust 分类：官方稳定版本（`1.95.0` 同系列兼容）、官方通道 `stable` 解析实际版本、自定义别名（如示例 `custom-esp-1.90.0.0`）需 `allow_custom = true` 且显式批准，定制目标需 `rustc --print target-list` 或 `lib/rustlib/<target>` 能力验证；beta/nightly/未知通道拒绝。实际工具链从 `<rustup_home>/toolchains/<匹配目录>/bin` 解析真实 `rustc/cargo/cargo-clippy`，校验路径不越界、摘要与 `trust approve-tool rustc/cargo/clippy` 批准；未批准只警告不执行。执行时注入项目隔离 `RUSTUP_HOME`、`CARGO_HOME`（未配置时临时目录）、`RUSTC` 与工具链 `PATH`，传递 `--target`，不调用 rustup 下载。
- PlatformIO：完整解析 `platformio.ini`（`[platformio] default_envs`、`[env]` 全局、`extends` 继承与环拒绝、多行 `build_flags`/`build_unflags`、`platform_packages`、`framework`）、`boards/<board>.json`（项目与 PlatformIO 核心/包目录）、`build.mcu`/`variant`/`extra_flags`。内置常见 MCU 映射：ESP32→`xtensa-esp32-elf`、ESP32-S2→`xtensa-esp32s2-elf`、ESP32-S3→`xtensa-esp32s3-elf`、ESP32-C3/C6/H2→`riscv32-esp-elf`（另适配 STM32/RP2040→`arm-none-eabi`、AVR）。
- 交叉编译器优先级：用户显式 `[toolchains.gcc].path`（失败不回退）> 可信 `compile_commands.json`（编译器路径须真实路径+摘要批准）> 项目 `platform_packages` > `PLATFORMIO_PACKAGES_DIR` > `PLATFORMIO_CORE_DIR/packages` > `~/.platformio/packages` > 系统 PATH。候选必须验证 `--version`、`-dumpmachine` 目标三元组（以实际输出为权威，不凭文件名）、真实路径不越界与摘要批准；未批准只报告并聚合警告。
- PlatformIO 编译参数：按环境注入框架头文件目录（Arduino `cores/<arch>`、`variants/<variant>`、`libraries/*[/src]`、SDK include；ESP-IDF `components/*/include` 及二级 include）、项目 `include`/`src`、安全 `build_flags`（`-D/-U/-I/-isystem/-std/-m/-W/-f` 白名单，拒绝 `@`、`-fplugin`、`-specs`、`-o`、`-MF` 等危险参数）、`build_unflags` 移除、board `extra_flags` 与框架宏（`ARDUINO`、`ESP_PLATFORM`、`CONFIG_IDF_TARGET_*`、`PLATFORMIO`）。缺失框架包时不执行裸语法编译，避免大量缺失头文件误报。
- 未批准交叉编译器在 auto 模式保留基础分析并输出一次聚合警告：`已发现 <MCU> 交叉编译器，尚未批准` 与 `影响 N 个翻译单元，已使用基础分析`；native 模式报告工具根因并阻断。终端树按工程显示 PlatformIO/Rust 环境、MCU、架构、工具链、Channel/Target/Provider。


## M6.2 本地分析计划与嵌入式复验

- 计划契约：本地策略根 `plans/<ID>.json`（schema=1，仅同来源、同 ID、facts-v1 规则）。严格解析（≤1 MiB、深度 32、步骤 ≤256，拒绝未知字段/重复键/浮点/危险 glob）：`include` 非空且只能缩小目标范围；`steps` 非空，每步固定 `op/cases/args/outputs`；所有规则场景不重不漏分派一次；`outputs[case]` 字段集合精确等于该场景断言字段与 `same/different` 右字段并集；空 `cases` 表示补充静态检查（违规直接关联原规则 ID）；`example` 仅允许 path/hit/pass 字符串且不参与生产执行。
- `byCase` 文件分组既支持单个相对 glob 字符串，也支持字符串数组（同一场景合并多个模块路径）；`symbol.forbid` 无 `counters` 时 `byCase` 数组仍表示符号模式。
- 受限操作：`call.argument`、`call.exempt`、`symbol.exempt`、`symbol.forbid`、`module.edges`、`graph.reachable`、`flow.cast`、`flow.sinks`、`flow.dominates`、`flow.parser`、`flow.guard`、`flow.lifecycle`、`flow.mapping`、`abi.signature`、`artifact.digest/layout/image/link`、`evidence.bound`。不支持的操作/参数/证明能力显式失败；空对象集、未知调用链、缺失批准清单/基线/谓词不得填 0 通过，可信命中仍保留。
- 批准输入清单：`<policy root>/inputs/manifest.json`，schema=1，`inputs[{name,path,digest,kind}]`；路径须为工作区内普通文件且摘要真实匹配；`kind` 区分 `elf/map/csv/json/manifest/digest-manifest/files/text`。产物操作只读取该清单批准的文件；`baseline=approved`、`allowlist`、批准入口集合等按名称引用清单或 `<ruleID>-baseline`。
- 证据与缺口：缺文件 `evidence_missing`、文件/记录损坏 `evidence_corrupt`、采集器未批准 `collector_unapproved`、规则/源码摘要过期 `evidence_expired`、路径/摘要/结构非法 `evidence_invalid`、缺批准输入 `input_missing`、缺基线 `baseline_missing`、空作用域 `scope_empty`、未知边 `unknown_edges`、守卫不可证明 `guard_unproven` 等；覆盖层保留顶层 `evidence_incomplete` 兼容值，原因文本与 failure `reasonCode` 给出具体码。文件级缺口每规则聚合一次，不逐场景级联；缺场景时保留其他可信场景命中；缺失/不可信证据绝不对空输入求值。
- 锁与迁移：`localSources[].plansDigest` 覆盖 `plans/*.json` 相对路径与内容（无计划省略以兼容旧锁）。旧锁缺 `plansDigest` 或计划变化时：冻结/发布阻断；普通检查提示待迁移、仍执行诊断、标记不可发布且不改写锁；删除/替换计划同样纳入校验；`lock --update` 显式迁移。
- 执行与缓存：每目标一次 facts/plan 进度组、一次源码摘要；目标快照内按路径缓存词法/调用解析，规则结果按 ID 独立；文本默认按原因码聚合缺失证据故障；`--verbose`/JSON 保留拒绝明细与全部独立规则状态。
- 工具候选：`report.resolution[]` 新增 `candidateCount/eligibleCount/rejectedCount/nextStep`，未批准缓存候选项以元数据登记但不探测不执行；文本默认每工具一条候选摘要，拒绝路径仅在 `--verbose`/`doctor --deep`/JSON 展开；能力进度事件键为 工程/目标/工具/能力/状态/原因，重复事件抑制。
- PlatformIO 扩展：支持 `[platformio] boards_dir`（工作区内安全目录）、`${env.X}`/`${section.key}`/`${platformio.X}`/`${this.X}` 变量展开（循环与未解析单列警告）、列表变量展开；多环境均在观测树分别报告；`board_build.mcu` 与开发板 `build.mcu` 冲突单列并按显式覆盖；`build_flags` 列表变量按空白展开。
- Rust/嵌入式证据：项目 `rust-toolchain.toml`、`rust/.cargo/config.toml` 的 target 与 `.tools/rustup`、`.tools/cargo` 可自动发现为项目隔离候选（自定义别名仅在工具真实路径+摘要获 `trust approve-tool` 后执行，未批准只报告）；`clippy-driver` 存在时同样核验真实路径与摘要；`report.executions[]` 新增 `args/includes/macros`，GCC 证据记录实际 `-dumpmachine`、编译参数、包含目录与宏；缺失生成头单独分类 `missing_generated_header`。

## M6.3 分阶段检查与证据

- 阶段：默认 `check` 为 `static`；`--ci` 增加显式 `ci` 步骤；`--release` 优先于 `--ci` 且执行全部步骤；单独 `--frozen` 不提升阶段。`--mode basic/auto/native` 与阶段正交（basic 零子进程；release 拒绝 basic 与 `--project`）。
- 阶段声明：本地策略根可选 `stages.json`（`{"schema":1,"rules":{ID:[{op,cases,stage}]}}`）严格覆盖同来源计划；schema 2 计划支持步骤内联 `stage`；禁止同一规则双写。默认推断：调用/符号/依赖图/数据流/ABI/源码检查为 `static`；`evidence.bound`、`artifact.layout/image/link` 为 `release`；`artifact.digest` 仅当批准清单条目均明确为仓内冻结源码或规则清单时进入 `static`。
- 锁：`localSources[].stagesDigest` 覆盖 stages.json 与 schema 2 内联阶段；旧锁仅缺该摘要时普通检查提示迁移而冻结拒绝，绝不自动改写。证据目录摘要只在 release 阶段计算。
- 报告：新增 `stage`、`stageCounts{rulesActive,rulesDeferred,stepsActive,stepsDeferred}`；`coverage[]` 增加 `stage`、`activeSteps`、`deferredSteps` 与逐步 `steps[{index,op,cases,stage,state,reason}]`；全延期规则状态为 `deferred`，不计入 passed/partial/notRun/failure，不触发 `YF-BASE-003`。阶段计数与逐规则/逐步骤守恒。
- 惰性读取：延期的证据、ELF/MAP/布局与批准输入不 stat、散列、解析、校验或枚举；活动场景才创建 facts.Spec 子集并求值；不可信/缺失证据不对空输入求值。
- 语义边界：未知动态边、接口动态分派、无法解析的 ISR 回调等日常保留 `partial` 与一次风险提示（`unknown_edges`/`unknown_edges_partial`/`guard_unproven` 等稳定码），发布要求补足并阻断。
- 调用图与嵌入式：Go 入口按构建标签、包路径、接收者解析，裸调用优先非方法函数；ISR 支持属性、`attachInterrupt`、`attachInterruptArg`、`gpio_isr_handler_add`、`esp_intr_alloc` 实际回调参数与 Rust 注册点；无入口不得假通过。Rust `::` 与点号只合并同位置同对象，C++ `new` 与 Rust 构造器分离。
- 退出码与发布资格：必需执行故障或发布完整性缺失为 2；否则 forbid/error 为 1；其余为 0。非发布报告 `releaseEligible` 恒为 false；发布退出 0 当且仅当 `releaseEligible=true`；基线命中、partial 声明规则、未批准工具、非精确锁、缺必需步骤分别给出阻断原因。
- 证据命令：`yofut evidence list --format json --root <绝对路径>` 只读输出 `schema=1` 与 `requests[{rule,ruleDigest,sourceDigest,project,target,planDigest,scenarios}]`，摘要来自真实解析且不读取证据；`status` 区分 `deferred/missing/unapproved/expired/artifact_missing/unbound/invalid/verifiable`；`verify` 只读并复用发布退出码。发布要求原始观察记录 `.yofut/evidence/artifacts/` 含 `request`（逐字段绑定 rule/ruleDigest/sourceDigest/project/target/planDigest/scenarios）并与证据包 `facts` 一致；拒绝替换、重复字段、夹具/越界链接、跨环境复用、过期结果与未批准工具/采集器。旧格式可读取但缺强绑定为 `evidence_unbound`，不得获得发布资格。
