# 固件规则集

级别见[执行约定](policy.md)。C 和 C++ 共用 YF-C 系列，C++ 专属规则另列。板级规则由业务仓库维护。规则限制检查对象，不自动改写代码。

## C 与 C++

| ID | 级别 | 命中条件 | 检查及替代方案 |
|---|---|---|---|
| YF-C-001 | F | 调用 gets、strcpy、strcat、sprintf、vsprintf | Clang 类型解析检查标准库调用。改用显式容量，检查 snprintf 负值及截断 |
| YF-C-002 | E | 使用 atoi、atol、atoll、atof、strtok 解析外部协议 | 协议模块 AST。校验完整输入、范围与终止位置，使用独立解析状态 |
| YF-C-003 | E | VLA 或 alloca | GCC -Werror=vla 和 AST，使用固定容量、调用方缓冲区 |
| YF-C-004 | E | 格式串不安全、非 void 路径缺失返回、返回局部地址 | GCC -Wformat=2 -Werror=format-security -Werror=return-type -Werror=return-local-addr |
| YF-C-005 | W | 窄化、符号改变、隐式双精度提升 | GCC -Wconversion -Wsign-conversion -Wdouble-promotion，先验证范围 |
| YF-C-006 | E | 冻结协议直接写原生对象内存、位域或宽度依赖平台的整数 | 指定序列化函数检查与字节向量，采用明确宽度与端序。内存长度可用 size_t |
| YF-C-007 | W | 任务函数的静态栈帧超过项目预算或动态栈无上界 | 读取 -fstack-usage 生成的 .su，单列未知值。预算按板型、任务配置 |
| YF-CPP-001 | E | 无异常固件业务使用 throw、try、catch 或依赖 RTTI 的操作 | C++ AST，返回明确状态。先验证 SDK 兼容性再考虑改变编译选项 |
| YF-CPP-002 | W | 非适配层的 reinterpret_cast、C 风格指针转换、拥有资源的裸指针 | Clang-Tidy，集中底层转换并明确所有权 |
| YF-CPP-003 | E | 直接复制或清零非平凡 C++ 对象 | AST 检查 memcpy、memset 的目标类型，改用合法构造或赋值 |

不可将包含关系简化为全局 GCC poison。标准头、SDK 头、同名用户函数、注释和字符串须有负例。分析使用实际宏、包含路径及编译数据库。主机 Clang 无法解析目标专用内建函数时报告覆盖缺口，禁止假装已检查。

## Rust

| ID | 级别 | 命中条件 | 检查及替代方案 |
|---|---|---|---|
| YF-RS-001 | E | 生产业务 unwrap、expect、unwrap_err、expect_err | Clippy unwrap_used、expect_used，改用 Result 或显式匹配 |
| YF-RS-002 | E | 正常输入错误经 panic!、todo!、unimplemented!、unreachable! 退出 | Clippy 对应限制项。返回协议错误，测试断言与唯一 panic_handler 单独处理 |
| YF-RS-003 | F | 显式指定的纯业务模块含 unsafe | 模块级 forbid(unsafe_code)，FFI 子模块需先隔离，不能在子模块覆盖 forbid |
| YF-RS-004 | E | unsafe 函数内隐式不安全操作、缺少安全依据或公开安全契约 | rustc unsafe_op_in_unsafe_fn 与 Clippy undocumented_unsafe_blocks、missing_safety_doc |
| YF-RS-005 | E | 不兼容 FFI 类型或默认布局对象直接过边界 | improper_ctypes、improper_ctypes_definitions 加项目白名单和 ABI 测试 |
| YF-RS-006 | W | 下标、切片可能越界 | Clippy indexing_slicing。优先 get、先验长度证明 |
| YF-RS-007 | W | 算术溢出风险、截断或符号丢失 | Clippy arithmetic_side_effects、cast_possible_truncation、cast_sign_loss。剂量使用 checked，计时回绕明确 wrapping |
| YF-RS-008 | W | 大数组或大型栈帧 | Clippy 与目标栈预算，优先调用方提供空间 |
| YF-RS-009 | E | 忽略 must_use 结果或启用 static mut 引用 | rustc unused_must_use、static_mut_refs，显式处理错误与共享访问 |
