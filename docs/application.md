# 服务端与客户端项目指南

本页面向使用 Go、Gin/GORM、TypeScript/JavaScript、React、Vue 和 Node.js 的开发者：如何选择预设、准备项目、运行检查以及理解每条规则。规则级别与基线/例外见 [执行约定](policy.md)；项目专用规则见 [私有规则编撰指南](local-policy.md)。

## 1. 第一次接入

### Go 服务

在项目根创建 `.yofut.toml`：

```toml
schema = 1
extends = ["backend-go"]          # 或 ["go"]、["go", "db"]

[project]
name = "my-service"
include = ["**/*.go", "go.mod", "go.sum"]
exclude = ["vendor/**", "**/*_test.go"]

[policy]
directories = [".yofut"]          # 只有需要私有规则时才需要
```

第一次使用可先跑最小示例：

```sh
yofut init --preset starter-go --root <项目目录>
yofut verify --root <项目目录>
yofut check --mode auto --root <项目目录>
```

`starter-go` 只包含最小规则集且 `release = false`；正式接入后改用 `backend-go` 或 `go` + `db`。

### TypeScript / 前端

```toml
schema = 1
extends = ["frontend-react"]      # 或 ["frontend-vue"]、["typescript"]

[project]
name = "web"
include = ["src/**/*.ts", "src/**/*.tsx", "src/**/*.vue", "src/**/*.mjs"]
exclude = ["dist/**", "node_modules/**"]
```

- 需要真实类型诊断时，在项目安装匹配的 `typescript` / `vue-tsc` 并批准真实入口：

  ```sh
  yofut trust approve-tool node <node 可执行路径> --root <项目目录>
  yofut trust approve-tool typescript <项目真实 tsc 入口> --root <项目目录>
  yofut trust approve-tool vue <项目真实 vue-tsc 入口> --root <项目目录>
  ```

- 未安装或未批准时，`--mode basic`/`auto` 仍会运行内置语法级检查，并明确列出缺失的增强；`--mode native` 或 `--release` 需要强制工具可用。

### Node.js 服务/脚本

```toml
schema = 1
extends = ["node"]

[project]
name = "api"
include = ["src/**/*.js", "src/**/*.mjs", "src/**/*.cjs", "package.json"]
exclude = ["node_modules/**", "dist/**"]
```

### 检查命令速查

```sh
yofut doctor --root <目录>                         # 发现目标、工具、能力与覆盖情况
yofut verify --root <目录>                         # 校验配置、锁、预设、夹具
yofut check --mode basic --format json --root <目录>
yofut check --mode auto --format json --root <目录>
yofut check --mode native --format json --root <目录>
yofut check --ci --frozen --format json --root <目录>
yofut lock --update --strategy exact --root <目录>
```

## 2. Go、Gin、GORM

| 规则 | 默认级别 | 什么情况会命中 | 如何修复 |
|---|---|---|---|
| `YF-GO-001` | error | 请求或领域函数直接 `panic`、`os.Exit`、`log.Fatal`、Zap `Fatal/Panic` | 返回 `error`；启动入口和统一恢复边界单独登记 |
| `YF-GO-002` | error | 丢弃序列化、写入、提交、消息发送等错误，包括赋给 `_`；GORM `.Error` 被丢弃 | 显式处理错误，或对清理/关闭错误写出有依据的例外 |
| `YF-GO-003` | error | 请求链新建 `context.Background/TODO`，丢失取消或未释放派生上下文 | 传递请求 `ctx`；独立后台任务明确生命周期 |
| `YF-GO-004` | error | 业务直接 `http.Get/Post/PostForm`、无上下文外呼或响应体未关闭 | 统一使用带超时和 `ctx` 的客户端，关闭响应体 |
| `YF-GO-005` | warn | 输入无上限即 `ReadAll`、循环直接起 goroutine、用 `Sleep` 等待业务完成 | 使用有界读取、worker 池和有明确完成信号的同步 |
| `YF-GO-006` | error | 复制已使用的锁或误用同步对象 | 避免复制 `sync.Mutex`/`WaitGroup` 等；需要竞态检查时单独执行并记录覆盖 |
| `YF-GO-007` | error | 领域实体使用 `map[string]any`，或无校验的单返回类型断言 | 使用明确 DTO、业务 ID 类型和受检转换 |
| `YF-GO-008` | error | 业务直接使用 `unsafe`，或把外部输入拼接进 shell | 移除 `unsafe`；使用参数数组和受控适配器 |
| `YF-GO-009` | warn | 正式服务直接使用 `fmt.Print` 系列输出 | 改为项目批准的结构化日志；命令行与服务输出分离 |
| `YF-DB-001` | error | 外部输入拼接 SQL，或直接控制 `Order`、`Table`、`Select`、`Joins`、`Expr` | 参数化查询 + 字段映射白名单；常量 SQL 与绑定值允许 |
| `YF-DB-002` | error | 普通业务启用 `AllowGlobalUpdate`、`Unscoped`、`SkipHooks` 或启动隐式迁移 | 独立迁移工具/维护脚本，业务代码不启用全局旁路 |
| `YF-DB-003` | error | `Transaction` 回调中使用外部 DB 执行本应属于事务的写入 | 事务内统一使用回调参数 `tx` 及其别名，配套回滚测试 |
| `YF-DB-004` | error | 事务内等待 HTTP、MQTT 或设备回执 | 拆出事务外任务，并验证重复提交 |
| `YF-DB-005` | error | 条件更新忽略 `RowsAffected` 或 `.Error` | 检查零行冲突、异常多行与写入错误 |
| `YF-DB-006` | warn | `Save` 全字段覆盖、无已知上限的 `Find` | 显式字段更新和有界分页；小型字典需证明约束 |
| `YF-DB-007` | error | Gin 直接绑定持久化实体后写库 | 仅绑定请求 DTO，显式映射允许修改的字段；负例验证角色与设备归属不可篡改 |

