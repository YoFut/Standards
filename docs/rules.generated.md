# YoFut 规则参考（自动生成）

> 本文件由 `yofut docs generate` 根据内嵌规则目录生成，请勿手工编辑。
> `yofut docs check` 用于校验生成结果是否与规则目录一致。

规则版本：`0.1`

## 索引

- 规则总数：62
- 已实现：60
- 部分实现：2
- 计划中：0
- 预设总数：15

### 支持状态

| 状态 | 数量 |
|---|---|
| `implemented` | 60 |
| `partial` | 2 |
| `planned` | 0 |

### 按语言覆盖率

| 语言 | 已实现 | 规则总数 | 覆盖率 |
|---|---|---|---|
| `go` | 16 | 16 | 100.0% |
| `c` | 7 | 7 | 100.0% |
| `cpp` | 3 | 3 | 100.0% |
| `rust` | 9 | 9 | 100.0% |
| `typescript` | 16 | 18 | 88.9% |
| `javascript` | 15 | 15 | 100.0% |
| `any` | 6 | 6 | 100.0% |

### 规则总表

| 规则 | 级别 | 状态 | 语言 | 引擎 | 检查器 | 标题 |
|---|---|---|---|---|---|---|
| `YF-BASE-001` | `forbid` | `implemented` | any | `base.policy` | `base.tool-lock` | 发布使用未批准的工具、规则包或依赖版本，锁文件缺失或漂移 |
| `YF-BASE-002` | `error` | `implemented` | any | `base.policy` | `base.suppression` | 新增无规则编号或无理由的全局禁用指令 |
| `YF-BASE-003` | `forbid` | `implemented` | any | `base.policy` | `base.required-checks` | 必需检查未执行、无匹配文件、工具异常却发布 |
| `YF-BASE-004` | `error` | `implemented` | any | `base.policy` | `base.test-reachable` | 生产可达路径引入测试、实验或压测入口 |
| `YF-BASE-005` | `error` | `implemented` | any | `base.policy` | `base.sensitive-output` | 直接输出已标记的令牌、私钥、密码或完整敏感对象 |
| `YF-BASE-006` | `forbid` | `implemented` | any | `base.policy` | `base.tls-verification` | 正式构建关闭证书链或主机名校验 |
| `YF-GO-001` | `error` | `implemented` | go | `go.types` | `go.fatal-exit` | 请求或领域函数直接 panic、os.Exit、log.Fatal、Zap Fatal/Panic |
| `YF-GO-002` | `error` | `implemented` | go | `go.types` | `go.errcheck` | 丢弃序列化、写入、提交、消息发送等错误，含赋给空标识符 |
| `YF-GO-003` | `error` | `implemented` | go | `go.types` | `go.context` | 请求链新建 Background/TODO 丢失取消或未释放派生上下文 |
| `YF-GO-004` | `error` | `implemented` | go | `go.types` | `go.http-client` | 业务直接 http.Get/Post/PostForm、无上下文外呼或响应体泄漏 |
| `YF-GO-005` | `warn` | `implemented` | go | `go.types` | `go.unbounded-input` | 输入无已知上限即 ReadAll、循环直接启动 goroutine、用 Sleep 等待业务完成 |
| `YF-GO-006` | `error` | `implemented` | go | `go.types` | `go.sync-copy` | 复制已使用的锁或误用同步对象 |
| `YF-GO-007` | `error` | `implemented` | go | `go.types` | `go.domain-entity-types` | 领域实体中使用 map[string]any、无校验的单返回类型断言 |
| `YF-GO-008` | `error` | `implemented` | go | `go.types` | `go.unsafe-shell` | 业务直接使用 unsafe 或拼接外部输入交给 shell |
| `YF-GO-009` | `warn` | `implemented` | go | `go.types` | `go.direct-print` | 服务代码不直接打印 |
| `YF-DB-001` | `error` | `implemented` | go | `go.types` | `db.sql-injection` | 外部输入拼接 SQL 或直接控制 Order、Table、Select、Joins、Expr |
| `YF-DB-002` | `error` | `implemented` | go | `go.types` | `db.global-options` | 普通业务启用 AllowGlobalUpdate、Unscoped、SkipHooks 或启动隐式迁移 |
| `YF-DB-003` | `error` | `implemented` | go | `go.types` | `db.tx-external-write` | Transaction 回调中用外部 DB 执行本应属于事务的写入 |
| `YF-DB-004` | `error` | `implemented` | go | `go.types` | `db.tx-network-wait` | 事务内等待 HTTP、MQTT 或设备回执 |
| `YF-DB-005` | `error` | `implemented` | go | `go.types` | `db.rows-affected` | 指定版本或归属条件更新忽略 RowsAffected 或 .Error |
| `YF-DB-006` | `warn` | `implemented` | go | `go.types` | `db.unbounded-query` | Save 全字段覆盖、无已知上限 Find |
| `YF-DB-007` | `error` | `implemented` | go | `go.types` | `db.gin-bind-entity` | Gin 直接绑定持久化实体后写库 |
| `YF-TS-001` | `error` | `partial` | typescript | `js.ast` | `ts.config` | 应用未启用 strict、noImplicitReturns 或编译失败 |
| `YF-TS-002` | `error` | `implemented` | typescript | `js.ast` | `ts.explicit-any` | 显式 any、as any、as unknown as T、宽泛 Function 或包装对象类型 |
| `YF-TS-003` | `warn` | `partial` | typescript | `js.ast` | `ts.nonnull-index` | 非空断言或可疑索引 |
| `YF-TS-004` | `error` | `implemented` | typescript | `js.ast` | `ts.exact-optional` | 对可选字段混用缺失与显式 undefined，破坏契约 |
| `YF-TS-005` | `error` | `implemented` | typescript | `js.ast` | `ts.untrusted-json` | JSON.parse、响应 JSON 直接断言成领域对象且未经验证使用 |
| `YF-TS-006` | `error` | `implemented` | typescript | `js.ast` | `ts.promise-handling` | Promise 被丢弃、异步回调误传同步位置 |
| `YF-JS-001` | `forbid` | `implemented` | javascript | `js.ast` | `js.dynamic-code` | eval、动态 Function、字符串计时器 |
| `YF-JS-002` | `error` | `implemented` | javascript | `js.ast` | `js.loose-equality` | 生产 debugger、宽松相等比较、隐式整数截断 |
| `YF-JS-003` | `warn` | `implemented` | javascript | `js.ast` | `js.console` | console 输出或 alert 调试 |
| `YF-WEB-001` | `error` | `implemented` | typescript, javascript | `js.ast` | `web.html-injection` | 未批准的 innerHTML、outerHTML、insertAdjacentHTML、document.write 或脚本 URL |
| `YF-WEB-002` | `forbid` | `implemented` | typescript, javascript | `js.ast` | `web.secret-exposure` | 将服务端秘密暴露为客户端环境变量或打包进浏览器 |
| `YF-WEB-003` | `warn` | `implemented` | typescript, javascript | `js.ast` | `web.resource-cleanup` | 订阅、定时器、事件监听器或连接未发现清理路径 |
| `YF-REACT-001` | `error` | `implemented` | typescript, javascript | `js.ast` | `react.hooks` | 违反 Hooks 调用规则、遗漏 Effect 依赖、异步 Effect 直接返回 Promise |
| `YF-REACT-002` | `error` | `implemented` | typescript, javascript | `js.ast` | `react.html-and-mutation` | 未批准 dangerouslySetInnerHTML、直接修改 props/state |
| `YF-REACT-003` | `warn` | `implemented` | typescript, javascript | `js.ast` | `react.keys-derived-state` | 动态列表索引或随机 key、Effect 同步派生状态 |
| `YF-VUE-001` | `error` | `implemented` | typescript, javascript | `js.ast` | `vue.template-safety` | 未批准 v-html、动态用户模板、修改 props |
| `YF-VUE-002` | `error` | `implemented` | typescript, javascript | `js.ast` | `vue.computed-render` | computed 写入依赖、同元素 v-if 与 v-for、动态列表缺 key |
| `YF-VUE-003` | `warn` | `implemented` | typescript, javascript | `js.ast` | `vue.watch-cleanup` | 无边界深度 watch 或卸载未清理副作用 |
| `YF-NODE-001` | `error` | `implemented` | javascript, typescript | `js.ast` | `node.shell-buffer` | 外部输入传 shell、new Buffer、未完成初始化即暴露 allocUnsafe 结果 |
| `YF-NODE-002` | `error` | `implemented` | javascript, typescript | `js.ast` | `node.sync-api` | 在线请求主路径同步文件或同步子进程 API |
| `YF-NODE-003` | `error` | `implemented` | javascript, typescript | `js.ast` | `node.lockfile-install` | 发布安装未使用匹配锁文件、混用包管理器或隐式更新 |
| `YF-C-001` | `forbid` | `implemented` | c | `c.ast` | `c.unsafe-stdlib` | 调用 gets、strcpy、strcat、sprintf、vsprintf |
| `YF-C-002` | `error` | `implemented` | c | `c.ast` | `c.protocol-parse` | 使用 atoi、atol、atoll、atof、strtok 解析外部协议 |
| `YF-C-003` | `error` | `implemented` | c | `c.ast` | `c.dynamic-stack` | VLA 或 alloca |
| `YF-C-004` | `error` | `implemented` | c | `c.ast` | `c.format-return` | 格式串不安全、非 void 路径缺失返回、返回局部地址 |
| `YF-C-005` | `warn` | `implemented` | c | `c.ast` | `c.conversion` | 窄化、符号改变、隐式双精度提升 |
| `YF-C-006` | `error` | `implemented` | c | `c.ast` | `c.frozen-protocol-wire` | 冻结协议直接写原生对象内存、位域或宽度依赖平台的整数 |
| `YF-C-007` | `warn` | `implemented` | c | `c.ast` | `c.stack-usage` | 任务函数的静态栈帧超过项目预算或动态栈无上界 |
| `YF-CPP-001` | `error` | `implemented` | cpp | `c.ast` | `cpp.exceptions-rtti` | 无异常固件业务使用 throw、try、catch 或依赖 RTTI 的操作 |
| `YF-CPP-002` | `warn` | `implemented` | cpp | `c.ast` | `cpp.unchecked-cast` | 非适配层的 reinterpret_cast、C 风格指针转换、拥有资源的裸指针 |
| `YF-CPP-003` | `error` | `implemented` | cpp | `c.ast` | `cpp.nontrivial-memop` | 直接复制或清零非平凡 C++ 对象 |
| `YF-RS-001` | `error` | `implemented` | rust | `rust.diag` | `rust.unwrap` | 生产业务 unwrap、expect、unwrap_err、expect_err |
| `YF-RS-002` | `error` | `implemented` | rust | `rust.diag` | `rust.panic-macros` | 正常输入错误经 panic!、todo!、unimplemented!、unreachable! 退出 |
| `YF-RS-003` | `forbid` | `implemented` | rust | `rust.diag` | `rust.unsafe-module` | 显式指定的纯业务模块含 unsafe |
| `YF-RS-004` | `error` | `implemented` | rust | `rust.diag` | `rust.unsafe-doc` | unsafe 函数内隐式不安全操作、缺少安全依据或公开安全契约 |
| `YF-RS-005` | `error` | `implemented` | rust | `rust.diag` | `rust.ffi-types` | 不兼容 FFI 类型或默认布局对象直接过边界 |
| `YF-RS-006` | `warn` | `implemented` | rust | `rust.diag` | `rust.indexing` | 下标、切片可能越界 |
| `YF-RS-007` | `warn` | `implemented` | rust | `rust.diag` | `rust.arithmetic` | 算术溢出风险、截断或符号丢失 |
| `YF-RS-008` | `warn` | `implemented` | rust | `rust.diag` | `rust.large-stack` | 大数组或大型栈帧 |
| `YF-RS-009` | `error` | `implemented` | rust | `rust.diag` | `rust.must-use-static-mut` | 忽略 must_use 结果或启用 static mut 引用 |

