# 私有规则编撰指南

业务仓库自己的规则、预设、分析计划、夹具和生产证据全部放在业务仓库的 `.yofut/` 目录，通过公开 CLI 执行；公共仓库只包含通用引擎与公共规则，不内嵌、不扫描、不上传私有内容。

本文面向**规则作者与项目维护者**，覆盖从创建第一条私有规则到发布前证据验收的完整流程。所有路径均相对 `--root` 指定的业务根目录。

## 1. 目录与配置

```
<业务根>/
├─ .yofut.toml                      必须：项目配置
├─ .yofut.lock                      必须：批准锁（yofut lock --update 生成）
├─ .yofut/
│  ├─ rules/<类别>/<ID>.toml         私有规则
│  ├─ profiles/<命名空间>/<名>.toml   私有预设
│  ├─ fixtures/<ID>/hit/            命中夹具（facts-v1 为 facts.json）
│  ├─ fixtures/<ID>/pass/           通过夹具（facts-v1 为 facts.json）
│  ├─ plans/<ID>.json               可选：分析计划
│  ├─ stages.json                   可选：显式阶段表
│  ├─ inputs/manifest.json          可选：批准输入清单
│  ├─ evidence/<ID>.json            可选：生产证据包
│  └─ evidence/artifacts/<文件>     可选：原始观察记录 / 产物
├─ .yofut.exceptions.toml           可选：精确例外
└─ .yofut.baseline.json             可选：迁移期基线
```

必须在配置中显式声明本地策略目录，CLI 才会读取 `.yofut`：

```toml
# .yofut.toml（schema 1 单工程）
schema = 1
extends = ["demo/service"]      # 公共预设或私有预设

[project]
name = "demo"
include = ["**/*.go", "src/**/*.cpp"]
exclude = ["vendor/**", "build/**"]

[policy]
directories = [".yofut"]
```

多工程工作区使用 schema 2（详见 [接口约定](interfaces.md)）：

```toml
schema = 2
[workspace]
name = "workspace"
extends = ["base"]

[[projects]]
name = "api"
root = "."
kind = "go-module"
extends = ["go"]
include = ["**/*.go"]
exclude = ["vendor/**"]
```

私有预设放在 `.yofut/profiles/<命名空间>/<文件名>.toml`，`name` 必须等于 `<命名空间>/<文件名>`：

```toml
# .yofut/profiles/demo/service.toml
schema = 1
name = "demo/service"
extends = ["starter-go"]        # 可继承公共预设或同一来源的私有预设
rules = ["DEMO-API-001"]        # 私有规则列表
release = false                 # false 的预设不能用于 check --release
```

约束：

- `.yofut` 之外的路径、绝对路径、`..`、通配符、指向目录外的符号链接均拒绝。
- 私有规则 ID 格式为 `组织/项目-类别-三位序号`，例如 `DEMO-API-001`、`ACME-FW-002`；前缀 2–16 个大写字母，**禁止使用 `YF` 前缀**（保留给公共规则）。
- 同一个规则 ID、预设名、检查器 ID 在不同来源重复即拒绝；本地规则不能覆盖公共规则。
- 私有预设继承的预设链必须存在且无环；`release = false` 的预设不会允许发布。
- 私有规则、夹具、证据不进入公共仓库、公共文档或发布包。

配置按以下顺序生效：公共预设与被选中的私有预设 → 配置中的项目 `extends` → `[rules]` 级别覆盖（不能关闭或降低 `forbid` 等强制保护）。完整的预设与规则级别见 [执行约定](policy.md)。

## 2. 规则 TOML 字段

`.yofut/rules/<类别>/<ID>.toml` 中 `id` 必须与文件名一致：

