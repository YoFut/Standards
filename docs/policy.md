# 规则、预设与日常使用

本页说明规则如何组合、如何运行、级别如何影响退出码，以及基线、例外和锁的日常用法。私有规则与证据的编撰见 [私有规则编撰指南](local-policy.md)；各语言规则清单见 [应用项目](application.md) 与 [固件项目](firmware.md)。

## 1. 规则级别

| 级别 | 命中后的行为 | 是否可豁免/基线 |
|---|---|---|
| `forbid` | 失败（退出码 1），不可关闭或降级 | 不可例外，不可基线 |
| `error` | 失败（退出码 1） | 仅精确、未过期且已批准的例外；迁移期可基线 |
| `warn` | 输出诊断，不影响成功退出码 | 可配置调整 |
| `off` | 不启用，报告中说明原因 | 不能关闭继承的强制保护 |

规则以生产代码为默认检查范围；测试代码可通过 `scope` 单独建模，不能仅凭目录名含 `test` 跳过。

## 2. 选择预设

预设决定默认启用哪些规则，以及该组合是否允许发布：

- 公共预设：`base`、`go`、`db`、`typescript`、`react`、`vue`、`node`、`c`、`cpp`、`rust`、`embedded-esp32`、`backend-go`、`frontend-react`、`frontend-vue` 等。
- `starter-go` 是最小示例预设（`release = false`），仅用于第一次试用，不能用于 `--release`。
- 业务仓库可创建私有预设放在 `.yofut/profiles/<命名空间>/<名>.toml`，并用 `extends` 组合公共规则与本仓库私有规则。

```toml
# .yofut.toml（单工程）
schema = 1
extends = ["backend-go"]

[project]
name = "demo"
include = ["**/*.go"]
exclude = ["vendor/**"]

[policy]
directories = [".yofut"]
```

预设继承会展开为最终规则集合；同名规则在多条继承路径中出现只执行一次，级别取最强。不能通过项目配置缩小 `forbid`/强制保护范围，也不能用私有预设提升 `release = false` 的发布资格。

查看最终生效结果：

```sh
yofut rules --format json --root <项目目录>
yofut explain YF-GO-009 --root <项目目录>
yofut doctor --root <项目目录>
```

## 3. 阶段、模式与退出码

### 阶段

| 命令 | 执行内容 |
|---|---|
| `yofut check` | 默认 `static`：本地可做的静态分析，不读取发布证据 |
| `yofut check --ci` | `static` + 显式标记为 `ci` 的增量步骤 |
| `yofut check --release` | 全部步骤，含 release 证据与发布门禁；优先于 `--ci` |
| `yofut check --frozen` | 严格校验锁；单独使用不提升阶段 |

规则中的 `evidence.bound`、`artifact.layout/image/link` 等步骤默认延期到 `release`。日常运行时这些步骤显示为 `deferred`，不算通过也不产生失败；`--ci` 只要求显式标记为 `ci` 的步骤。发布要求所有必需步骤完整、锁严格、工具已批准、证据强绑定，且没有阻断违规。

### 模式

| 模式 | 行为 |
|---|---|
| `--mode basic` | 纯内置分析，零外部进程；不能用于发布 |
| `--mode auto` | 内置分析 + 已批准工具的增强；缺失可选增强单列 |
| `--mode native` | 要求所选原生工具可用；缺失或失败按故障处理 |

### 退出码

- `0`：检查通过，可包含 `warn` 诊断。
- `1`：存在 `forbid`/`error` 规则违反。
- `2`：配置、锁、覆盖、工具、证据或内部故障；优先级高于规则违反。

`check --release` 只有退出码为 0 时才可能 `releaseEligible=true`；普通 `check`、`lint`、`--mode basic` 永远不可发布。

## 4. 基线：迁移期存量诊断

基线用于存量问题迁移，普通 `check` 只读，绝不会自动接受新诊断：

```sh
yofut baseline create --root <项目目录>     # 显式生成待审基线
yofut baseline prune --root <项目目录>      # 只移除已消失的条目
```

文件 `.yofut.baseline.json`：

```json
{
  "schema": 1,
  "entries": [
    {
      "rule": "YF-GO-001",
      "file": "service.go",
      "symbol": "Serve",
      "fingerprint": "sha256:...",
      "count": 1
    }
  ]
}
```

规则：