## 规则参考

### YF-BASE-001 发布使用未批准的工具、规则包或依赖版本，锁文件缺失或漂移

- 级别：`forbid`
- 状态：`implemented`
- 范围：`production`
- 语言：any
- 引擎：`base.policy`
- 检查器：`base.tool-lock`
- 原因：未批准版本或锁文件漂移会导致构建与检查结果不可复现
- 修复：校验清单及内容摘要，走显式升级
- 边界说明：锁用于复现，可信来源由发布渠道另行验证；不得以本机缓存或时间戳替代摘要
- 命中示例：`fixtures/YF-BASE-001/hit`
- 通过示例：`fixtures/YF-BASE-001/pass`

### YF-BASE-002 新增无规则编号或无理由的全局禁用指令

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：any
- 引擎：`base.policy`
- 检查器：`base.suppression`
- 原因：无编号或无理由的全局禁用指令会掩盖真实违规且无法审计
- 修复：检查编译参数和源码注释，改为精确例外
- 边界说明：例外必须精确到规则、文件、符号和指纹，拒绝通配与空理由
- 命中示例：`fixtures/YF-BASE-002/hit`
- 通过示例：`fixtures/YF-BASE-002/pass`

### YF-BASE-003 必需检查未执行、无匹配文件、工具异常却发布

