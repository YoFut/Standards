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

全局参数 --root 指定工作根，默认当前目录。--format 支持 text 和 json。文本模式新增终端交互参数：`--color auto|always|never`（默认 auto，遵循 NO_COLOR/FORCE_COLOR/TERM=dumb/CI）、`--progress auto|tty|plain|none`（默认 auto；TTY 动态 spinner，非 TTY/CI 每阶段一行；JSON 模式始终关闭）、`--group-by rule|file|kind`（默认 rule；错误/阻断先于警告）、`--width auto|N`（默认 auto 读取终端列数，CJK 宽度 2，回退 100）、`--max-issues N`（0 不截断）、`--verbose`（实时逐条诊断并取消截断）、`--quiet`（仅错误/故障与摘要）、`--no-color`/`--no-progress`。默认 rule 分组为规则级折叠（规则标题/修复只显示一次，逐条命中为紧凑定位行，长路径中间省略），file/kind 分组使用紧凑行；帮助与各文本子命令统一使用调色板，JSON 与非 TTY 默认无色。流式进度与诊断计数写 stderr，最终文本报告写 stdout；JSON 模式 stdout 仍为单个 JSON 对象且不混入 ANSI 或进度。--ci 不改变 warn 级别。退出码 0 表示所请求检查成功，可含警告；1 表示规则违反；2 表示调用、配置、锁、覆盖、工具或内部故障。优先级 2 高于 1 高于 0。示例与 CI 应调用编译后的程序验证退出码，go run 可能改变退出码。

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
