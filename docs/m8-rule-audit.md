# M8 规则证据迁移台账

> 状态：随 M8 实施更新
> 说明：本台账记录公共规则的证据声明状态；未声明规则保留 M7 遗留行为，并明确迁移前提。

## 1. 已声明最低证据的规则（32 条）

| 分类 | 规则 | 证据策略 |
|---|---|---|
| Go | YF-GO-001、002、003、005、006、008、009 | `go.call.resolved` / `go.receiver.type`（类型/调用解析）；基础模式候选，发布缺失阻断 |
| Go P0 | YF-GO-004、YF-GO-007 | `go.call.resolved` + `go.receiver.type` / `go.receiver.type`（类型解析消费；近似负例） |
| DB | YF-DB-001～007 | `go.call.resolved` + `go.receiver.type` |
| Rust | YF-RS-001、002、004、005、006、007、009 | `rust.native.compile_diagnostics` + `rust.syntax.ast`；Clippy 权威，词法回退只做候选 |
| C | YF-C-003、004、005 | `c.native.compile_diagnostics` + `c.target.context`；VLA/格式/转换由 GCC 诊断确认，alloca 受结构判定与门禁约束 |
| Base | YF-BASE-001、002、003、004、006 | `file.exists`（文件/策略事实） |
| Base P1 | YF-BASE-005 | `dataflow.provenance`（敏感输出需要数据流证明；缺失时候选/未知，发布阻断） |

## 2. 保留遗留行为的规则（30 条）与迁移前提

| 规则 | 原因 | 迁移需要 |
|---|---|---|
| YF-RS-003 | 词法扫描业务模块 `unsafe`，Clippy 无等价的模块级 lint 映射 | Rust 语义适配器或自定义语义分析器提供模块/`unsafe` 事实 |
| YF-RS-008 | 规则阈值 `stack_array_threshold = 4096` 与 Clippy 默认阈值不一致，原生诊断不覆盖 8192 字节样例 | Rust 语义适配器提供数组大小事实，或按规则阈值映射原生诊断 |
| YF-C-001、002、006、007 | 词法/结构匹配；GCC 诊断未提供对应稳定 lint 映射 | C 结构化 AST/调用事实或受控编译器诊断 |
| YF-CPP-001、002、003 | C/C++ 词法与结构扫描，未消费结构化语义事实 | Clang AST/语义适配器与检测器重写 |
| YF-TS-001～006 | `js.ast` 检测器仍使用项目词法/结构匹配，未消费 TS Compiler API 的类型/调用事实 | TS 语义检测器改造与四态测试 |
| YF-JS-001～003 | JavaScript 词法/结构匹配 | JS 语义或受控结构 AST 事实 |
| YF-WEB-001～003、YF-REACT-001～003、YF-VUE-001～003、YF-NODE-001～003 | 模板/源码结构匹配 | 框架语义事实或明确文本契约能力，并补充近似负例 |

## 3. 强制检查

- 新增公共规则必须声明 `requires` 或 `requires_any`；
- 未声明规则必须出现在本台账（测试中维护遗留清单，清单外规则缺少声明即失败）；
- 已声明规则必须通过能力标识校验，且发布阶段缺失策略为 `block`；
- 规则迁移时同步补充 `near-miss` 夹具与四态测试。