- 级别：`forbid`
- 状态：`implemented`
- 范围：`production`
- 语言：any
- 引擎：`base.policy`
- 检查器：`base.required-checks`
- 原因：必需检查缺失、无匹配文件或工具异常时发布缺少有效证据
- 修复：逐项核验有效检查清单及报告
- 边界说明：明确区分未配置、未运行与已通过；任何尚未实现的强制检查都不得报告为通过
- 命中示例：`fixtures/YF-BASE-003/hit`
- 通过示例：`fixtures/YF-BASE-003/pass`

### YF-BASE-004 生产可达路径引入测试、实验或压测入口

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：any
- 引擎：`base.policy`
- 检查器：`base.test-reachable`
- 原因：生产可达路径暴露测试、实验或压测入口会扩大攻击面并引入非生产行为
- 修复：实际构建条件下检查依赖和路由，拆分注册
- 边界说明：按真实构建条件解析依赖与路由，不以目录名判断
- 命中示例：`fixtures/YF-BASE-004/hit`
- 通过示例：`fixtures/YF-BASE-004/pass`

### YF-BASE-005 直接输出已标记的令牌、私钥、密码或完整敏感对象

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：any
- 引擎：`base.policy`
- 检查器：`base.sensitive-output`
- 原因：直接输出已标记敏感数据会泄露凭据并扩散到日志与报告
- 修复：识别类型和日志参数，改用批准的脱敏字段。报告不回显原文
- 边界说明：检查器不打印环境变量和原始凭据；机密文件不进入报告
- 命中示例：`fixtures/YF-BASE-005/hit`
- 通过示例：`fixtures/YF-BASE-005/pass`

### YF-BASE-006 正式构建关闭证书链或主机名校验

- 级别：`forbid`
- 状态：`implemented`
- 范围：`production`
- 语言：any
- 引擎：`base.policy`
- 检查器：`base.tls-verification`
- 原因：关闭证书链或主机名校验会使正式通信失去身份认证
- 修复：配置与调用检查，配套无效证书拒绝测试
- 边界说明：须以无效证书负向测试证明校验生效，不能只看配置项
- 命中示例：`fixtures/YF-BASE-006/hit`
- 通过示例：`fixtures/YF-BASE-006/pass`

### YF-GO-001 请求或领域函数直接 panic、os.Exit、log.Fatal、Zap Fatal/Panic

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：go
- 引擎：`go.types`
- 检查器：`go.fatal-exit`
- 原因：请求或领域函数直接终止进程或触发崩溃，绕过统一错误返回与恢复边界
- 修复：返回 error；启动入口和统一恢复边界分别登记
- 边界说明：启动入口 main 与测试文件按作用域排除；main 包内普通业务函数不豁免；按 go/types 解析实际函数与方法，覆盖导入别名、点导入、局部同名与函数变量直接别名
- 命中示例：`fixtures/YF-GO-001/hit`
- 通过示例：`fixtures/YF-GO-001/pass`

### YF-GO-002 丢弃序列化、写入、提交、消息发送等错误，含赋给空标识符

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：go
- 引擎：`go.types`
- 检查器：`go.errcheck`
- 原因：丢弃序列化、写入、提交或消息发送错误会静默产生数据不一致
- 修复：errcheck 检查空白赋值，GORM 单独识别 .Error。显式处理或有理由的清理例外
- 边界说明：显式处理或有理由的清理例外；GORM 的 .Error 单独识别
- 命中示例：`fixtures/YF-GO-002/hit`
- 通过示例：`fixtures/YF-GO-002/pass`

### YF-GO-003 请求链新建 Background/TODO 丢失取消或未释放派生上下文

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：go
- 引擎：`go.types`
- 检查器：`go.context`
- 原因：请求链中新建 Background/TODO 会丢失取消传播并可能泄漏派生上下文
- 修复：contextcheck、lostcancel 加调用检查，传递请求 ctx。独立后台任务明确生命周期
- 边界说明：独立后台任务需明确生命周期；不以字符串匹配推断上下文来源
- 命中示例：`fixtures/YF-GO-003/hit`
- 通过示例：`fixtures/YF-GO-003/pass`

### YF-GO-004 业务直接 http.Get/Post/PostForm、无上下文外呼或响应体泄漏

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：go
- 引擎：`go.types`
- 检查器：`go.http-client`
- 原因：直接使用无上下文默认客户端或泄漏响应体会阻塞取消并耗尽连接
- 修复：类型识别、noctx、bodyclose，统一客户端限制超时和响应体
- 边界说明：按类型解析识别调用，统一客户端与响应体处理另行验证
- 命中示例：`fixtures/YF-GO-004/hit`
- 通过示例：`fixtures/YF-GO-004/pass`

### YF-GO-005 输入无已知上限即 ReadAll、循环直接启动 goroutine、用 Sleep 等待业务完成

