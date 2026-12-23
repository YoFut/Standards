# 固件项目指南（C/C++、Rust、PlatformIO）

本页面向嵌入式/固件开发者：如何为 PlatformIO 与 Rust 工程配置检查、批准交叉工具链、理解每条规则以及准备发布证据。通用级别/基线/例外见 [执行约定](policy.md)；自定义规则见 [私有规则编撰指南](local-policy.md)。

## 1. 第一次接入

### PlatformIO / C / C++ 工程

```toml
# .yofut.toml（单工程）
schema = 1
extends = ["embedded-esp32"]      # 或 ["c"] / ["cpp"]

[project]
name = "firmware"
include = ["src/**/*.cpp", "src/**/*.c", "src/**/*.h", "include/**/*.h"]
exclude = [".pio/**", "lib/**", "build/**"]

[policy]
directories = [".yofut"]          # 需要私有规则时启用
```

PlatformIO 的 `platformio.ini` 会被只读解析：支持 `default_envs`、`extends`、`boards_dir`、`${env.X}`/`${section.key}`/`${platformio.X}`/`${this.X}` 变量、列表变量展开；多个环境分别观测；`board_build.mcu` 与 board 定义冲突会单列并按显式覆盖处理。变量循环、继承环或无法解析的变量会明确警告或拒绝。

### Rust / Cargo 工程

```toml
schema = 1
extends = ["rust"]

[project]
name = "firmware-rs"
include = ["src/**/*.rs", "Cargo.toml"]
exclude = ["target/**"]
```

项目隔离工具链（例如工作区内的 `.tools/rustup` / `.tools/cargo` 或项目自定义别名）使用 schema 2 工作区声明，不依赖全局环境变量：

```toml
schema = 2
[workspace]
name = "firmware-ws"
extends = ["base"]

[toolchains.rust]
provider = "rustup"
channel = "demo-esp-1.90.0.0"     # 项目自定义别名需 allow_custom = true
target = "xtensa-esp32s3-none-elf"
rustup_home = ".tools/rustup"
cargo_home = ".tools/cargo"
allow_custom = true

[[projects]]
name = "fw"
root = "."
kind = "cargo"
extends = ["rust"]
include = ["src/**/*.rs"]
exclude = ["target/**"]
```

- 未配置时 CLI 也会只读自动发现项目 `rust-toolchain.toml`、`.cargo/config.toml` 中的 target 与 `.tools/rustup`/`.tools/cargo`；符号链接不得越出工作区。
- 目标能力（如 `xtensa-esp32s3-none-elf`）会与工具链报告的目标列表核对；不支持的通道/目标直接拒绝，不执行工具。
- `clippy-driver` 需要真实路径与摘要批准；工具摘要变化后重新要求批准。

### 工具批准与检查

外部工具默认不执行，先发现再审批：

```sh
yofut doctor --root <固件目录>                     # 发现 PlatformIO 环境、交叉编译器、Rust 工具链
yofut trust approve-tool gcc <交叉 gcc 真实路径> --root <固件目录>
yofut trust approve-tool rustc <项目 rustc 路径> --root <固件目录>
yofut trust approve-tool cargo <项目 cargo 路径> --root <固件目录>
yofut trust approve-tool clippy <cargo-clippy 路径> --root <固件目录>
yofut trust approve-tool node <node 路径> --root <固件目录>   # 仅当前端规则需要时
```

- PlatformIO 交叉编译器按显式配置 → 可信 `compile_commands.json` → `platform_packages` → `PLATFORMIO_PACKAGES_DIR` → `PLATFORMIO_CORE_DIR/packages` → `~/.platformio/packages` → PATH 的优先级发现。
- 未批准的交叉编译器只输出一条聚合警告并给出影响翻译单元数，不会启动；不能以宿主 GCC 冒充交叉编译器。
- GCC/G++ 执行证据会保存实际 `-dumpmachine` 目标、参数、包含路径与宏；缺少生成头文件单独分类为 `missing_generated_header`。
- `basic`/`auto` 在缺少原生工具时仍给出内置词法结果；`native`/`release` 要求强制工具可用。工具发现不下载 SDK，不运行项目脚本。

```sh
yofut check --mode basic --format json --root <固件目录>
yofut check --mode auto --format json --root <固件目录>
yofut check --mode native --format json --root <固件目录>
yofut check --ci --frozen --format json --root <固件目录>
yofut lock --update --strategy exact --root <固件目录>
```

## 2. C 与 C++ 规则