```toml
schema = 1
id = "DEMO-API-001"
title = "接口层禁止直接 panic"
languages = ["go"]
severity = "error"              # forbid | error | warn | off
status = "implemented"          # planned | partial | implemented
scope = "production"            # production | test | all
engine = "facts.v1"             # 必须是已登记引擎
check = "demo.api.no-panic"     # 检查器 ID（facts-v1 规则仍要求非空且唯一）
reason = "接口层 panic 会绕过统一错误响应"
remedy = "返回 error 或由统一恢复边界处理"
boundary = "仅检查本项目内部接口目录，不检查测试与生成代码"
positive = "fixtures/DEMO-API-001/hit"
negative = "fixtures/DEMO-API-001/pass"

[params]
evaluator = "facts-v1"
cases = ["api"]
assertions_json = '''[
  {"case":"api","field":"panic_calls","op":"eq","value":0}
]'''
```

字段说明：

| 字段 | 必填 | 说明 |
|---|---|---|
| `schema` | 是 | 固定为 `1` |
| `id` | 是 | 与文件名相同；私有 ID 不能以 `YF-` 开头 |
| `title` / `reason` / `remedy` | 是 | 诊断展示的标题、原因与修复建议 |
| `languages` | 是 | `go`、`c`、`cpp`、`rust`、`typescript`、`javascript`、`any` |
| `severity` | 是 | `forbid`（不可豁免/不可基线）、`error`、`warn`、`off` |
| `status` | 是 | `implemented` 需有可执行检查器与夹具；`partial` 需 `uncovered`；`planned` 需 `missing_evidence` |
| `scope` | 是 | `production`、`test`、`all` |
| `engine` | 是 | 已登记引擎；facts-v1 规则使用 `facts.v1` |
| `check` | 是 | 非空且全局唯一；facts-v1 由受限解释器执行，无需动态代码 |
| `boundary` | 建议 | 规则适用边界，避免误报与扩大范围 |
| `positive` / `negative` | 是 | 夹具目录，本地规则必须位于 `fixtures/` 下 |
| `uncovered` | partial 必填 | 已声明但未覆盖的条件列表 |
| `missing_evidence` | planned 必填 | 尚未具备的实现/证据说明 |
| `params` | 视引擎 | facts-v1 严格限定字段，详见下一节 |

### 2.1 facts-v1 断言

私有规则推荐使用内置受限解释器 `evaluator = "facts-v1"`：规则只描述期望，不执行任意代码。

- `params` 只允许：`evaluator`、`cases`、`assertions` 或 `assertions_json`（二者不能同时出现）。
- `cases` 非空、无重复、每场景至少一条断言。
- 断言对象字段固定为 `case`、`field`、`op`、`value`：
  - `eq` / `ne`：值可为布尔、整数或字符串。
  - `le` / `ge`：值必须为有符号 64 位整数。
  - `same` / `different`：`value` 是同一记录中的另一个字段名，比较两字段。
- `value` 只允许布尔、有符号 64 位整数、字符串；不允许浮点、`null`、数组或对象。
- 夹具 `fixtures/<ID>/hit/facts.json` 必须产生至少一条命中且输入完整；`pass/facts.json` 必须零命中且输入完整：

```json
{"records":[{"case":"api","panic_calls":1}]}
```

输入格式（严格 JSON，拒绝重复键与浮点）：

```json
{"records":[{"case":"api","actual":1,"expected":"ok"}]}
```

每条记录必须包含 `case` 与断言引用的字段。缺少场景、缺字段、类型不符、未知场景或多余输入问题都会使结果变为不完整（`partial` / 证据故障），不会伪装成通过。

离线校验规则和夹具：

```sh
yofut facts verify --root <业务根>
yofut facts verify --rule DEMO-API-001 --format json --root <业务根>
```

### 2.2 其他引擎

除 `facts.v1` 外，也可以复用公开仓库已登记并实现的引擎与检查器（通过 `yofut rules`、`yofut doctor` 查看）。这类规则必须在 `params` 中遵循对应引擎的参数约定，并提供真实的命中/通过夹具；未登记引擎、未实现检查器或在 `implemented` 状态下缺少执行器会被 `verify`/`doctor` 判定为阻断。私有规则**不能**注册任意命令、脚本、动态库或网络地址。