- 级别：`warn`
- 状态：`implemented`
- 范围：`production`
- 语言：go
- 引擎：`go.types`
- 检查器：`go.unbounded-input`
- 原因：输入无上限的读取、无界 goroutine 与 Sleep 等待会导致资源不可控
- 修复：识别限流与有界读取包装器，压测并验证退出
- 边界说明：需识别限流与有界读取包装器，避免误报已受控路径
- 命中示例：`fixtures/YF-GO-005/hit`
- 通过示例：`fixtures/YF-GO-005/pass`

### YF-GO-006 复制已使用的锁或误用同步对象

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：go
- 引擎：`go.types`
- 检查器：`go.sync-copy`
- 原因：复制已使用的锁或同步对象会破坏互斥语义并引发数据竞争
- 修复：go vet、staticcheck。race 另行执行并记录覆盖范围
- 边界说明：race 检查另行执行并记录覆盖范围，不能由静态检查替代
- 命中示例：`fixtures/YF-GO-006/hit`
- 通过示例：`fixtures/YF-GO-006/pass`

### YF-GO-007 领域实体中使用 map[string]any、无校验的单返回类型断言

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：go
- 引擎：`go.types`
- 检查器：`go.domain-entity-types`
- 原因：领域实体使用弱类型映射或未校验断言会抹除业务约束并在运行期崩溃
- 修复：go/types 检查，使用 DTO、明确业务 ID 类型及受检转换
- 边界说明：按 go/types 解析类型；DTO、业务 ID 类型与受检转换分别校验
- 命中示例：`fixtures/YF-GO-007/hit`
- 通过示例：`fixtures/YF-GO-007/pass`

### YF-GO-008 业务直接使用 unsafe 或拼接外部输入交给 shell

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：go
- 引擎：`go.types`
- 检查器：`go.unsafe-shell`
- 原因：业务直接使用 unsafe 或把外部输入拼接给 shell 会破坏内存与命令安全
- 修复：go/analysis 检查调用目标与危险参数，使用显式参数及批准适配器
- 边界说明：检查调用目标与危险参数；显式参数与批准适配器不命中
- 命中示例：`fixtures/YF-GO-008/hit`
- 通过示例：`fixtures/YF-GO-008/pass`

### YF-GO-009 服务代码不直接打印

- 级别：`warn`
- 状态：`implemented`
- 范围：`production`
- 语言：go
- 引擎：`go.types`
- 检查器：`go.direct-print`
- 原因：直接打印绕过统一日志处理
- 修复：改用项目批准的结构化日志
- 边界说明：命令行输出与服务分开；测试文件与启动入口 main 按作用域排除；按 go/types 解析实际函数，覆盖导入别名、点导入、局部同名与函数变量直接别名
- 命中示例：`fixtures/YF-GO-009/hit`
- 通过示例：`fixtures/YF-GO-009/pass`

### YF-DB-001 外部输入拼接 SQL 或直接控制 Order、Table、Select、Joins、Expr

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：go
- 引擎：`go.types`
- 检查器：`db.sql-injection`
- 原因：外部输入拼接 SQL 或直接控制 GORM 查询构造字段会造成注入与越权查询
- 修复：检查参数来源，值参数化、字段映射白名单。常量 SQL 与绑定值允许
- 边界说明：常量 SQL 与绑定值允许；需跟踪参数来源而非只匹配字符串
- 命中示例：`fixtures/YF-DB-001/hit`
- 通过示例：`fixtures/YF-DB-001/pass`

### YF-DB-002 普通业务启用 AllowGlobalUpdate、Unscoped、SkipHooks 或启动隐式迁移

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：go
- 引擎：`go.types`
- 检查器：`db.global-options`
- 原因：普通业务启用全局更新、跳过钩子或隐式迁移会扩大写入范围并绕过约束
- 修复：按 GORM 类型匹配，独立迁移及维护工具隔离
- 边界说明：按 GORM 类型匹配；独立迁移与维护工具隔离
- 命中示例：`fixtures/YF-DB-002/hit`
- 通过示例：`fixtures/YF-DB-002/pass`

### YF-DB-003 Transaction 回调中用外部 DB 执行本应属于事务的写入

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：go
- 引擎：`go.types`
- 检查器：`db.tx-external-write`
- 原因：事务回调中使用外部 DB 会脱离事务边界并破坏原子性
- 修复：识别回调参数及其别名，配套回滚测试
- 边界说明：识别回调参数及其别名；需配套回滚测试证明
- 命中示例：`fixtures/YF-DB-003/hit`
- 通过示例：`fixtures/YF-DB-003/pass`

### YF-DB-004 事务内等待 HTTP、MQTT 或设备回执

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：go
- 引擎：`go.types`
- 检查器：`db.tx-network-wait`
- 原因：事务内等待网络或设备回执会长时间占用连接并阻塞提交
- 修复：检查已知调用和包装器，拆出事务外任务并验证重复提交
- 边界说明：检查已知调用和包装器，拆出事务外任务并验证重复提交
- 命中示例：`fixtures/YF-DB-004/hit`
- 通过示例：`fixtures/YF-DB-004/pass`

### YF-DB-005 指定版本或归属条件更新忽略 RowsAffected 或 .Error

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：go
- 引擎：`go.types`
- 检查器：`db.rows-affected`
- 原因：忽略 RowsAffected 或写入错误会掩盖零行冲突与数据异常
- 修复：处理零行冲突、异常多行与写入错误
- 边界说明：必须处理零行冲突、异常多行与写入错误
- 命中示例：`fixtures/YF-DB-005/hit`
- 通过示例：`fixtures/YF-DB-005/pass`

### YF-DB-006 Save 全字段覆盖、无已知上限 Find

- 级别：`warn`
- 状态：`implemented`
- 范围：`production`
- 语言：go
- 引擎：`go.types`
- 检查器：`db.unbounded-query`
- 原因：Save 全字段覆盖与无界查询可能覆盖并发更新并耗尽内存
- 修复：显式字段和有界分页。小型字典需证明约束
- 边界说明：小型字典需证明约束；无界查询不得以静态数量推断安全
- 命中示例：`fixtures/YF-DB-006/hit`
- 通过示例：`fixtures/YF-DB-006/pass`

