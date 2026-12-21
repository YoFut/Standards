# 开发进度记录

更新时间：2026-12-22  
当前分支：`dev`  
当前阶段：M0 与 M1 已完成并验收；M2–M5 未开始。

## 仓库与工具链核实

- Git 远端已核实为 `origin https://github.com/YoFut/Standards.git`，模块名为 `github.com/YoFut/Standards`（与远端一致，无需采用假设名）。
- 实际 Go 工具链：`go1.22.2 windows/amd64`，`go.mod` 固定 `go 1.22`。
- 直接依赖：`github.com/BurntSushi/toml v1.5.0`（拒绝未知字段的 TOML 解析）、`golang.org/x/tools v0.23.0`（`go/packages`、`go/analysis`、`go/ast/inspector`）；`go.sum` 已生成并固定。
- 实际验证平台：`windows/amd64`。`linux/amd64` 未在本机执行（已添加 `.github/workflows/ci.yml` 模板，尚未在远端运行）。

## 阶段完成情况

### M0　仓库与规则模型（已完成）

- 建立 `go.mod`、`cmd/yofut`、`internal/{config,catalog,runner,report}`、`rules`、`presets`、`fixtures`、`tests`。
- 内嵌资源入口 `assets.go` 使用包相对路径 `//go:embed rules/*/YF-*.toml presets/*.toml fixtures/YF-*`，二进制在项目目录与中文路径外仍可读取目录。
- 公共规则表共登记 **62** 条独立 ID（`rules/<类别>/<ID>.toml`），保留原始编号，无别名替代主键：
  - YF-BASE-001..006（6）
  - YF-GO-001..009（9）、YF-DB-001..007（7）
  - YF-TS-001..006（6）、YF-JS-001..003（3）、YF-WEB-001..003（3）、YF-REACT-001..003（3）、YF-VUE-001..003（3）、YF-NODE-001..003（3）
  - YF-C-001..007（7）、YF-CPP-001..003（3）、YF-RS-001..009（9）
- 规则状态：`implemented` 2 条（YF-GO-001、YF-GO-009），`planned` 60 条且均填写 `missing_evidence`；无 `partial`。
- 预设：`presets/` 15 个（含 `starter-go`），支持继承解析、多路径去重、级别强度合并与继承环检测。
- 已实现 `rules`、`explain`、`docs generate`、`docs check`；规则参考页生成于 `docs/rules.generated.md`，包含总数、支持状态、按语言覆盖率、边界说明与缺失证据，无时间戳与绝对路径。
- CI 模板 `.github/workflows/ci.yml` 运行测试、vet、构建并调用编译产物执行 `docs check`。

### M1　最小可运行版本（已完成）

- 已实现命令：`version`、`init`、`doctor`、`rules`、`explain`、`lint`、`check`、`verify`、`docs generate/check`、`lock --update`；`baseline create/prune` 返回明确的“尚未实现”错误（退出码 2），不提供空成功占位。
- `init --preset starter-go` 生成 `.yofut.toml` 与 `.yofut.lock`（JSON，含 schema、CLI 版本、规则目录摘要、预设摘要、配置摘要、工具版本与平台工具摘要），相同输入幂等，存在不同内容时拒绝覆盖；不修改业务 `go.mod` 与源码。
- 仅显式选择的 `starter-go` 预设可执行，仅含 YF-GO-001、YF-GO-009；报告 `releaseEligible=false` 并带“非发布用途：starter-go 仅为最小可运行示例，未覆盖完整 backend-go 规则”说明。
- YF-GO-001、YF-GO-009 使用 `go/analysis` 与 `go/types` 真实包加载（`go/packages`）：
  - 覆盖导入别名、点导入、局部同名函数、测试包、函数变量直接别名（函数局部与包级）、启动入口 `main.main` 例外；`main` 包普通业务函数不豁免。
  - 诊断位置为 1 起始，列为 UTF-8 字节位置；按路径、行、列、ID、符号排序。
  - 包加载/类型错误、工具缺失、工具输出损坏与内部异常统一返回 2 并保留已收集诊断；默认离线（`GOPROXY=off`、`GOTOOLCHAIN=local`、`GOWORK=off`），不执行仓库脚本。
- JSON 报告包含 `coverage`、`diagnostics`、`summary`、`tools`、`lockDigest`、`failures`、`skipped`、`exceptions.hits`、`baseline.hits` 与可读 `notice`；JSON 模式 stdout 仅输出单个 JSON 对象。
- 夹具：`fixtures/YF-GO-001/{hit,pass}`、`fixtures/YF-GO-009/{hit,pass}`；正反夹具已在临时 Go 模块中实测命中与通过。

## 验收记录

平台：`windows/amd64`，Go `go1.22.2`，以下均为编译后二进制与真实临时 Go 模块执行结果。

