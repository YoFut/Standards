# M7 验收与验证记录

> 日期：2026-12-24
> 环境：Windows 11，Go 1.26.10，Node 24.22.1；本机无 Clang，无项目本地 TypeScript，无 rust-analyzer。

## 1. 自动化测试映射

| 编号 | 验收点 | 覆盖位置 | 状态 |
|---|---|---|---|
| N01 | 事实协议严格解析（未知字段/重复键/浮点/尾随/版本/覆盖守恒/非法枚举/确定性摘要） | `internal/factsproto/factsproto_test.go` | 通过 |
| N02 | 空 `calls=[]` 随 `resolvedCalls` 状态解释；语言/能力映射 | `factsproto_test.go` `TestEmptyCallsDependsOnCapability` 等 | 通过 |
| N03 | 规则能力声明校验与未知能力拒绝 | `internal/catalog/evidence_test.go`；`tests/m7_evidence_test.go::TestM7N03UnknownCapabilityRejected` | 通过 |
| N04 | 零确认违规但发布缺必需能力 → 退出 2 + `capability_missing` | `tests/m7_evidence_test.go::TestM7N04ReleaseBlocksOnMissingCapability`；`internal/runner/evidencegate_test.go::TestGateReleaseBlocksWhenCapabilityMissing` | 通过 |
| N05 | 缺能力时命中降级 candidate，不产生 pass/不退出 1 | `TestM7N05CandidateFallbackDoesNotBlock`；`TestGateMissingCapabilityCandidateDoesNotBlock` | 通过 |
| N06 | Go 工程加载上下文（go.mod/go.work/replace/build tags/GOOS-GOARCH） | `internal/runner/gosemantic_test.go`（`TestGoSemanticFactsReceiverAndUnknownEdges`、`TestGoLoadEnvWorkspaceAndTags`、`TestGoSemanticBuildTagCoverageGap`） | 通过（Windows 本机） |
| N07 | Go 动态分派/函数值 → `unknownEdges`；同名方法按接收者区分 | `TestGoSemanticFactsReceiverAndUnknownEdges`；`TestGoCallGraphEdgesAndDeterminism` | 通过 |
| N08 | Go 工具链要求高于当前 → `toolchain_mismatch`，不自动下载 | `TestGoToolchainRequirementAndVersionMismatch`；`checkGoToolchain` 集成于 `analyzeGoEngine` | 通过（单元）；真实未来版本工具链未安装，未验证 |
| N09 | Rust 原生诊断事实/上下文/未执行诚实标记 | `internal/runner/nativefacts_test.go::TestBuildRustFacts*` | 通过（合成执行记录）；真实 cargo metadata JSON 解析未实现（使用 Cargo.toml/锁文件上下文） |
| N10 | Rust 语义：Reader/Option expect 区分与未知能力 | `internal/runner/adapterrun_test.go::TestRunExternalAdapterSyntheticRustSemantics`（合成适配器） | 协议通过；真实 rust-analyzer 语义引擎未验证/BLOCKED |
| N11 | C/C++ 上下文（目标三元组/宏/include/参数/PlatformIO 摘要）、缺少目标工具覆盖缺口 | `nativefacts_test.go::TestBuildCFacts*` | 通过（合成执行记录） |
| N12 | 定长数组/VLA/未知边界与 Clang partial 标记 | `internal/runner/clangast_test.go`（合成 Clang AST JSON；partial 发布阻断） | 解析/门禁通过；真实 Clang 执行未验证 |
| N13 | TS 原生诊断与工具未批准/未安装原因 | 既有 M6 测试 + `nativefacts_test.go::TestBuildJSFacts*`；`tscompiler_test.go::TestTSSemanticAdapterVersionGateAndUnavailable` | 通过（合成）；真实项目本地 TS 未验证 |
| N14 | TS Compiler API 版本范围、脚本语法、事实叠加 | `tscompiler_test.go`（`node --check`、5/6 接受、7/4/unknown 拒绝、overlay、动态未知边） | 通过（脚本/单元）；真实 TS 5/6/7 项目端到端未验证 |
| N15 | 工具审批元数据、旧格式兼容、目标/能力匹配 | `internal/trust/trust_test.go`；既有工具审批测试 | 通过 |
| N16 | 执行隔离：环境 allowlist、离线变量、超时、输出上限、源码前后校验 | `internal/runner/execpolicy_test.go` | 通过（Windows）；Linux 待 CI 验证 |
| N17 | 执行证据：adapter/contextDigests/capabilities/outputDigest/policy enforced/notEnforced | `internal/report/report_test.go`；`execpolicy_test.go`；`nativefacts_test.go::TestEnrichNativeFactsAttachesExecutionMetadata` | 通过 |
| N18 | 旧规则/旧锁/旧计划/旧信任文件兼容 | `catalog/evidence_test.go::TestEvidencePolicyDefaultsAndLegacy`；`trust_test.go`；既有 M6 回归测试 | 通过 |
| N19 | 双状态计数/候选不阻断/JSON 字段 | `internal/report/report_test.go`；`tests/m7_evidence_test.go` | 通过 |
| N20 | 近似负例/变形（同名接收者、接口分派、Clang 常量/VLA） | Go/Clang 合成测试；既有 M6 回归 | 部分覆盖（新增语言语料有限） |
| N21 | 业务回归语料（脱敏） | 需要私有验收语料，本次未提供 | 未验证 / 待项目方提供 |
| N22 | 真实工具平台矩阵 | Windows 本机执行上述单测；Linux 矩阵需 CI | Windows 部分通过；Linux 未验证 |
| N23 | 私有只读验收（候选 EXE） | 本次仅代码冻结，未打包/未在私有仓库验收 | 未执行 |
| N24 | 确定性/缓存边界 | `TestGoCallGraphEdgesAndDeterminism`（重复摘要稳定、源码变化摘要变化）；事实缓存限于目标内 | 通过；性能预算未测 |