### YF-DB-007 Gin 直接绑定持久化实体后写库

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：go
- 引擎：`go.types`
- 检查器：`db.gin-bind-entity`
- 原因：直接绑定持久化实体允许外部修改角色、归属等不可变字段
- 修复：仅绑定请求 DTO，显式映射可变字段，负例尝试修改角色与设备归属
- 边界说明：仅绑定请求 DTO 并显式映射可变字段；需负例尝试越权字段
- 命中示例：`fixtures/YF-DB-007/hit`
- 通过示例：`fixtures/YF-DB-007/pass`

### YF-TS-001 应用未启用 strict、noImplicitReturns 或编译失败

- 级别：`error`
- 状态：`partial`
- 范围：`production`
- 语言：typescript
- 引擎：`js.ast`
- 检查器：`ts.config`
- 原因：未启用严格配置或编译失败会让类型错误进入发布产物
- 修复：tsc 读取实际生效配置，Vue 使用 vue-tsc
- 边界说明：必须读取实际生效的 tsconfig；Vue 使用 vue-tsc 独立验证
- 命中示例：`fixtures/YF-TS-001/hit`
- 通过示例：`fixtures/YF-TS-001/pass`
- 未覆盖条件：
  - 未调用 tsc/vue-tsc 检查编译失败（本机未安装 tsc）

### YF-TS-002 显式 any、as any、as unknown as T、宽泛 Function 或包装对象类型

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：typescript
- 引擎：`js.ast`
- 检查器：`ts.explicit-any`
- 原因：显式 any 与宽泛类型会绕过类型检查并隐藏运行时错误
- 修复：类型 lint，unknown 收窄或明确签名；生成声明另设范围
- 边界说明：生成声明另设范围；需区分显式 any 与合法 unknown 收窄
- 命中示例：`fixtures/YF-TS-002/hit`
- 通过示例：`fixtures/YF-TS-002/pass`

### YF-TS-003 非空断言或可疑索引

- 级别：`warn`
- 状态：`partial`
- 范围：`production`
- 语言：typescript
- 引擎：`js.ast`
- 检查器：`ts.nonnull-index`
- 原因：非空断言与可疑索引在迁移期容易掩盖空值与越界风险
- 修复：lint 与 noUncheckedIndexedAccess 迁移报告。正式 tsconfig 开启后的编译错误仍阻断
- 边界说明：迁移报告与正式 tsc 分离；正式配置开启后的编译错误仍阻断
- 命中示例：`fixtures/YF-TS-003/hit`
- 通过示例：`fixtures/YF-TS-003/pass`
- 未覆盖条件：
  - 未调用 tsc 检查 noUncheckedIndexedAccess 的正式编译错误（本机未安装 tsc）

### YF-TS-004 对可选字段混用缺失与显式 undefined，破坏契约

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：typescript
- 引擎：`js.ast`
- 检查器：`ts.exact-optional`
- 原因：缺失与显式 undefined 混用会破坏可选字段契约与序列化结果
- 修复：exactOptionalPropertyTypes，迁移时独立基线，禁止静默改为 null
- 边界说明：迁移时使用独立基线，禁止静默改为 null
- 命中示例：`fixtures/YF-TS-004/hit`
- 通过示例：`fixtures/YF-TS-004/pass`

### YF-TS-005 JSON.parse、响应 JSON 直接断言成领域对象且未经验证使用

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：typescript
- 引擎：`js.ast`
- 检查器：`ts.untrusted-json`
- 原因：未经校验的 JSON 断言会把外部数据当作领域对象使用
- 修复：识别可信解析入口，unknown 后用守卫，测试非法对象
- 边界说明：识别可信解析入口，unknown 后用守卫并测试非法对象
- 命中示例：`fixtures/YF-TS-005/hit`
- 通过示例：`fixtures/YF-TS-005/pass`

### YF-TS-006 Promise 被丢弃、异步回调误传同步位置

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：typescript
- 引擎：`js.ast`
- 检查器：`ts.promise-handling`
- 原因：丢弃 Promise 或误传异步回调会吞掉拒绝并破坏调用时序
- 修复：类型感知 lint，明确处理失败。void 本身不等于捕获拒绝
- 边界说明：void 本身不等于捕获拒绝；需明确处理失败路径
- 命中示例：`fixtures/YF-TS-006/hit`
- 通过示例：`fixtures/YF-TS-006/pass`

### YF-JS-001 eval、动态 Function、字符串计时器

- 级别：`forbid`
- 状态：`implemented`
- 范围：`production`
- 语言：javascript
- 引擎：`js.ast`
- 检查器：`js.dynamic-code`
- 原因：动态执行字符串会绕过静态分析并引入代码注入
- 修复：AST，替换为静态函数映射
- 边界说明：按 AST 识别调用与构造形式，替换为静态函数映射
- 命中示例：`fixtures/YF-JS-001/hit`
- 通过示例：`fixtures/YF-JS-001/pass`

### YF-JS-002 生产 debugger、宽松相等比较、隐式整数截断

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：javascript
- 引擎：`js.ast`
- 检查器：`js.loose-equality`
- 原因：调试语句、宽松比较与隐式截断会产生不可预测的生产行为
- 修复：Oxlint，严格比较和显式范围检查。位编码模块另行验证
- 边界说明：位编码模块另行验证；按项目配置启用对应 Oxlint 规则
- 命中示例：`fixtures/YF-JS-002/hit`
- 通过示例：`fixtures/YF-JS-002/pass`

### YF-JS-003 console 输出或 alert 调试

- 级别：`warn`
- 状态：`implemented`
- 范围：`production`
- 语言：javascript
- 引擎：`js.ast`
- 检查器：`js.console`
- 原因：console 输出与 alert 调试会泄漏信息并干扰用户
- 修复：统一日志或提示，敏感输出按 YF-BASE-005 阻断
- 边界说明：敏感输出按 YF-BASE-005 阻断，不由本规则放行
- 命中示例：`fixtures/YF-JS-003/hit`
- 通过示例：`fixtures/YF-JS-003/pass`

### YF-WEB-001 未批准的 innerHTML、outerHTML、insertAdjacentHTML、document.write 或脚本 URL

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：typescript, javascript
- 引擎：`js.ast`
- 检查器：`web.html-injection`
- 原因：直接写入 HTML 或脚本 URL 会造成跨站脚本注入
- 修复：文本插值或经审查的富文本入口
- 边界说明：文本插值与经审查的富文本入口不命中；需区分静态可信模板
- 命中示例：`fixtures/YF-WEB-001/hit`
- 通过示例：`fixtures/YF-WEB-001/pass`