## 3. 分析计划（plans/<ID>.json）

facts-v1 规则可附带同来源同 ID 的计划，把源码/产物/证据转换为 facts 记录，再执行规则断言。没有计划时规则只消费外部生产证据。

计划只允许声明式受限操作，不执行规则代码或项目脚本。基本结构：

```json
{
  "schema": 1,
  "rule": "DEMO-API-001",
  "include": ["src/**"],
  "steps": [
    {
      "op": "call.argument",
      "cases": ["api"],
      "args": {
        "receiver": "DataView",
        "members": ["getUint32"],
        "index": 1,
        "literal": true,
        "total": "calls",
        "matched": "explicit"
      },
      "outputs": {"api": ["calls", "explicit"]}
    }
  ],
  "example": {"path": "src/a.mjs", "hit": "v.getUint32(0)", "pass": "v.getUint32(0, true)"}
}
```

严格规则：

- `schema` 为 `1`（或使用内联阶段的 `2`）；`rule` 必须等于规则 ID；`include` 非空且为项目相对斜线 glob，与目标配置范围取交集，不能扩大扫描边界。
- `steps` 非空、最多 256 步；单文件不超过 1 MiB、JSON 深度不超过 32；拒绝未知字段、重复键、浮点、危险 glob（绝对路径/盘符/`..`/反斜线）。
- 所有 `cases` 是规则 `cases` 的不重不漏分区；`outputs` 的键必须与步骤 `cases` 完全一致；每个输出的字段集合必须精确等于该场景断言引用字段（含 `same`/`different` 右字段）的并集。
- 空 `cases` 与空 `outputs` 表示额外静态检查，违规直接关联该规则，不替代任何断言。
- `example` 仅允许 `path`/`hit`/`pass` 三个字符串，仅作局部说明，不参与执行。

计划路径为 `.yofut/plans/<ID>.json`，只适用于同来源同名 facts-v1 规则。

### 3.1 操作与参数

支持的操作与参数白名单：

| op | 参数 | 作用 |
|---|---|---|
| `call.argument` | `receiver`、`members`、`index`、`literal`、`total`、`matched` | 按接收类型与成员名检查调用参数第 `index` 位（0 起）是否为指定字面量，记录总数与匹配数 |
| `call.exempt` | `receiver`、`members`、`allow`、`localShadow`、`kinds`、`counter` | 识别应豁免的调用，`counter` 记录误拦截/例外计数 |
| `symbol.exempt` | 同上 | 识别应豁免的符号语义对象（placement new、固定数组等） |
| `symbol.forbid` | `counters`、`byCase`、`counter`、`include`、`excludeKinds`、`requiresOrigin`、`capture`、`baseline`、`allowlist` | 按符号/属性/方法/来源统计禁止调用；支持批准基线与允许清单 |
| `module.edges` | `fromGlob`、`deny`、`baseline`、`counter` | 检查包/模块依赖边，支持批准基线过滤新增边 |
| `graph.reachable` | `roots`、`counters`、`build`、`byCase` | 从入口（符号、属性、回调注册 `函数:参数下标` 或 `@isr`）做可达图分析；`@recursive-component` 统计递归强连通分量 |
| `flow.cast` | `sources`、`deny`、`counter` | 跟踪类型转换/别名流入禁止类型 |
| `flow.sinks` | `sources`、`byCase`、`allowByCase` | 跟踪敏感数据流入接收端（落盘、日志、网络等），允许指定模块 |
| `flow.dominates` | `roots`、`guards`、`sinks`、`requireErrorReturn`、`total`、`matched` | 要求入口到接收端的路径由守卫支配，并支持必须检查错误返回 |
| `flow.parser` | `roots`、`required`、`deny`、`counter`、`total`、`matched` | 检查解析路径必须包含必需字段/校验步骤 |
| `flow.guard` | `sources`、`sinks`、`guards` | 检查 sources 到 sinks 路径的边界、范围、格式、谓词等守卫 |
| `flow.lifecycle` | `parent`、`factory`、`release`、`allExits` | 检查资源创建与所有退出路径释放 |
| `flow.mapping` | `pairs`、`rejectSwap` | 检查字段映射/交换 |
| `abi.signature` | `linkage`、`counters` | 检查 ABI 边界类型、引用、容器与异常风险 |
| `artifact.digest` | `inputs`、`key`、`metrics` | 校验批准输入的摘要/清单计数等 |
| `artifact.layout` | `inputs`、`metrics` | 比较 C/C++ 与 Rust 布局（size/align/offsets） |
| `artifact.image` | `inputs`、`deny`、`metrics` | 读取 ELF/镜像标志与符号核验 |
| `artifact.link` | `inputs`、`deny`、`metrics` | 校验 ELF 段预算、链接 map 与批准基线 |
| `evidence.bound` | `requirement` | 绑定外部生产证据，按场景读取并校验可信证据；`requirement` 是给采集方的文字要求 |

