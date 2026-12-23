# M7 统一事实协议（Facts Protocol v1）

> 实现位置：`internal/factsproto`
> 协议标识：`yofut.facts/v1`，`schemaVersion = 1`

## 1. 顶层结构

```json
{
  "schemaVersion": 1,
  "language": "go",
  "adapter": {"name": "go-packages", "version": "1.0.0", "protocol": "yofut.facts/v1"},
  "toolchain": {"name": "go", "version": "go1.26.10", "rawVersion": "...", "digest": "sha256:...", "path": "...", "source": "system PATH"},
  "context": {"root": ".", "goos": "linux", "goarch": "amd64", "modulePath": "...", "configDigest": "sha256:..."},
  "capabilities": {"syntax": "complete", "typeInformation": "complete", "resolvedCalls": "complete", "callGraph": "partial"},
  "coverage": {"discoveredFiles": 10, "analyzedFiles": 9, "excludedFiles": 0, "unknownFiles": 1, "unknownReasons": ["..."]},
  "diagnostics": [],
  "symbols": [],
  "types": [],
  "calls": [],
  "callTargets": [],
  "callGraph": [],
  "constants": [],
  "dataflow": [],
  "unknownEdges": [],
  "issues": []
}
```

## 2. 严格解析与校验

`factsproto.Parse` 拒绝：

- JSON 大小/深度/节点数超过上限（默认 64 MiB / 64 层 / 2,000,000 节点）；
- 重复键、尾随内容、浮点数、未知字段；
- 不支持的 `schemaVersion`、语言、适配器协议、能力状态枚举；
- 非法工具链摘要（要求 `sha256:<64 hex>` 或 `builtin:<name>`）；
- `coverage` 不守恒或 `unknownFiles > 0` 却无 `unknownReasons`；
- 非法诊断严重级别/置信度、符号 kind、调用目标状态、未知边 kind、数据流状态、数组边界 kind、调用图状态；
- `context.ext` 键必须使用 `ext.` 命名空间。

未知字段与非法枚举绝不会降级猜测。

## 3. 能力状态

状态枚举：`complete | partial | unavailable | unsupported | failed`（空值视为 `unavailable`）。强度排序：`complete > partial > unsupported > unavailable > failed`；组合能力取最弱。

规则能力标识由 `factsproto.ParseCapabilityID` 解析，可带语言前缀：

| 规范能力 | 协议映射 |
|---|---|
| `file.exists` / `source.production_scope` | 内置文件与范围事实 |
| `syntax.ast`（别名 `syntax`） | `capabilities.syntax` |
| `native.compile_diagnostics` | `capabilities.nativeDiagnostics` |
| `call.resolved` | `capabilities.resolvedCalls` |
| `receiver.type` | `capabilities.typeInformation` |
| `constant.evaluation` | `capabilities.constantEvaluation` |
| `array.bound_kind` | `typeInformation` 与 `constantEvaluation` 的最弱组合 |
| `target.context` | 上下文 `target` 或 `goos+goarch` 存在 |
| `call.graph` | `capabilities.callGraph` |
| `dataflow.provenance` | `capabilities.dataflow` |
| `evidence.bound` | 引擎注入：是否存在已绑定生产证据 |

语言前缀：`any|go|rust|c|cpp|ts|typescript|js|javascript`。

## 4. 覆盖语义

- `discoveredFiles = analyzedFiles + excludedFiles + unknownFiles`；
- 未分析文件不得视为 pass，必须进入 `unknownFiles` 并说明原因；
- 适配器可同时声明 `partial` 能力与覆盖缺口，规则据此降级或阻断。

## 5. 调用与未知边

- `Call.Target.Status`：`resolved | ambiguous | dynamic | external | unresolved`；
- 只有 `resolved`/`external` 才能作为确认语义依据；
- `dynamic/ambiguous/unresolved` 必须同时写入 `unknownEdges`；
- `callGraph` 为有向边 `{from,to,site,status}`；动态目标以 `status=dynamic, to="<dynamic>"` 保留，不丢弃；
- 事实条目（符号/调用/调用图）有上限（Go 抽取上限 20,000），触顶时能力降为 `partial` 并写入 `issues` 与 `unknownEdges`。

## 6. 合并与冲突

`factsproto.Merge`：

- 语言不同直接记录 `conflict`；
- 工具链摘要/上下文标量冲突记录 `conflict` 并把语义能力降为 `partial`；
- 覆盖按发现/分析/排除/未知求和；数组去重规范排序；
- 禁止后写覆盖先写导致虚假完整。

`runner.overlaySemanticFacts` 用于把语义适配器叠加到原生诊断事实：保留基础覆盖，用语义能力替换未提供的项，并合并符号/类型/调用/未知边/上下文摘要。

## 7. 确定性摘要

`Facts.Digest()` 对规范化（排序、去重、空数组统一）后的 JSON 计算 SHA-256，返回 `sha256:...`。同一目标快照重复执行摘要一致；源码或上下文变化必须变化（不使用跨环境全局缓存）。

## 8. 适配器调用协议

请求（写入适配器 stdin）：

```json
{
  "schemaVersion": 1,
  "workspaceRoot": "/path/to/workspace",
  "project": "api",
  "target": "api",
  "language": "rust",
  "files": ["src/lib.rs"],
  "configDigest": "sha256:...",
  "requestedCapabilities": ["rust.call.resolved", "rust.receiver.type"],
  "executionPolicy": {
    "network": "deny", "dependencyDownload": "deny", "toolchainAutoInstall": "deny",
    "sourceFilesystem": "readonly", "buildFilesystem": "isolated",
    "environmentInherit": "allowlist", "timeoutSeconds": 300, "maxOutputBytes": 4194304
  }
}
```

响应（适配器 stdout）：

```json
{
  "schemaVersion": 1,
  "facts": { "...": "..." },
  "exitCode": 0,
  "parseStatus": "ok"
}
```

失败响应：`exitCode != 0` 或非空 `failureCode`（如 `toolchain_mismatch`、`tool_crashed`、`typescript_load_failed`），不得以空事实冒充通过。

清单协商：适配器声明 `name/version/protocol/languages/capabilities`；请求语言或能力不受支持时返回 `unsupported`，不执行/不降级猜测。失败分类：`unsupported`、`invalid_manifest`、`invalid_request`、`tool_not_installed`、`tool_timeout`、`output_limit`、`corrupt_output`、`protocol_mismatch`、`tool_crashed`。

执行约束：标准输入请求、输出大小上限、超时、进程树终止、环境 allowlist、网络离线变量；由 `internal/runner/adapterrun.go` 统一落地并记录执行证据。

## 9. 内置合成适配器

`factsproto.RunSyntheticAdapter` 不访问文件系统/网络，可按选项生成固定能力/覆盖/诊断/调用/未知边或指定失败码，用于协议与门禁测试。