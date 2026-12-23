# M7 兼容与迁移说明

## 1. 旧规则

- 未声明 `requires/requires_any/fallback/on_missing` 的旧规则保持 M6.3 行为不变；
- 报告证据级别推导：`facts-v1` 规则为 `legacy-evidence`，其他内置/计划规则为 `legacy-syntax`；
- 旧规则不输出双状态附加字段（`verdict/analysisStatus/requiredEvidence/...`），直到规则作者显式声明最低证据；
- 新规则字段严格校验：未知能力标识、非法枚举、重复能力、缺少能力却声明策略均在加载阶段拒绝（退出码 2）。

### 迁移步骤（为本地规则启用最低证据）

1. 为规则选择能力（`go.call.resolved`、`rust.receiver.type`、`cpp.array.bound_kind` 等），先确认引擎实际可提供能力（见 [m7-rule-evidence.md](m7-rule-evidence.md)）；
2. 添加 `requires` 与 `[on_missing]`/`[fallback]`；本地规则应包含缺失能力用例；
3. 运行 `yofut lock --update --strategy exact`（新字段改变规则内容摘要，锁会提示漂移/待迁移；不自动改写）；
4. 在非发布模式验证 `candidate/unknown` 行为，再启用发布预设。

## 2. 旧预设与发布资格

- 本地预设仍不得提升发布资格（`release = true` 继承非发布预设仍拒绝）；
- 发布资格新增：声明能力要求的规则必须 `analysisStatus = complete`、覆盖 `unknownFiles = 0`、不存在 `unknown/candidate` 判定；
- 基线命中仍阻断发布；例外不绕过能力判定。

## 3. 计划与 facts-v1

- 现有 `facts-v1` 规则与 `plans/<ID>.json` 无需变更；
- 计划规则可以声明能力，例如 `evidence.bound`（需要已加载且完整的强绑定生产证据）、`syntax.ast`、`call.graph`/`dataflow.provenance`（按计划步骤保守部分声明）；
- 旧证据 schema 1、强绑定与 `evidence list/status/verify` 行为保持不变。

## 4. 配置文件与信任文件

- `.yofut.toml` 新增 `[execution]` 可选表；未声明时使用默认安全策略（deny 网络/依赖下载/自动安装、allowlist 环境、超时与输出上限、源码只读校验）；
- 已有配置无需改动；如需继承额外环境变量，可显式设置 `[execution] environmentAllow = [...]`；
- `.yofut.trust.json` 旧格式可读；新增字段可选。旧摘要更新会重新审批并清空旧目标/能力声明。

## 5. 报告与锁

- 报告 `schema` 仍为 1；所有新字段为可选增量字段，旧字段与退出码优先级（2 > 1 > 0）保持不变；
- 候选诊断（`verdict=candidate`）不计入 `forbid/error`，旧规则不会产生候选诊断；
- 锁文件未新增字段；执行证据中的 `contextDigests/capabilities/outputDigest/policy` 写入报告与证据链，事实/适配器能力摘要进入锁作为后续显式 schema 迁移项（需负责人评审，当前不自动写入锁）。

## 6. 回滚

- 回滚到 M6.3 版本时，旧版本忽略报告新增字段；新规则若使用 `requires` 等字段将被旧版本拒绝（未知字段），因此发布新规则前需确认工具版本；
- `[execution]` 配置在旧版本会被视为未知字段而拒绝，回滚前应移除该表。

## 7. 已知行为变化

- 工具子进程环境默认改为策略 allowlist（不再继承任意父进程变量）；依赖自定义环境变量的工具应加入 `environmentAllow`；
- 外部工具/适配器输出上限默认 4 MiB、超时 300 秒（此前部分调用使用各自默认值）；
- Go 加载在项目根存在 `go.work` 时启用该工作区（此前固定 `GOWORK=off`）；无 go.work 时仍禁用继承外层工作区。