`byCase` 可按场景给出文件 glob 或符号模式（具体由操作决定）；`@remaining` 表示其余未分组文件。符号匹配按解析后的限定名/简单名/别名/属性匹配，不做裸字符串子串搜索。所有未知操作、未知参数、缺失证明能力（如缺少批准基线/输入/谓词）都会显式返回不完整或故障，不会填 0 通过。

### 3.2 阶段与延期

阶段取值 `static`、`ci`、`release`，默认推断：

- `call.*`、`symbol.*`、`module.edges`、`graph.reachable`、`flow.*`、`abi.signature`：`static`
- `evidence.bound`、`artifact.layout`、`artifact.image`、`artifact.link`：`release`
- `artifact.digest`：仅当所有输入均为已识别的仓内冻结源码/规则清单类型时为 `static`，否则 `release`

声明方式二选一：

1. **schema 2 步骤内联**（计划顶层 `"schema": 2`，每个步骤可加 `"stage"`）：

```json
{
  "schema": 2,
  "rule": "DEMO-API-001",
  "include": ["src/**"],
  "steps": [
    {"op":"symbol.forbid","cases":["api"],"stage":"static","args":{"counters":{"hits":["panic"]}},"outputs":{"api":["hits"]}},
    {"op":"evidence.bound","cases":["runtime"],"stage":"release","args":{"requirement":"运行时记录"},"outputs":{"runtime":["expected","fired"]}}
  ]
}
```

2. **stages.json**（schema 1 计划，所有计划都必须完整列出）：

```json
{
  "schema": 1,
  "rules": {
    "DEMO-API-001": [
      {"op": "symbol.forbid", "cases": ["api"], "stage": "static"},
      {"op": "evidence.bound", "cases": ["runtime"], "stage": "release"}
    ]
  }
}
```

规则：

- `stages.json` 中每个规则必须与计划步骤按下标完全一致（`op`、`cases`、顺序、数量）；不得出现孤立 ID、漏项、错操作或重复键。
- 同一规则禁止同时使用 schema 2 内联阶段和 `stages.json`。
- 指定 `ci` 的阶段步骤只在 `yofut check --ci` 或 `--release` 执行；默认 `check` 只执行 `static`。
- 全部步骤延期的规则覆盖状态为 `deferred`，不读取证据、不触发 `YF-BASE-003`；混合规则保留活动结果和延期步骤列表。
- 阶段表、内联阶段进入锁的 `stagesDigest`；修改或删除阶段表后冻结检查失败，必须显式 `yofut lock --update` 迁移。

## 4. 批准输入（inputs/manifest.json）

`artifact.*` 操作不直接接收任意路径，而是通过批准输入清单绑定 `.yofut/inputs/manifest.json`：