### YF-WEB-002 将服务端秘密暴露为客户端环境变量或打包进浏览器

- 级别：`forbid`
- 状态：`implemented`
- 范围：`production`
- 语言：typescript, javascript
- 引擎：`js.ast`
- 检查器：`web.secret-exposure`
- 原因：服务端秘密进入客户端环境变量或浏览器产物会被任何访问者获取
- 修复：检查变量分类与产物，公开 API 地址允许。仅输出变量名
- 边界说明：仅输出变量名，不回显值；公开 API 地址允许
- 命中示例：`fixtures/YF-WEB-002/hit`
- 通过示例：`fixtures/YF-WEB-002/pass`

### YF-WEB-003 订阅、定时器、事件监听器或连接未发现清理路径

- 级别：`warn`
- 状态：`implemented`
- 范围：`production`
- 语言：typescript, javascript
- 引擎：`js.ast`
- 检查器：`web.resource-cleanup`
- 原因：未清理订阅、定时器、监听器或连接会在卸载后持续占用资源
- 修复：框架生命周期检查，加挂载卸载及请求竞态测试
- 边界说明：需挂载卸载及请求竞态测试，静态发现清理路径不等于运行验证
- 命中示例：`fixtures/YF-WEB-003/hit`
- 通过示例：`fixtures/YF-WEB-003/pass`

### YF-REACT-001 违反 Hooks 调用规则、遗漏 Effect 依赖、异步 Effect 直接返回 Promise

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：typescript, javascript
- 引擎：`js.ast`
- 检查器：`react.hooks`
- 原因：违反 Hooks 调用规则或异步 Effect 会导致状态错乱与未处理的 Promise
- 修复：React lint，拆出异步函数并清理
- 边界说明：拆出异步函数并清理依赖，不以注释屏蔽规则
- 命中示例：`fixtures/YF-REACT-001/hit`
- 通过示例：`fixtures/YF-REACT-001/pass`

### YF-REACT-002 未批准 dangerouslySetInnerHTML、直接修改 props/state

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：typescript, javascript
- 引擎：`js.ast`
- 检查器：`react.html-and-mutation`
- 原因：未批准的原始 HTML 与直接修改 props/state 会引入注入并破坏不可变更新
- 修复：React lint 和 AST，文本渲染与不可变更新
- 边界说明：文本渲染与不可变更新；富文本入口需批准
- 命中示例：`fixtures/YF-REACT-002/hit`
- 通过示例：`fixtures/YF-REACT-002/pass`

### YF-REACT-003 动态列表索引或随机 key、Effect 同步派生状态

- 级别：`warn`
- 状态：`implemented`
- 范围：`production`
- 语言：typescript, javascript
- 引擎：`js.ast`
- 检查器：`react.keys-derived-state`
- 原因：动态索引或随机 key 与 Effect 派生状态会导致渲染不稳定与额外渲染
- 修复：优先稳定业务 ID 和渲染期派生
- 边界说明：优先稳定业务 ID 和渲染期派生
- 命中示例：`fixtures/YF-REACT-003/hit`
- 通过示例：`fixtures/YF-REACT-003/pass`

### YF-VUE-001 未批准 v-html、动态用户模板、修改 props

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：typescript, javascript
- 引擎：`js.ast`
- 检查器：`vue.template-safety`
- 原因：v-html、动态用户模板或修改 props 会引入注入并破坏单向数据流
- 修复：Vue 模板 AST 和 eslint-plugin-vue
- 边界说明：按 Vue 模板 AST 与 eslint-plugin-vue 检查，独立夹具验证
- 命中示例：`fixtures/YF-VUE-001/hit`
- 通过示例：`fixtures/YF-VUE-001/pass`

### YF-VUE-002 computed 写入依赖、同元素 v-if 与 v-for、动态列表缺 key

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：typescript, javascript
- 引擎：`js.ast`
- 检查器：`vue.computed-render`
- 原因：computed 写入依赖、v-if 与 v-for 混用或缺 key 会导致错误渲染与副作用
- 修复：Vue lint，使用纯计算与稳定键
- 边界说明：使用纯计算与稳定键；不向 React 项目引入 Vue 依赖
- 命中示例：`fixtures/YF-VUE-002/hit`
- 通过示例：`fixtures/YF-VUE-002/pass`

### YF-VUE-003 无边界深度 watch 或卸载未清理副作用

- 级别：`warn`
- 状态：`implemented`
- 范围：`production`
- 语言：typescript, javascript
- 引擎：`js.ast`
- 检查器：`vue.watch-cleanup`
- 原因：无边界深度 watch 与未清理副作用会持续占用资源
- 修复：缩小观察对象并清理
- 边界说明：缩小观察对象并显式清理
- 命中示例：`fixtures/YF-VUE-003/hit`
- 通过示例：`fixtures/YF-VUE-003/pass`

### YF-NODE-001 外部输入传 shell、new Buffer、未完成初始化即暴露 allocUnsafe 结果

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：javascript, typescript
- 引擎：`js.ast`
- 检查器：`node.shell-buffer`
- 原因：外部输入进入 shell 或未初始化缓冲区会带来命令注入与信息泄露
- 修复：类型及调用检查，使用参数数组和已初始化缓冲区
- 边界说明：使用参数数组与已初始化缓冲区；按调用类型识别
- 命中示例：`fixtures/YF-NODE-001/hit`
- 通过示例：`fixtures/YF-NODE-001/pass`

### YF-NODE-002 在线请求主路径同步文件或同步子进程 API

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：javascript, typescript
- 引擎：`js.ast`
- 检查器：`node.sync-api`
- 原因：在线请求主路径调用同步文件或子进程 API 会阻塞事件循环
- 修复：异步 API。离线构建脚本可同步执行
- 边界说明：离线构建脚本可同步执行，需按入口区分在线请求路径
- 命中示例：`fixtures/YF-NODE-002/hit`
- 通过示例：`fixtures/YF-NODE-002/pass`

