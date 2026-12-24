# YoFut Standards

YoFut Standards 是一个面向多语言工程的**单文件离线质量检查 CLI**。它面向开发机与 CI，内置公共规则、预设、分析计划与兼容矩阵，不链接业务项目、不执行被检查仓库的脚本，分析所需外部工具必须显式发现并批准。

- **单 EXE / 单二进制**：Windows amd64 与 Linux amd64，内嵌公共规则与预设，不依赖 npm、PyPI 或 Go 工具包。
- **多语言规则**：Go、Rust、C/C++、TypeScript/JavaScript、React、Vue、Node.js 与嵌入式（PlatformIO / ESP32）预设。
- **分阶段执行**：默认只跑 `static`；`--ci` 增加显式 CI 步骤；`--release` 执行完整发布证据与门禁。
- **三种分析模式**：`basic` 纯内置、零外部进程；`auto` 叠加已批准原生增强；`native` 要求所需原生能力可用。
- **可审计**：锁文件、工具信任审批、生产证据强绑定、结构化 JSON 报告与稳定退出码。

## 安装

仅通过 [GitHub Releases](https://github.com/YoFut/Standards/releases) 分发预编译程序，首批支持 Windows 与 Linux amd64。安装脚本会校验 `SHA256SUMS` 并配置当前用户的 PATH（无需管理员权限）：

- Linux amd64
  ```sh
  curl -LsSf https://github.com/YoFut/Standards/releases/latest/download/install.sh | sh
  ```
- Windows · PowerShell 7+（pwsh，默认脚本）
  ````powershell
  pwsh -ExecutionPolicy ByPass -c "irm https://github.com/YoFut/Standards/releases/latest/download/install.ps1 | iex"
  ````

- Windows · Windows PowerShell 5.1（兼容脚本，需先下载再执行）
  ````powershell
  irm https://github.com/YoFut/Standards/releases/latest/download/install-pwsh5.ps1 -OutFile install-pwsh5.ps1
  powershell -ExecutionPolicy ByPass -File .\install-pwsh5.ps1
  ````

Windows 默认脚本 `install.ps1` 面向 PowerShell 7+（无 BOM，支持 `irm | iex` 管道执行）；`install-pwsh5.ps1` 作为向后兼容脚本提供给 Windows PowerShell 5.1（UTF-8 BOM，需下载后执行，避免 BOM 影响 `irm | iex`）。

CI 或需要可复现环境时固定版本安装（推荐）：

- Linux amd64
  ```sh
  curl -LsSf -o install.sh https://github.com/YoFut/Standards/releases/download/v0.6.3/install.sh
  sh install.sh --version 0.6.3 --no-modify-path
  ```

- PowerShell 7+（默认脚本）
  ```powershell
  irm https://github.com/YoFut/Standards/releases/download/v0.6.3/install.ps1 -OutFile install.ps1
  .\install.ps1 -Version 0.6.3 -NoModifyPath
  ```

- Windows PowerShell 5.1
  ```powershell
  irm https://github.com/YoFut/Standards/releases/download/v0.6.3/install-pwsh5.ps1 -OutFile install-pwsh5.ps1
  .\install-pwsh5.ps1 -Version 0.6.3 -NoModifyPath
  ```

详细参数、环境变量、PATH 行为与安全边界见 [安装说明](docs/installation.md)。也可以下载对应平台压缩包、核对 `SHA256SUMS` 后手动解压。安装后重新打开终端（或按脚本提示 `source`），再确认：

```sh
yofut version
```

## 快速开始

在任意项目根目录初始化并按需检查：

```sh
yofut init --preset starter-go --root <项目目录>
yofut doctor --root <项目目录>
yofut verify --root <项目目录>
yofut check --mode auto --format json --root <项目目录>
```

常见调用：

| 场景 | 命令 |
|---|---|
| 默认静态检查（不读取外部证据） | `yofut check --root <目录>` |
| 快速内置静态检查 | `yofut check --mode basic --root <目录>` |
| 自动叠加已批准原生工具 | `yofut check --mode auto --root <目录>` |
| 要求原生能力（缺失即失败） | `yofut check --mode native --root <目录>` |
| CI 冻结检查（含显式 CI 步骤） | `yofut check --ci --frozen --format json --root <目录>` |
| 完整发布检查（严格锁、信任与证据） | `yofut check --release --frozen --format json --root <目录>` |
| 工作区/多工程 | `yofut discover --format json --root <工作区>`，配合 `--project <目标名>` |
| 终端实时文本 | `yofut check --format text --progress auto --group-by rule --root <目录>` |

退出码：

- `0`：规则通过（可含警告）。
- `1`：存在规则违反（`forbid` / `error` 诊断）。
- `2`：配置、锁、覆盖、工具、包含/排除范围或内部故障；故障优先于规则违反。

规则通过的发布报告才可能标记 `releaseEligible=true`；普通检查报告永远不可发布。

## 阶段与模式

一次 `check` 按阶段执行：

| 调用 | 执行阶段 |
|---|---|
| `yofut check` | `static`（默认） |
| `yofut check --ci` | `static` + 显式 `ci` 步骤 |
| `yofut check --release` | 全部步骤（`static` + `ci` + `release`）；优先于 `--ci` |
| 仅 `--frozen` | 只严格校验锁，不提升阶段 |

- 默认可在本地日常运行静态检查；`evidence.bound`、布局/镜像等步骤默认延期到发布阶段，日常仅显示 `deferred`，不会触发 `YF-BASE-003`。
- `--release` 拒绝 `--mode basic` 与 `--project` 子集，要求精确/严格锁、已批准工具与完整证据。
- 分析模式与阶段正交：`basic` 不启动任何外部进程；`auto` 使用已批准工具作为可选增强；`native` 要求强制工具可用。

更细的阶段表（`stages.json` / schema 2 内联阶段）与旧锁迁移见 [M6.3 迁移说明](docs/m6.3-migration.md)。

## 配置与工作区

项目根配置为 `.yofut.toml`，锁文件为 `.yofut.lock`（JSON）。最小示例：

```toml
schema = 1
extends = ["starter-go"]

[project]
name = "example"
include = ["**/*.go"]
exclude = ["vendor/**"]
```

- **预设**：Go / Rust / C/C++ / 前端 / 嵌入式等预设在 `presets/`，可按需组合并继承。
- **锁策略**：schema 2 支持 `range`（系列策略，补丁不漂移）与 `exact`（固定工具版本与摘要）；锁漂移返回 `2`，需显式执行 `yofut lock --update [--strategy range|exact]`。发布要求完整锁。
- **工具信任**：外部工具必须显式批准真实路径与摘要：

  ```sh
  yofut trust list --root <工作区>
  yofut trust approve-tool go <go 可执行路径> --root <工作区>
  yofut trust approve-tool rustc <rustc 路径> --root <工作区>
  yofut trust approve-tool gcc <编译路径> --root <工作区>
  ```

- **本地规则与私有策略**：通过 `[policy] directories = [".yofut"]` 显式启用，公共与私有来源物理隔离，详见 [本地策略](docs/local-policy.md)。
- **生产证据**：`evidence.bound` 步骤发布的证据需要批准采集器、批准工具与原始记录强绑定：

  ```sh
  yofut evidence list --format json --root <工作区>
  yofut evidence status --release --format json --root <工作区>
  yofut evidence verify --format json --root <工作区>
  ```

  旧格式证据可读取，但缺少可信绑定不能获得发布资格。

## 常用命令

| 命令 | 用途 |
|---|---|
| `yofut version` / `rules` / `explain <ID>` | 查看版本、规则列表与规则说明 |
| `yofut init --preset <名>` | 初始化 `.yofut.toml` 与锁 |
| `yofut discover` | 只读列出工作区目标与归属 |
| `yofut doctor [--deep]` | 检查配置、工具、能力与规则实现 |
| `yofut verify` | 校验配置、锁、预设、例外、基线与规则自测 |
| `yofut check` / `lint` | 执行检查（`lint` 默认 basic，不具发布资格） |
| `yofut lock --update [--strategy range|exact]` | 生成或迁移锁文件 |
| `yofut trust ...` | 管理工具与采集器信任审批 |
| `yofut facts verify` | 离线验证本地 facts-v1 规则夹具 |
| `yofut evidence list|status|verify` | 只读列出、分类与验证生产证据 |
| `yofut baseline create|prune` | 生成或收缩基线 |
| `yofut contract verify` | 只读契约与黄金向量校验 |
| `yofut compatibility check|matrix` | 兼容目标矩阵探测与生成 |
| `yofut docs generate|check` | 生成或只读核验规则参考页 |

文本模式支持 `--color auto|always|never`、`--progress auto|tty|plain|none`、`--group-by rule|file|kind`、`--width auto|N`、`--max-issues N`、`--verbose`、`--quiet`；TTY 动态进度显示百分比、实时耗时、当前目标/引擎与文件/包级子阶段（不使用进度条），plain/CI 输出低频阶段进度与心跳；JSON 模式始终保持单个 JSON 对象且不混入颜色或进度。完整参数见 `yofut --help` 与 [接口约定](docs/interfaces.md)。

## 在 CI 中使用

建议固定版本并核对摘要，不跟随 `latest`：

```yaml
- name: Install yofut
  run: |
    curl -LsSf -o install.sh \
      https://github.com/YoFut/Standards/releases/download/v0.6.3/install.sh
    sh install.sh --version 0.6.3 --no-modify-path --install-dir "$HOME/.local/bin"
    echo "$HOME/.local/bin" >> "$GITHUB_PATH"

- name: Run yofut
  run: yofut check --ci --frozen --format json --root .
```

Windows runner 使用默认脚本 `install.ps1 -Version 0.6.3 -NoModifyPath -InstallDir ...`（PowerShell 7+），Windows PowerShell 5.1 使用 `install-pwsh5.ps1 -Version 0.6.3 -NoModifyPath -InstallDir ...`；退出码 `2` 视为阻断故障，`1` 视为规则违规。完整发布检查使用 `check --release --frozen`，并需准备精确锁、工具审批与生产证据。

## 文档导航

- **用户指南**
  - [安装说明](docs/installation.md)：安装脚本、固定版本、PATH 与安全边界
  - [应用项目规则](docs/application.md)：Go、数据库、TypeScript/JavaScript/React/Vue/Node.js
  - [固件项目规则](docs/firmware.md)：C/C++、Rust、PlatformIO / ESP32
  - [规则执行、例外与升级](docs/policy.md)：预设、基线、例外与规则维护
  - [本地规则与私有策略](docs/local-policy.md)：`.yofut` 目录、本地规则与来源隔离
- **参考**
  - [接口约定](docs/interfaces.md)：CLI、JSON 报告、退出码、锁与证据格式
  - [M7 语义事实与最低证据](docs/m7.md)：规则能力声明、双状态门禁、事实协议、语言适配器与执行隔离
  - [M6.3 分阶段检查迁移](docs/m6.3-migration.md)
  - [兼容矩阵与目标版本](docs/compatibility.md)
  - [规则参考页](docs/rules.generated.md)
  - [规则能力清单](docs/m6-capabilities.md)
- **开发与验收**
  - [M8 存量规则语义化与证据门禁](docs/m8.md)：规则证据迁移、来源分级、覆盖缺口门禁与四态回归
  - [M8 规则证据迁移台账](docs/m8-rule-audit.md)：已声明规则与遗留规则清单
  - [开发说明](docs/development.md)、[M6.3 进度](docs/m6.3-progress.md)、[历史进度索引](docs/progress.md)
  - 打包说明见 [packaging/README.md](packaging/README.md)

## 开发构建

需要 Go `1.26.10`：

```sh
go build -o yofut ./cmd/yofut
go test ./...
go vet ./...
go run ./cmd/yofut docs check
```

本地候选包装（不覆盖历史对照包）：

```sh
go run ./cmd/yofut-package -root . -out .tmp_overnight/dist -version <版本>
go run ./cmd/yofut-package -verify-only -out .tmp_overnight/dist
```

当前仓库处于开发候选线 `0.6.3-dev`，正式 GitHub Release 尚未发布；tag `v*` 推送后由发布工作流校验产物并上传归档、`SHA256SUMS` 与安装脚本。

## 使用边界

- 工具默认离线运行，不自动下载 SDK、分析器或依赖；分析 Go 包仍需本机 Go 工具链，其他语言的原生增强工具需按需批准。
- 不执行被检查仓库的脚本，不写业务源码，不向浏览器分发检查器。
- 未实现的强制检查不会报告为通过；`deferred` 不视为通过；缺少可信证据、未批准工具或不完整证明不会获得发布资格。
- 本仓库只分发主机工具、公共规则、配置和测试数据；业务项目的私有规则不随本项目分发。

## 许可证

自有代码、规则、文档与示例采用 [Apache-2.0](LICENSE)；第三方组件沿用其原许可。