| 规则 | 默认级别 | 什么情况会命中 | 如何修复 |
|---|---|---|---|
| `YF-C-001` | forbid | 调用 `gets`、`strcpy`、`strcat`、`sprintf`、`vsprintf` | 改用带显式容量的函数，检查 `snprintf` 负值与截断 |
| `YF-C-002` | error | 用 `atoi`、`atol`、`atoll`、`atof`、`strtok` 解析外部协议 | 校验完整输入、范围与终止位置，使用独立解析状态 |
| `YF-C-003` | error | 使用 VLA 或 `alloca` | 使用固定容量或调用方提供的缓冲区 |
| `YF-C-004` | error | 格式串不安全、非 void 路径缺返回值、返回局部地址 | 修正格式串、返回路径与对象生命周期 |
| `YF-C-005` | warn | 窄化、符号改变、隐式双精度提升 | 先验证范围再显式转换；开启 `-Wconversion -Wsign-conversion -Wdouble-promotion` |
| `YF-C-006` | error | 冻结协议直接写原生对象内存、位域或宽度依赖平台的整数 | 使用指定序列化函数与字节向量，明确宽度和端序 |
| `YF-C-007` | warn | 任务函数静态栈帧超过预算，或动态栈无上界 | 读取 `-fstack-usage` 的 `.su`，按板型/任务配置调整预算 |
| `YF-CPP-001` | error | 无异常固件业务使用 `throw`/`try`/`catch` 或依赖 RTTI | 返回明确状态；先验证 SDK 兼容性再考虑改编译选项 |
| `YF-CPP-002` | warn | 非适配层的 `reinterpret_cast`、C 风格指针转换、拥有资源的裸指针 | 集中底层转换并明确所有权 |
| `YF-CPP-003` | error | 直接复制或用 `memset` 清零非平凡 C++ 对象 | 使用合法构造/赋值/析构 |

C/C++ 检查使用实际宏、包含路径、编译数据库和 board/框架参数；标准头、SDK 头、同名用户函数、注释和字符串应有负例。主机工具无法解析目标专用内建函数时报告覆盖缺口，禁止假装已检查。

## 3. Rust 规则

| 规则 | 默认级别 | 什么情况会命中 | 如何修复 |
|---|---|---|---|
| `YF-RS-001` | error | 生产业务 `unwrap`、`expect`、`unwrap_err`、`expect_err` | 改用 `Result` 传播或显式 `match` |
| `YF-RS-002` | error | 正常输入错误经 `panic!`、`todo!`、`unimplemented!`、`unreachable!` 退出 | 返回协议错误；测试断言与唯一 `panic_handler` 单独处理 |
| `YF-RS-003` | forbid | 指定纯业务模块含 `unsafe` | 将 FFI 隔离到单独子模块；`forbid(unsafe_code)` 不能被覆盖 |
| `YF-RS-004` | error | `unsafe` 函数内隐式不安全操作、缺少安全依据或公开安全契约 | 使用 `unsafe_op_in_unsafe_fn`，补充安全文档与局部 `unsafe` 块 |
| `YF-RS-005` | error | 不兼容 FFI 类型或默认布局对象直接过边界 | 使用 `#[repr(C)]`/白名单类型并补充 ABI 测试 |
| `YF-RS-006` | warn | 下标或切片可能越界 | 使用 `get` 或先验证长度 |
| `YF-RS-007` | warn | 算术溢出、截断或符号丢失 | 使用 `checked_*`，计时回绕等明确使用 `wrapping` |
| `YF-RS-008` | warn | 大数组或大型栈帧 | 调用方提供空间或拆分缓冲 |
| `YF-RS-009` | error | 忽略 `must_use` 结果或启用 `static mut` 引用 | 显式处理错误与共享访问 |

Clippy/rustc 诊断会按规则映射并去重；跨 `::` 与点号的同一位置对象只保留一条诊断，不同位置分别保留。未批准的自定义工具链不会执行。

## 4. 固件私有检查与发布证据

固件仓库通常还需要板级/协议级私有规则，例如：
- 中断服务程序（ISR）只能调用受限函数集合；
- 特定模块禁止动态堆分配（`new` / placement new 豁免需明确）；
- 蓝牙/协议解析器参数与生命周期检查；
- 发布镜像 ELF/map/分区预算与批准产物校验。

这些规则通过 `.yofut/rules`、`plans/<ID>.json`、`stages.json` 与 `evidence` 编撰；`graph.reachable` 支持 `@isr` 自动发现 `IRAM_ATTR`、`attachInterrupt`、`attachInterruptArg`、`gpio_isr_handler_add`、`esp_intr_alloc` 的实际回调参数，无入口时报告 `isr_no_entry` 而不是假通过。完整字段和示例见 [私有规则编撰指南](local-policy.md)。

发布前必须准备：

```sh
yofut facts verify --format json --root <固件目录>
yofut evidence list --format json --root <固件目录>
yofut evidence verify --format json --root <固件目录>
yofut check --release --frozen --format json --root <固件目录>
```

- 生产证据、采集器和工具必须由项目方批准；候选 CLI 不运行采集器、不自动批准工具，也不生成或伪造生产证据。
- 缺少真实证据时发布保持阻断（`evidence_missing` 等退出码 2），不能被普通检查结果替代。

## 5. 常见排查

| 现象 | 处理 |
|---|---|
| PlatformIO 交叉编译器未启动并出现聚合警告 | `yofut doctor --root <目录>` 查看真实路径与摘要，执行 `trust approve-tool gcc <路径>` |
| 多环境/board 解析与预期不符 | 检查 `platformio.ini` 的 `default_envs`、`extends`、`boards_dir` 和变量展开警告 |
| Rust 自定义工具链未批准 | 确认 `[toolchains.rust]` 的 `channel`/`target`/`rustup_home`/`cargo_home` 在工作区内，且 `allow_custom` 与信任审批匹配 |
| 发布检查报缺证据 | 运行 `evidence list/status` 获取期望摘要与场景；由私有采集器生成原始记录并完成强绑定 |
| 任务栈/ISR 规则需要项目预算 | 在私有 `.yofut` 中维护规则、批准输入与基线，不改公共规则 |