## 2. 已执行命令与结果

```text
go test ./internal/factsproto ./internal/catalog ./internal/config ./internal/report ./internal/trust ./internal/runner -count=1
→ 全部通过

go test ./tests -run TestM7 -count=1
→ 通过（M7N03/N04/N05）

go test ./... -count=1
→ 通过（exit 0，Windows 本机，包含既有 M0–M6.3 回归；M7 新增测试随后单独复跑通过）
```

M7 新增测试在文档/小修复后单独复跑：

```text
go test ./internal/factsproto -count=1
→ 通过

go test ./internal/runner -run 'TestGate|TestGo|TestTS|TestParseClang|TestBuild|TestEnrichNative|TestEvidenceFromEngineUses|TestRunExternalAdapter|TestEnvForPolicy|TestDigestMatched|TestRunExternalPolicy|TestAttachExecutionPolicy' -count=1
→ 通过

go test ./tests -run TestM7 -count=1
→ 通过
```

测试工具版本：Go `go version go1.26.10 windows/amd64`；Node `v24.22.1`（仅用于 `node --check` 校验内嵌适配器脚本）。

## 3. 未验证 / 阻塞项（不宣称通过）

- 真实 rust-analyzer / Xtensa 定制 Rust 语义适配器：本机未安装，未做方法/接收者解析实测；
- 真实 Clang `-ast-dump=json` 对实际 C/C++（含 Xtensa 扩展/宏）执行：本机无 Clang；
- 项目本地 TypeScript 5/6/7 实机 Compiler API 端到端（含 Vue SFC 与 pnpm 多版本）：本机无项目本地 TS；
- Linux 平台执行隔离与工具矩阵：需 CI runner（Windows Job Object 未实现，当前进程组/进程树 + 临时目录；两平台均未实现网络/文件系统命名空间）；
- 私有业务仓库只读验收与脱敏回归语料（N21/N23）：未在本任务中运行；
- 性能预算（大型仓库）未做基准测量。

## 4. 发布前检查清单

- [ ] 在 Linux/Windows CI 运行全量测试与真实工具矩阵，记录版本/摘要；
- [ ] 按需批准项目工具并执行一次 `lock --update --strategy exact`；
- [ ] 在私有仓库侧使用候选 EXE 做只读验收（仓外报告），采集脱敏前后对比语料；
- [ ] 确认 `[execution]` 策略未阻断必需工具（补 `environmentAllow`）；
- [ ] 对声明 `requires` 的新规则运行正例/通过例/近似负例/缺失能力用例；
- [ ] 候选包构建并记录 SHA-256 摘要。