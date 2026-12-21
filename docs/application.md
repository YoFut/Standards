# 服务端与客户端规则集

级别见[执行约定](policy.md)。通用规则按语言选用，项目扩展见[本地规则](local-policy.md)。

## Go、Gin、GORM

| ID | 级别 | 命中条件 | 实施与替代 |
|---|---|---|---|
| YF-GO-001 | E | 请求或领域函数直接 panic、os.Exit、log.Fatal、Zap Fatal/Panic | 类型解析实际函数与方法，返回 error。启动入口和统一恢复边界分别登记 |
| YF-GO-002 | E | 丢弃序列化、写入、提交、消息发送等错误，含赋给空标识符 | errcheck 检查空白赋值，GORM 单独识别 .Error。显式处理或有理由的清理例外 |
| YF-GO-003 | E | 请求链新建 Background/TODO 丢失取消或未释放派生上下文 | contextcheck、lostcancel 加调用检查，传递请求 ctx。独立后台任务明确生命周期 |
| YF-GO-004 | E | 业务直接 http.Get/Post/PostForm、无上下文外呼或响应体泄漏 | 类型识别、noctx、bodyclose，统一客户端限制超时和响应体 |
| YF-GO-005 | W | 输入无已知上限即 ReadAll、循环直接启动 goroutine、用 Sleep 等待业务完成 | 识别限流与有界读取包装器，压测并验证退出 |
| YF-GO-006 | E | 复制已使用的锁或误用同步对象 | go vet、staticcheck。race 另行执行并记录覆盖范围 |
| YF-GO-007 | E | 领域实体中使用 map[string]any、无校验的单返回类型断言 | go/types 检查，使用 DTO、明确业务 ID 类型及受检转换 |
| YF-GO-008 | E | 业务直接使用 unsafe 或拼接外部输入交给 shell | go/analysis 检查调用目标与危险参数，使用显式参数及批准适配器 |
| YF-GO-009 | W | 正式服务使用 fmt.Print 系列直接输出 | 采用结构化日志。命令行输出与服务分开 |
| YF-DB-001 | E | 外部输入拼接 SQL 或直接控制 Order、Table、Select、Joins、Expr | 检查参数来源，值参数化、字段映射白名单。常量 SQL 与绑定值允许 |
| YF-DB-002 | E | 普通业务启用 AllowGlobalUpdate、Unscoped、SkipHooks 或启动隐式迁移 | 按 GORM 类型匹配，独立迁移及维护工具隔离 |
| YF-DB-003 | E | Transaction 回调中用外部 DB 执行本应属于事务的写入 | 识别回调参数及其别名，配套回滚测试 |
| YF-DB-004 | E | 事务内等待 HTTP、MQTT 或设备回执 | 检查已知调用和包装器，拆出事务外任务并验证重复提交 |
| YF-DB-005 | E | 指定版本或归属条件更新忽略 RowsAffected 或 .Error | 处理零行冲突、异常多行与写入错误 |
| YF-DB-006 | W | Save 全字段覆盖、无已知上限 Find | 显式字段和有界分页。小型字典需证明约束 |
| YF-DB-007 | E | Gin 直接绑定持久化实体后写库 | 仅绑定请求 DTO，显式映射可变字段，负例尝试修改角色与设备归属 |

## TypeScript、JavaScript 与浏览器

| ID | 级别 | 命中条件 | 实施与替代 |
|---|---|---|---|
| YF-TS-001 | E | 应用未启用 strict、noImplicitReturns 或编译失败 | tsc 读取实际生效配置，Vue 使用 vue-tsc |
| YF-TS-002 | E | 显式 any、as any、as unknown as T、宽泛 Function 或包装对象类型 | 类型 lint，unknown 收窄或明确签名；生成声明另设范围 |
| YF-TS-003 | W | 非空断言或可疑索引 | lint 与 noUncheckedIndexedAccess 迁移报告。正式 tsconfig 开启后的编译错误仍阻断 |
| YF-TS-004 | E | 对可选字段混用缺失与显式 undefined，破坏契约 | exactOptionalPropertyTypes，迁移时独立基线，禁止静默改为 null |
| YF-TS-005 | E | JSON.parse、响应 JSON 直接断言成领域对象且未经验证使用 | 识别可信解析入口，unknown 后用守卫，测试非法对象 |
| YF-TS-006 | E | Promise 被丢弃、异步回调误传同步位置 | 类型感知 lint，明确处理失败。void 本身不等于捕获拒绝 |
| YF-JS-001 | F | eval、动态 Function、字符串计时器 | AST，替换为静态函数映射 |
| YF-JS-002 | E | 生产 debugger、宽松相等比较、隐式整数截断 | Oxlint，严格比较和显式范围检查。位编码模块另行验证 |
| YF-JS-003 | W | console 输出或 alert 调试 | 统一日志或提示，敏感输出按 YF-BASE-005 阻断 |
| YF-WEB-001 | E | 未批准的 innerHTML、outerHTML、insertAdjacentHTML、document.write 或脚本 URL | 文本插值或经审查的富文本入口 |
| YF-WEB-002 | F | 将服务端秘密暴露为客户端环境变量或打包进浏览器 | 检查变量分类与产物，公开 API 地址允许。仅输出变量名 |
| YF-WEB-003 | W | 订阅、定时器、事件监听器或连接未发现清理路径 | 框架生命周期检查，加挂载卸载及请求竞态测试 |
| YF-REACT-001 | E | 违反 Hooks 调用规则、遗漏 Effect 依赖、异步 Effect 直接返回 Promise | React lint，拆出异步函数并清理 |
| YF-REACT-002 | E | 未批准 dangerouslySetInnerHTML、直接修改 props/state | React lint 和 AST，文本渲染与不可变更新 |
| YF-REACT-003 | W | 动态列表索引或随机 key、Effect 同步派生状态 | 优先稳定业务 ID 和渲染期派生 |
| YF-VUE-001 | E | 未批准 v-html、动态用户模板、修改 props | Vue 模板 AST 和 eslint-plugin-vue |
| YF-VUE-002 | E | computed 写入依赖、同元素 v-if 与 v-for、动态列表缺 key | Vue lint，使用纯计算与稳定键 |
| YF-VUE-003 | W | 无边界深度 watch 或卸载未清理副作用 | 缩小观察对象并清理 |
| YF-NODE-001 | E | 外部输入传 shell、new Buffer、未完成初始化即暴露 allocUnsafe 结果 | 类型及调用检查，使用参数数组和已初始化缓冲区 |
| YF-NODE-002 | E | 在线请求主路径同步文件或同步子进程 API | 异步 API。离线构建脚本可同步执行 |
| YF-NODE-003 | E | 发布安装未使用匹配锁文件、混用包管理器或隐式更新 | 按项目锁定版本安装，pnpm 项目 使用 pnpm install --frozen-lockfile |

类型感知规则必须记录解析的 tsconfig 和工具版本。Oxlint 不能覆盖的规则使用兼容插件或独立分析器，禁止静默丢弃配置。.mjs 必须列入 JS 文件清单，不能靠 tsc 检查数量推断已覆盖。