- 只有 `error` 可以基线化；`forbid`、工具故障、证据/契约失败不能基线化。
- 指纹由规则 ID、项目相对路径、符号和规范化源码片段组成，忽略行号与空白，按出现次数匹配。
- 同一指纹新增次数超过基线 `count` 仍报错；修复后需 `baseline prune` 收缩。
- 基线命中会阻止发布资格（`check --release` 拒绝），不能作为发布通过依据。

## 5. 例外：精确限时放行

例外文件为 `.yofut.exceptions.toml`，每条必须精确匹配规则、文件、符号、指纹，并填写责任人、理由、审批引用和 UTC 到期时间：

```toml
schema = 1

[[exceptions]]
rule = "YF-GO-001"
file = "service.go"
symbol = "A"
fingerprint = "sha256:<诊断指纹>"
owner = "alice"
reason = "迁移期临时放行，关联任务 TASK-123"
approval = "PR-42"
expires = "2099-01-01"
```

约束：

- 禁止通配路径、空理由、已过期记录；到期时间（仅日期按当日 00:00 UTC 计算）到达即失效。
- `forbid` 规则不可例外；对 `forbid` 声明的例外会被判为故障。
- 例外审批靠受保护评审流程落地，填写姓名不等于审批。
- 过期、未匹配或非法记录会产生故障（退出码 2），不能静默忽略。

## 6. 锁文件与冻结检查

`.yofut.lock` 记录规则/预设/本地来源摘要、配置摘要、工具版本/策略与平台摘要等。日常和 CI 推荐：

```sh
yofut verify --format json --root <项目目录>
yofut check --ci --frozen --format json --root <项目目录>
```

- 规则、预设、配置、本地规则/计划/阶段表、工具或证据发生变化后，冻结检查返回 2。
- 显式更新锁：

  ```sh
  yofut lock --update --strategy range --root <项目目录>   # 版本范围策略
  yofut lock --update --strategy exact --root <项目目录>   # 固定版本/摘要
  ```

- 普通 `check` 不会改写锁；本地计划/阶段表待迁移时只提示且报告不具发布资格，CI 冻结直接拒绝。
- `--release` 需要完整且精确的锁；`range` 策略锁不能发布。
- 锁文件只用于复现与漂移检测，可信来源仍由受保护 CI/发布渠道保证。

## 7. 工具信任与原生增强

外部工具默认不执行，必须先显式批准真实路径与摘要：

```sh
yofut trust list --root <项目目录>
yofut trust approve-tool go <go 可执行路径> --root <项目目录>
yofut trust approve-tool typescript <真实 tsc 入口> --root <项目目录>
yofut trust approve-tool gcc <编译器路径> --root <项目目录>
yofut trust approve-tool rustc <rustc 路径> --root <项目目录>
yofut trust approve-collector <采集器名> sha256:<摘要> --root <项目目录>
```

- 审批保存在 `.yofut.trust.json`；路径/摘要变化后需要重新批准。
- 未批准工具不会被探测或执行；在 `auto` 模式只作为缺失的可选增强列出，在 `native`/`release` 模式阻断。
- 工具发现不联网、不下载 SDK；Go 工具链缓存候选、TypeScript 本地包、PlatformIO 交叉编译器与项目隔离 Rust 工具链的规则见 [固件项目](firmware.md) 与 [接口约定](interfaces.md)。

## 8. 报告与 CI 建议

- 文本模式适合本地：`--progress auto`、`--group-by rule`、`--verbose` 展开细节、`--quiet` 只看错误与摘要。
- 机器消费使用 `--format json`：stdout 仅一个 JSON 对象，无颜色/进度；诊断含规则 ID、级别、路径、行、列、符号、原因与修复建议。
- 覆盖状态包括 `passed`、`findings`、`failed`、`skipped`、`unsupported`、`not_applicable`、`deferred`、`partial`。
- CI 推荐固定 yofut 版本、执行 `check --ci --frozen --format json`，并根据退出码区分规则违规（1）与基础设施故障（2）。完整发布流程使用 `check --release --frozen` 并确保证据与审批齐全。

## 9. 本地规则与证据

公开规则之外的项目专用检查通过 `.yofut` 目录维护，包括规则 TOML、fixtures、分析计划、阶段表、批准输入与生产证据。完整格式、受限操作和完整示例见 [私有规则编撰指南](local-policy.md)。