```json
{
  "schema": 1,
  "inputs": [
    {
      "name": "frozen-src",
      "path": "approved/source-manifest.json",
      "digest": "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
      "kind": "frozen-source"
    },
    {
      "name": "release-elf",
      "path": "approved/fw.elf",
      "digest": "sha256:...",
      "kind": "elf"
    }
  ]
}
```

- 字段只允许 `name`、`path`、`digest`、`kind`。
- `path` 必须是工作区内相对路径，不能含通配符、`..`、盘符或越界链接。
- 条目按需惰性读取：未在活动步骤使用的输入不 stat/散列；只有活动步骤使用到的输入才校验存在性、普通文件、大小上限（16 MiB）和 SHA-256。
- 明确为 `frozen-source` / `source-manifest` / `rule-manifest` / `rules-manifest` / `frozen-source-list` 的输入才可能使 `artifact.digest` 归入 `static`；未知 `kind` 按 `release` 处理。
- 缺失输入返回 `input_missing`，摘要不符/非法返回 `input_invalid`，不能填 0 通过。

## 5. 生产证据

发布阶段的 `evidence.bound` 读取 `.yofut/evidence/<ID>.json`。证据由私有 CI 的受控采集器生成，候选工具本身不运行采集器，也不修改证据。

### 5.1 证据包格式

```json
{
  "schema": 1,
  "rule": "DEMO-API-001",
  "ruleDigest": "sha256:<规则 TOML 摘要>",
  "collector": "demo-collector",
  "collectorDigest": "sha256:<采集器摘要>",
  "project": "demo",
  "target": "demo",
  "sourceDigest": "sha256:<目标源码摘要>",
  "tool": "demo-tool",
  "toolDigest": "sha256:<工具实际可执行摘要>",
  "scenarios": ["runtime"],
  "artifact": {
    "path": ".yofut/evidence/artifacts/DEMO-API-001.json",
    "digest": "sha256:<原始记录摘要>"
  },
  "facts": {
    "records": [{"case": "runtime", "expected": "fired", "fired": "fired"}]
  }
}
```

强绑定要求（发布用）：

- `artifact.path` 必须位于 `.yofut/evidence/artifacts/` 下，普通文件，不含 `..`、不指向 `fixtures`、不越界；摘要必须匹配。
- 原始观察记录（`artifact` 文件）必须为 JSON，包含 `request` 对象，字段与当前上下文逐字段一致：
  - `rule`、`ruleDigest`（当前规则）、`sourceDigest`（当前目标源码摘要）、`project`、`target`、`planDigest`（当前计划文件 SHA-256；无计划的旧规则为空字符串）、`scenarios`（与证据包场景集合一致）。
- 原始记录的 `facts` 必须与证据包 `facts` 完全一致，拒绝替换观察值或重复字段。
- `collector` + `collectorDigest` 必须与 `trust approve-collector` 的批准项匹配；采集器若绑定了文件路径还会复核实际文件摘要。
- `tool` + `toolDigest` 必须与当前批准的 `trust approve-tool <tool> <path>` 实际文件摘要一致。
- 旧格式证据（缺少 `request` 强绑定）仍可读取，但发布时标记 `evidence_unbound`，不获得发布资格。
- 当前期望的 `ruleDigest`、`sourceDigest`、`planDigest`、`scenarios` 可通过只读命令获取：

```sh
yofut evidence list --format json --root <业务根>
yofut evidence status --release --format json --root <业务根>
yofut evidence verify --format json --root <业务根>
```

`evidence list` 不读取证据；`status` 分类为 `deferred`、`missing`、`unapproved`、`expired`、`artifact_missing`、`unbound`、`invalid`、`verifiable`；`verify` 为只读完整验证，退出码 `2`（不完整/未批准/过期/缺产物）、`1`（完整证据发现规则违规）、`0`（通过）。

### 5.2 信任审批命令