### YF-NODE-003 发布安装未使用匹配锁文件、混用包管理器或隐式更新

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：javascript, typescript
- 引擎：`js.ast`
- 检查器：`node.lockfile-install`
- 原因：未使用匹配锁文件或混用包管理器会使安装结果不可复现
- 修复：按项目锁定版本安装，pnpm 项目 使用 pnpm install --frozen-lockfile
- 边界说明：按项目锁定版本安装；pnpm 项目 使用 pnpm install --frozen-lockfile
- 命中示例：`fixtures/YF-NODE-003/hit`
- 通过示例：`fixtures/YF-NODE-003/pass`

### YF-C-001 调用 gets、strcpy、strcat、sprintf、vsprintf

- 级别：`forbid`
- 状态：`implemented`
- 范围：`production`
- 语言：c
- 引擎：`c.ast`
- 检查器：`c.unsafe-stdlib`
- 原因：无容量约束的标准库字符串函数会写越界
- 修复：Clang 类型解析检查标准库调用。改用显式容量，检查 snprintf 负值及截断
- 边界说明：按实际宏、包含路径及编译数据库进行类型解析；标准头、SDK 头、同名用户函数、注释和字符串须有负例
- 命中示例：`fixtures/YF-C-001/hit`
- 通过示例：`fixtures/YF-C-001/pass`

### YF-C-002 使用 atoi、atol、atoll、atof、strtok 解析外部协议

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：c
- 引擎：`c.ast`
- 检查器：`c.protocol-parse`
- 原因：无错误反馈的解析函数无法校验完整输入与范围
- 修复：协议模块 AST。校验完整输入、范围与终止位置，使用独立解析状态
- 边界说明：校验完整输入、范围与终止位置，使用独立解析状态
- 命中示例：`fixtures/YF-C-002/hit`
- 通过示例：`fixtures/YF-C-002/pass`

### YF-C-003 VLA 或 alloca

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：c
- 引擎：`c.ast`
- 检查器：`c.dynamic-stack`
- 原因：VLA 与 alloca 会在运行期不可预测地扩张栈空间
- 修复：GCC -Werror=vla 和 AST，使用固定容量、调用方缓冲区
- 边界说明：使用固定容量或调用方缓冲区；以 GCC -Werror=vla 与 AST 联合判定
- 命中示例：`fixtures/YF-C-003/hit`
- 通过示例：`fixtures/YF-C-003/pass`

### YF-C-004 格式串不安全、非 void 路径缺失返回、返回局部地址

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：c
- 引擎：`c.ast`
- 检查器：`c.format-return`
- 原因：不安全格式串、缺失返回与返回局部地址会导致内存破坏或未定义行为
- 修复：GCC -Wformat=2 -Werror=format-security -Werror=return-type -Werror=return-local-addr
- 边界说明：以 GCC 对应警告为准并保留编译错误，不吞掉其他原生失败
- 命中示例：`fixtures/YF-C-004/hit`
- 通过示例：`fixtures/YF-C-004/pass`

### YF-C-005 窄化、符号改变、隐式双精度提升

- 级别：`warn`
- 状态：`implemented`
- 范围：`production`
- 语言：c
- 引擎：`c.ast`
- 检查器：`c.conversion`
- 原因：隐式窄化、符号改变与双精度提升会引入范围与精度缺陷
- 修复：GCC -Wconversion -Wsign-conversion -Wdouble-promotion，先验证范围
- 边界说明：先验证范围；W 级诊断单独映射，不被 -D warnings 意外升级
- 命中示例：`fixtures/YF-C-005/hit`
- 通过示例：`fixtures/YF-C-005/pass`

### YF-C-006 冻结协议直接写原生对象内存、位域或宽度依赖平台的整数

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：c
- 引擎：`c.ast`
- 检查器：`c.frozen-protocol-wire`
- 原因：原生对象内存、位域与平台相关宽度会破坏冻结协议的端序与布局
- 修复：指定序列化函数检查与字节向量，采用明确宽度与端序。内存长度可用 size_t
- 边界说明：内存长度可用 size_t；采用明确宽度与端序，并以字节向量验证
- 命中示例：`fixtures/YF-C-006/hit`
- 通过示例：`fixtures/YF-C-006/pass`

### YF-C-007 任务函数的静态栈帧超过项目预算或动态栈无上界

- 级别：`warn`
- 状态：`implemented`
- 范围：`production`
- 语言：c
- 引擎：`c.ast`
- 检查器：`c.stack-usage`
- 原因：静态栈帧超预算或动态栈无上界会导致任务栈溢出
- 修复：读取 -fstack-usage 生成的 .su，单列未知值。预算按板型、任务配置
- 边界说明：单列未知值；预算按板型与任务配置，不能以单函数栈大小替代任务最大栈深
- 命中示例：`fixtures/YF-C-007/hit`
- 通过示例：`fixtures/YF-C-007/pass`

### YF-CPP-001 无异常固件业务使用 throw、try、catch 或依赖 RTTI 的操作

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：cpp
- 引擎：`c.ast`
- 检查器：`cpp.exceptions-rtti`
- 原因：无异常固件启用异常或 RTTI 会引入不可接受的代码体积与运行时依赖
- 修复：C++ AST，返回明确状态。先验证 SDK 兼容性再考虑改变编译选项
- 边界说明：先验证 SDK 兼容性再考虑改变编译选项
- 命中示例：`fixtures/YF-CPP-001/hit`
- 通过示例：`fixtures/YF-CPP-001/pass`

### YF-CPP-002 非适配层的 reinterpret_cast、C 风格指针转换、拥有资源的裸指针

- 级别：`warn`
- 状态：`implemented`
- 范围：`production`
- 语言：cpp
- 引擎：`c.ast`
- 检查器：`cpp.unchecked-cast`
- 原因：非适配层的强制转换与裸资源指针会隐藏对齐与所有权错误
- 修复：Clang-Tidy，集中底层转换并明确所有权
- 边界说明：适配层外的转换与所有权需集中管理；按真实符号区分同名方法、注释与字符串
- 命中示例：`fixtures/YF-CPP-002/hit`
- 通过示例：`fixtures/YF-CPP-002/pass`