## 3. TypeScript、JavaScript 与浏览器

| 规则 | 默认级别 | 什么情况会命中 | 如何修复 |
|---|---|---|---|
| `YF-TS-001` | error | 应用未启用 `strict`、`noImplicitReturns` 或编译失败 | 让 `tsc`/`vue-tsc` 读取实际生效配置；Vue 使用 `vue-tsc` |
| `YF-TS-002` | error | 显式 `any`、`as any`、`as unknown as T`、宽泛 `Function` 或包装对象类型 | 用 `unknown` 收窄或明确签名；生成声明单独设置范围 |
| `YF-TS-003` | warn | 非空断言或可疑索引 | 迁移到 `noUncheckedIndexedAccess` 并处理索引；正式配置开启后的编译错误仍阻断 |
| `YF-TS-004` | error | 对可选字段混用缺失与显式 `undefined`，破坏契约 | 开启 `exactOptionalPropertyTypes`；迁移期用独立基线，禁止静默改为 `null` |
| `YF-TS-005` | error | `JSON.parse`/响应 JSON 直接断言成领域对象且未经验证使用 | 先用 `unknown` 和运行时守卫验证，测试非法对象 |
| `YF-TS-006` | error | Promise 被丢弃、异步回调误传同步位置 | 明确处理失败；`void` 不等于捕获拒绝 |
| `YF-JS-001` | forbid | `eval`、动态 `Function`、字符串计时器 | 替换为静态函数映射 |
| `YF-JS-002` | error | 生产 `debugger`、宽松相等比较、隐式整数截断 | 严格比较和显式范围检查；位编码模块单独验证 |
| `YF-JS-003` | warn | `console` 输出或 `alert` 调试 | 统一日志或提示；敏感输出按 `YF-BASE-005` 阻断 |
| `YF-WEB-001` | error | 未批准的 `innerHTML`、`outerHTML`、`insertAdjacentHTML`、`document.write` 或脚本 URL | 使用文本插值或经审查的富文本入口 |
| `YF-WEB-002` | forbid | 服务端秘密暴露为客户端环境变量或打包进浏览器 | 检查变量分类与产物；只输出变量名，公开 API 地址允许 |
| `YF-WEB-003` | warn | 订阅、定时器、事件监听器或连接未发现清理路径 | 在框架生命周期中清理，并加挂载/卸载竞态测试 |
| `YF-REACT-001` | error | 违反 Hooks 调用规则、遗漏 Effect 依赖、异步 Effect 直接返回 Promise | 按 React 规则组织 Hooks；异步逻辑拆出并清理 |
| `YF-REACT-002` | error | 未批准 `dangerouslySetInnerHTML`、直接修改 props/state | 文本渲染与不可变更新 |
| `YF-REACT-003` | warn | 动态列表使用索引或随机 key、Effect 同步派生状态 | 使用稳定业务 ID，在渲染期派生 |
| `YF-VUE-001` | error | 未批准 `v-html`、动态用户模板、修改 props | Vue 模板 AST 与 lint 修复，使用纯数据流 |
| `YF-VUE-002` | error | `computed` 写入依赖、同元素 `v-if` 与 `v-for`、动态列表缺 key | 使用纯计算与稳定键 |
| `YF-VUE-003` | warn | 无边界深度 `watch` 或卸载未清理副作用 | 缩小观察对象并清理副作用 |
| `YF-NODE-001` | error | 外部输入传给 shell、`new Buffer`、未初始化即暴露 `allocUnsafe` 结果 | 参数数组调用、`Buffer.alloc`/初始化后使用 |
| `YF-NODE-002` | error | 在线请求主路径使用同步文件/子进程 API | 使用异步 API；离线构建脚本允许同步 |
| `YF-NODE-003` | error | 发布安装未使用匹配锁文件、混用包管理器或隐式更新 | 按项目锁定版本安装；pnpm 项目使用 `pnpm install --frozen-lockfile` |

## 4. 类型与原生工具证据

- 类型感知规则要求记录实际解析的 `tsconfig` 和工具版本；`Oxlint` 不能覆盖的规则用兼容插件或独立分析器，禁止静默丢弃配置。
- `.mjs` 必须列入 JS 文件范围，不能通过 tsc 检查数量推断已覆盖。
- 前端项目使用 `basic`/`auto` 可在未安装本地工具时获得内置语法级结果；需要发布或严格类型门禁时使用 `release`/`native` 并准备批准的工具与证据。
- 检查结果中的 `coverage` 会明确区分 `passed`、`findings`、`partial`、`deferred`、`not_applicable`；不要把 `deferred` 当通过。

## 5. 常见排查

| 现象 | 处理 |
|---|---|
| `verify` 提示锁漂移 | 显式运行 `yofut lock --update --strategy exact --root <目录>`；不要手改锁 |
| 规则被标记 `unsupported`/缺少工具 | 运行 `yofut doctor --root <目录>` 查看能力；安装并 `trust approve-tool`，或使用 `--mode basic` |
| 子工程/多包未被发现 | 运行 `yofut discover --format json --root <工作区>` 检查根目录、`include`/`exclude` 与目标归属 |
| 想迁移存量问题 | `yofut baseline create` 生成基线并提交审阅；CI 发布仍拒绝基线命中 |
| 需要临时放行单条诊断 | 在 `.yofut.exceptions.toml` 写精确到规则/文件/符号/指纹的记录，附带责任人、审批和 UTC 到期日 |
| 需要项目专属规则 | 参考 [私有规则编撰指南](local-policy.md)，规则放在业务仓库 `.yofut/`，不要提交到公共仓库 |