```sh
# 采集器：名称 + sha256:摘要
yofut trust approve-collector demo-collector sha256:<摘要> --root <业务根>

# 工具：名称 + 真实可执行路径（摘要自动计算并复核）
yofut trust approve-tool demo-tool /path/to/tool --root <业务根>

# 查看/撤销
yofut trust list --root <业务根>
yofut trust revoke-tool <名称> [路径] --root <业务根>
yofut trust revoke-collector <名称> --root <业务根>
```

审批信息保存在 `.yofut.trust.json`，属于业务仓库私有状态，不应提交到公共仓库；未批准的工具不会启动。

## 6. 集成与验证流程

1. 写规则与夹具（`.yofut/rules`、`.yofut/fixtures`）。
2. 写计划（`.yofut/plans`）与需要的 `stages.json` / schema 2 内联阶段。
3. 写私有预设并用 `.yofut.toml` 的 `extends` 引用；确保 `[policy] directories = [".yofut"]`。
4. 加载与夹具自测：

   ```sh
   yofut verify --format json --root <业务根>
   yofut facts verify --format json --root <业务根>
   yofut rules --format json --root <业务根>
   yofut explain DEMO-API-001 --root <业务根>
   ```

5. 生成并提交锁：

   ```sh
   yofut lock --update --strategy exact --root <业务根>
   ```

6. 日常与 CI 检查：

   ```sh
   yofut check --root <业务根>                    # 默认 static
   yofut check --ci --frozen --format json --root <业务根>
   yofut check --mode basic --format json --root <业务根>
   ```

7. 发布前准备真实证据与信任审批，然后执行：

   ```sh
   yofut evidence verify --format json --root <业务根>
   yofut check --release --frozen --format json --root <业务根>
   ```

8. 规则、计划或阶段发生变化后，显式更新锁；`--frozen` 会拒绝漂移，普通检查只提示迁移而不静默改写锁。

常见原因码：

| 原因码 | 含义 |
|---|---|
| `input_missing` / `input_invalid` | 缺批准输入，或路径/摘要非法 |
| `baseline_missing` | 计划声明了 `baseline=approved` 但缺批准基线 |
| `scope_empty` | 作用域没有匹配到源码 |
| `field_missing` / `scenario_unresolved` | 记录缺断言字段或场景没有可信事实 |
| `unknown_edges` / `unknown_edges_partial` | 调用图存在未知边；日常提示并在发布阻断 |
| `guard_unproven` | 无法证明守卫/数据流条件 |
| `isr_no_entry` / `root_missing` | 没有可用于证明的入口 |
| `evidence_missing` / `evidence_corrupt` / `collector_unapproved` / `tool_unapproved` / `evidence_expired` / `evidence_unbound` | 生产证据缺失、损坏、未批准、过期或缺少强绑定 |
| `config_error` | 规则、计划、阶段或配置结构错误 |

## 7. 编写检查清单

- [ ] 规则 ID 合法且未占用 `YF`；规则/计划/夹具名称一致。
- [ ] `status=implemented` 的规则有真实夹具；`partial` 列出 `uncovered`。
- [ ] `facts-v1` 断言语义与命中/通过夹具相反相成：命中夹具确实失败，通过夹具确实全部通过。
- [ ] 计划 `include` 不扩大项目范围；步骤 `cases` 不重不漏；`outputs` 字段与断言完全一致。
- [ ] 外部证据步骤显式标记或推断为 `release`/`ci`；没有把本地日常检查误当发布验收。
- [ ] 批准输入与证据只引用工作区内安全路径和 sha256；不引用 `fixtures`、不越界链接。
- [ ] 计划/阶段改动后执行 `yofut lock --update`，CI 使用 `--ci --frozen`；发布使用 `--release --frozen` 并准备真实证据与信任审批。
- [ ] 私有规则、夹具、采集器、证据、基线、例外和信任文件不提交到公共仓库，也不写入公共文档或发布包。