### YF-CPP-003 直接复制或清零非平凡 C++ 对象

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：cpp
- 引擎：`c.ast`
- 检查器：`cpp.nontrivial-memop`
- 原因：对非平凡 C++ 对象使用 memcpy 或 memset 会导致未定义行为
- 修复：AST 检查 memcpy、memset 的目标类型，改用合法构造或赋值
- 边界说明：需按真实目标类型区分同名方法、注释与原地构造；无法解析时报告覆盖缺口
- 命中示例：`fixtures/YF-CPP-003/hit`
- 通过示例：`fixtures/YF-CPP-003/pass`

### YF-RS-001 生产业务 unwrap、expect、unwrap_err、expect_err

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：rust
- 引擎：`rust.diag`
- 检查器：`rust.unwrap`
- 原因：生产业务 unwrap 与 expect 在异常输入下直接 panic
- 修复：Clippy unwrap_used、expect_used，改用 Result 或显式匹配
- 边界说明：测试中的断言允许；生产业务必须改用 Result 或显式匹配
- 命中示例：`fixtures/YF-RS-001/hit`
- 通过示例：`fixtures/YF-RS-001/pass`

### YF-RS-002 正常输入错误经 panic!、todo!、unimplemented!、unreachable! 退出

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：rust
- 引擎：`rust.diag`
- 检查器：`rust.panic-macros`
- 原因：正常输入错误经 panic 类宏退出会使设备或服务崩溃
- 修复：Clippy 对应限制项。返回协议错误，测试断言与唯一 panic_handler 单独处理
- 边界说明：测试断言与唯一 panic_handler 单独处理
- 命中示例：`fixtures/YF-RS-002/hit`
- 通过示例：`fixtures/YF-RS-002/pass`

### YF-RS-003 显式指定的纯业务模块含 unsafe

- 级别：`forbid`
- 状态：`implemented`
- 范围：`production`
- 语言：rust
- 引擎：`rust.diag`
- 检查器：`rust.unsafe-module`
- 原因：显式指定的纯业务模块含 unsafe 会破坏模块级内存安全保证
- 修复：模块级 forbid(unsafe_code)，FFI 子模块需先隔离，不能在子模块覆盖 forbid
- 边界说明：FFI 子模块需先隔离，不能在子模块覆盖 forbid；独立 W 不被 -D warnings 意外升级
- 命中示例：`fixtures/YF-RS-003/hit`
- 通过示例：`fixtures/YF-RS-003/pass`

### YF-RS-004 unsafe 函数内隐式不安全操作、缺少安全依据或公开安全契约

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：rust
- 引擎：`rust.diag`
- 检查器：`rust.unsafe-doc`
- 原因：unsafe 操作缺少安全依据或公开契约会使调用方无法判断前提
- 修复：rustc unsafe_op_in_unsafe_fn 与 Clippy undocumented_unsafe_blocks、missing_safety_doc
- 边界说明：逐符号核验 FFI 与 unsafe 块；缺少安全依据或公开契约即违规
- 命中示例：`fixtures/YF-RS-004/hit`
- 通过示例：`fixtures/YF-RS-004/pass`

### YF-RS-005 不兼容 FFI 类型或默认布局对象直接过边界

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：rust
- 引擎：`rust.diag`
- 检查器：`rust.ffi-types`
- 原因：不兼容 FFI 类型或默认布局对象直接跨边界会因布局不一致损坏数据
- 修复：improper_ctypes、improper_ctypes_definitions 加项目白名单和 ABI 测试
- 边界说明：项目白名单与 ABI 测试；覆盖大小、偏移、对齐、空指针、容量不足及输出初始化
- 命中示例：`fixtures/YF-RS-005/hit`
- 通过示例：`fixtures/YF-RS-005/pass`

### YF-RS-006 下标、切片可能越界

- 级别：`warn`
- 状态：`implemented`
- 范围：`production`
- 语言：rust
- 引擎：`rust.diag`
- 检查器：`rust.indexing`
- 原因：未证明长度的下标与切片会触发越界 panic
- 修复：Clippy indexing_slicing。优先 get、先验长度证明
- 边界说明：优先 get 或先验长度证明；W 级不得被 -D warnings 意外升级
- 命中示例：`fixtures/YF-RS-006/hit`
- 通过示例：`fixtures/YF-RS-006/pass`

### YF-RS-007 算术溢出风险、截断或符号丢失

- 级别：`warn`
- 状态：`implemented`
- 范围：`production`
- 语言：rust
- 引擎：`rust.diag`
- 检查器：`rust.arithmetic`
- 原因：未显式处理的算术溢出、截断或符号丢失会产生错误结果
- 修复：Clippy arithmetic_side_effects、cast_possible_truncation、cast_sign_loss。剂量使用 checked，计时回绕明确 wrapping
- 边界说明：剂量使用 checked，计时回绕明确 wrapping；W 级单独映射
- 命中示例：`fixtures/YF-RS-007/hit`
- 通过示例：`fixtures/YF-RS-007/pass`

### YF-RS-008 大数组或大型栈帧

- 级别：`warn`
- 状态：`implemented`
- 范围：`production`
- 语言：rust
- 引擎：`rust.diag`
- 检查器：`rust.large-stack`
- 原因：大数组或大型栈帧会超出目标任务栈预算
- 修复：Clippy 与目标栈预算，优先调用方提供空间
- 边界说明：按目标栈预算判定，优先调用方提供空间
- 命中示例：`fixtures/YF-RS-008/hit`
- 通过示例：`fixtures/YF-RS-008/pass`

### YF-RS-009 忽略 must_use 结果或启用 static mut 引用

- 级别：`error`
- 状态：`implemented`
- 范围：`production`
- 语言：rust
- 引擎：`rust.diag`
- 检查器：`rust.must-use-static-mut`
- 原因：忽略 must_use 结果或使用 static mut 引用会造成静默错误与并发风险
- 修复：rustc unused_must_use、static_mut_refs，显式处理错误与共享访问
- 边界说明：显式处理错误与共享访问；以 rustc 诊断为准
- 命中示例：`fixtures/YF-RS-009/hit`
- 通过示例：`fixtures/YF-RS-009/pass`