| 验收 | 命令 | 退出码 | 证据 / 结果 |
|---|---|---|---|
| A01 | `go test ./tests -run TestA01RuleCatalogValidation -v`（包含于 `go test ./...`） | 0 | `tests/acceptance_m0_test.go`：62 条规则逐条可查；重复 ID、未知字段、错误等级、继承环均返回错误并带路径/行定位；坏配置二进制返回 2 |
| A02 | `go test ./tests -run TestA02EmbeddedCatalogOutsideRepo -v` | 0 | `tests/acceptance_m0_test.go`：二进制复制到中文路径并在项目目录外执行 `rules`/`explain` 成功；未知 ID 返回 2 |
| A03 | `go test ./tests -run TestA03DocsGenerateDeterministic -v` | 0 | `tests/acceptance_m0_test.go`：两次生成字节一致；手改后 `docs check` 返回 2 且不修改原文件；仓库 `docs/rules.generated.md` 校验通过 |
| A04 | `go test ./tests -run TestA04InitIdempotentAndRefuseOverwrite -v` | 0 | `tests/acceptance_m1_test.go`：首次成功、重复幂等、配置不同拒绝覆盖返回 2、业务 `go.mod`/源码未变 |
| A05 | `go test ./tests -run TestA05Go009AliasAndShadow -v` | 0 | `tests/acceptance_m1_test.go`：`fmt.Println`、别名 `fmt.Printf` 各 1 条 YF-GO-009，退出 0；局部同名 `Println` 零诊断；清除后零诊断 |
| A06 | `go test ./tests -run TestA06Go001ScopeExclusions -v` | 0 | `tests/acceptance_m1_test.go`：服务函数 panic/别名 `os.Exit` 命中 YF-GO-001 退出 1；测试函数与 `main.main` 排除；`main` 包业务函数命中 |
| A07 | `go test ./tests -run TestA07ToolAndLoadFailures -v` | 0 | `tests/acceptance_m1_test.go`：无源码、损坏 Go 包、工具缺失、输出损坏、故障与违规并存均返回 2，JSON 可解析且无虚假 `passed` |
| A08 | `go test ./tests -run TestA08ReleaseAndLockAndLinks -v` | 0 | `tests/acceptance_m1_test.go`：starter 发布拒绝、普通 starter 检查退出 0 且无发布资格、`backend-go` 因 planned 强制项返回 2、配置降级/锁漂移/越界链接均返回 2；`lock --update` 显式更新后 `verify` 通过 |
| 首轮实验 | `go test ./tests -run TestFirstRoundExperiment -v` | 0 | `tests/acceptance_m1_test.go`：Report/Stop 样例警告 1、错误 1、退出 1；删除 Stop 后退出 0 保留警告；移除 Report 后零诊断 |
| 夹具 | `go test ./tests -run TestImplementedRuleFixtures -v` | 0 | `tests/acceptance_m1_test.go`：YF-GO-001/hit 2 条、pass 0 条；YF-GO-009/hit 1 条、pass 0 条 |
| 基础命令 | 见下方“实际命令与退出码” | 0 | 编译产物 `version`/`rules`/`explain`/`docs check` |

### 实际命令与退出码（2026-12-22，Windows 11，GOTOOLCHAIN=local）

| 命令 | 退出码 |
|---|---|
| `gofmt -l .`（无输出） | 0 |
| `go test ./... -count=1` | 0 |
| `go vet ./...` | 0 |
| `go build -o ./yofut.exe ./cmd/yofut` | 0 |
| `./yofut.exe version` | 0 |
| `./yofut.exe rules` | 0 |
| `./yofut.exe explain YF-GO-009` | 0 |
| `./yofut.exe docs check` | 0 |

## 未实现规则与未验证项

- 以下 60 条规则为 `planned`，无检查器实现，均带缺失证据，不会报告为通过：YF-BASE-001..006、YF-GO-002..008、YF-DB-001..007、YF-TS-001..006、YF-JS-001..003、YF-WEB-001..003、YF-REACT-001..003、YF-VUE-001..003、YF-NODE-001..003、YF-C-001..007、YF-CPP-001..003、YF-RS-001..009。
- C/C++、Rust、PlatformIO/Xtensa 工具链、TypeScript/Vue/React/Node 工具链未在本机验证；未执行固件 A/B、实板、跨仓契约与黄金向量验收（属于 M3–M5）。
- `linux/amd64` 尚未实际执行（CI 模板已提供但未运行）。M5 仅计划验证 GitHub Releases 归档，尚未执行发布。
- 例外与基线的命中应用尚未实现（M2）；当前仅校验 `.yofut.exceptions.toml` 与 `.yofut.baseline.json` 的结构、精确匹配字段与过期时间，报告命中计数保持 0。
- `baseline create/prune` 当前明确返回 2；未提供任何自动修复或运行时 SDK。

## 阻塞与下一阶段

- 阻塞项：无。
- 下一阶段：先按 docs/local-policy.md 完成本地加载器与隔离测试，再进行 M2（执行框架与 Service）。先复验本阶段，再接入受控子进程、超时、输出限制、原生诊断映射、基线与例外，完成 YF-BASE、Go 与数据库规则、`go vet -vettool` 或独立分析器入口，并只读生成 示例服务 接入差异报告；通过 A09–A11 后更新本文件。
