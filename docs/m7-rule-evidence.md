# M7 规则最低证据模型与双状态门禁

## 1. 规则字段

在现有规则 TOML 上新增可选字段：

```toml
requires = ["rust.call.resolved", "rust.receiver.type"]
requires_any = ["rust.receiver.type", "cpp.constant_evaluation"]

[fallback]
default = "candidate"       # candidate | unknown | skip | not_applicable
syntax = "candidate"
basic = "candidate"
auto = "candidate"
native = "candidate"
release = "candidate"

[on_missing]
basic = "unknown"           # unknown | candidate | skip | not_applicable | partial | block
auto = "partial"
native = "partial"
release = "block"
```

校验规则（`internal/catalog/evidence.go`）：

- 能力标识必须可由 `factsproto.ParseCapabilityID` 解析，拒绝未知标识、空项、首尾空白与重复；
- `requires` 与 `requires_any` 可同时存在；逻辑为：`requires` 全部满足且（若 `requires_any` 非空）至少一项满足；
- 声明 `fallback` 或 `on_missing` 时必须同时声明能力要求；
- 枚举值严格校验；
- 未声明能力要求的旧规则保持原行为。

## 2. 判定算法

1. 无能力要求的旧规则：按原引擎判定，报告 `evidenceLevel = legacy-syntax` 或 `legacy-evidence`。
2. 计算能力状态：按规则语言前缀与引擎能力/事实解析；证据不足时：
   - `on_missing.release`（`release` 阶段）或模式对应动作；
   - `block`：规则判定 `unknown`，产生 `capability_missing` 故障 → 发布退出码 2；
   - `candidate`：有低层命中则保留为候选诊断，否则 `unknown`；
   - `unknown`/`partial`：保留已发现信号？不，未确认证据下不输出确认诊断；有低层命中且模式 `fallback` 为 `candidate` 时升级为候选；
   - `skip`/`not_applicable`：覆盖状态标记为相应未执行。
3. 证据满足：有诊断 → `violation`，否则 `pass`；分析状态 `complete`。
4. 证据缺失时报告 `verdict/analysisStatus/requiredEvidence/missingCapabilities/evidenceLevel/reasonCode=capability_missing`。

发布资格额外条件：所有声明能力要求的规则 `analysisStatus == complete`；覆盖 `unknownFiles == 0`；不存在 `unknown/candidate` 判定；无故障。

## 3. 双状态报告字段

覆盖项（`report.Coverage`）新增可选字段：

| 字段 | 含义 |
|---|---|
| `verdict` | `pass/violation/candidate/unknown/not_applicable/waived` |
| `analysisStatus` | `complete/partial/unsupported/toolchain_mismatch/untrusted/failed` |
| `requiredEvidence` | 规则声明的必需能力 |
| `evidenceLevel` | `complete/candidate/insufficient/legacy-syntax/legacy-evidence/declared` |
| `missingCapabilities` | 缺失能力及状态 |
| `evidenceCoverage` | `{discoveredFiles, analyzedFiles, unknownFiles}` |

诊断新增可选 `verdict: "candidate"`。

顶层新增（仅当存在双状态数据时输出，旧报告不出现）：

- `verdictCounts`：`pass/violation/candidate/unknown/notApplicable/waived`；
- `executionStatusCounts`：`complete/partial/unsupported/toolchainMismatch/untrusted/failed`；
- `analysisStatus`：按目标的各能力状态与原因。

`summary` 新增 `candidate/unknown`；候选诊断不计入 `forbid/error`，不影响退出码 1。

## 4. 能力来源

| 引擎/适配器 | 可声明能力 |
|---|---|
| `go.types` + 批准 Go 工具 | syntax/typeInformation/resolvedSymbols/resolvedCalls/constantEvaluation complete；nativeDiagnostics complete；callGraph partial；target.context complete；dataflow unavailable |
| `go.types` basic | syntax complete；其余 unavailable/unsupported |
| `rust.diag` 原生 Clippy | syntax/nativeDiagnostics complete；类型/调用/常量/调用图 unavailable |
| `c.ast` 目标 GCC | syntax/nativeDiagnostics complete；target.context 由目标三元组/PlatformIO 决定；类型/常量 unavailable |
| Clang AST 适配器 | syntax complete；typeInformation/constantEvaluation partial（`ext.cpp.frontendEquivalence=partial`） |
| `js.ast` 原生 tsc/vue-tsc | syntax/nativeDiagnostics complete；类型/调用 unavailable |
| TS Compiler API 适配器 | 在 5.x/6.x 且执行成功时提供 typeInformation/resolvedSymbols/resolvedCalls/constantEvaluation complete；callGraph partial |
| facts-v1 / 本地计划 | syntax 按完整度 complete/partial；图/流步骤可保守声明 callGraph/dataflow partial；evidence.bound 由已加载且完整的生产证据决定 |

## 5. 与 facts-v1/计划兼容

- 旧规则无需 `requires`；`facts-v1` 旧规则证据级别推导为 `legacy-evidence`；
- 新规则可声明 `requires`，包括 `evidence.bound`、`syntax.ast`、`call.graph`、`dataflow.provenance`；
- 计划规则能力按步骤类型保守推导，不把静态结构分析宣称为完整类型语义；
- 例外与基线只影响违规豁免/基线计数，不能绕过能力判定与发布阻断。

## 6. 规则质量契约

新规则提交应包含：

1. 正例（命中）与通过例夹具；
2. 近似负例（同名不同接收者、改名、等价写法、局部遮蔽、构建标签/宏差异）；
3. 缺失能力用例：工具未批准/版本不匹配/未知边/部分覆盖 → `candidate/unknown/partial/block`，不得 `pass`；
4. 变形测试：语义等价重构结果不变；
5. 误报/漏报统计与证据等级记录。
## 7. M8 补充说明

- 公开能力新增 `go.symbols.resolved` 等语言前缀写法；`symbols.resolved` 映射到事实字段 `resolvedSymbols`；
- 适配器可通过 `capabilities.arrayBoundKind` 显式声明数组边界子域能力，优先于类型/常量能力的聚合推导；
- 诊断来源分级：原生诊断与语义事实可形成确认违规，词法回退在证据完整时被抑制；规则要求语义能力时，基本语法结果同样不得确认违规；
- 规则门禁和发布资格检查覆盖缺口：必需覆盖范围存在 `unknownFiles > 0` 时按 `coverage_gap` 处理，发布阻断；
- `YF-BASE-003` 将 `capability_missing`/`coverage_gap` 视为分析能力边界，不产生阻断违规；发布资格仍由规则门禁和发布检查阻断；
- 规则证据声明台账与遗留清单见 [m8-rule-audit.md](m8-rule-audit.md)。
