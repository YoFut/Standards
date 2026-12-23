# M7 工具链信任与执行隔离

> 实现位置：`internal/config/execution.go`、`internal/runner/execpolicy.go`、`internal/runner/extrun.go`、`internal/trust/trust.go`

## 1. 审批记录扩展

`.yofut.trust.json` 保持 schema 1 兼容，`tools[]` 新增可选字段：

```json
{
  "name": "rustc",
  "path": "C:\\...\\rustc.exe",
  "digest": "sha256:...",
  "version": "1.90.0",
  "target": "xtensa-esp32s3-none-elf",
  "channel": "custom-alias",
  "approvedAt": "2026-12-24T00:00:00Z",
  "capabilities": ["call.resolved", "syntax.ast"]
}
```

- `approvedAt` 必须为 RFC3339（若提供）；
- 旧审批文件（无扩展字段）仍可读取与通过摘要校验；旧记录无 `target/capabilities` 时保持兼容（不按新目标/能力拒绝）；
- `trust.ApproveToolRecord` 写入完整记录；旧 `ApproveTool` 更新摘要/版本时视为重新审批，清空旧目标/能力声明并写入审批时间；
- `trust.FindApprovedTool` 按名称+真实路径+摘要返回记录；`ToolAllowsTarget`/`ToolHasCapability` 用于新记录的目标/能力匹配（旧记录兼容）。

## 2. 执行策略配置

`.yofut.toml` 可选 `[execution]`（未声明时使用相同默认值，无需修改旧配置）：

| 字段 | 默认 | 允许值 | 说明 |
|---|---|---|---|
| `network` | `deny` | `deny|allowlist` | 当前通过环境变量禁用代理/提示；OS 级网络命名空间未实现，记录在 `notEnforced` |
| `dependencyDownload` | `deny` | `deny|allow` | 设置 `GOPROXY=off`、`GOFLAGS=-mod=readonly`、`CARGO_NET_OFFLINE=true`、`NPM_CONFIG_OFFLINE=true`、`PIP_NO_INDEX=1` |
| `toolchainAutoInstall` | `deny` | `deny|allow` | 设置 `GOTOOLCHAIN=local`；禁止自动下载工具链 |
| `sourceFilesystem` | `readonly` | `readonly|writable` | `readonly` 时执行前后对受检文件做 SHA-256 校验，变化产生 `source_modified` 故障 |
| `buildFilesystem` | `isolated` | `isolated|shared` | 离线 Go 工作区禁用（`GOWORK=off` 除非项目自带 go.work）、JS/Rust 临时副本与临时 target 目录；跨平台文件系统命名空间未实现，记录在 `notEnforced` |
| `environmentInherit` | `allowlist` | `allowlist|inherit` | allowlist 仅继承批准变量；inherit 保留环境但仍追加离线变量并剔除代理 |
| `environmentAllow` | 内置安全列表 | 变量名数组 | 大小写不敏感匹配（Windows `Path`）；不允许 `=`/NUL/非法字符；重复变量（忽略大小写）拒绝 |
| `timeoutSeconds` | `300` | `1..86400` | 外部工具/适配器执行超时；进程树终止 |
| `maxProcesses` | `16` | `1..1024` | 策略记录字段（进程级并发限制尚未强制实现，见 notEnforced） |
| `maxOutputBytes` | `4194304` | `1024..67108864` | runExternal 输出上限，超限终止进程并分类 `output_limit` |

默认 `environmentAllow` 仅包含路径/工具链定位变量（`PATH/HOME/USERPROFILE/SystemRoot/TEMP/TMP/...`、`TARGET/CC/CXX/CFLAGS/CXXFLAGS`、`RUSTUP_HOME/CARGO_HOME/RUST_C/CARGO_TARGET_DIR`、`GOPATH/GOMODCACHE/GOCACHE/GOROOT/GOOS/GOARCH/CGO_ENABLED`、`PLATFORMIO_PACKAGES_DIR` 等），不包含凭据类变量。

## 3. 环境构造

`envForPolicy`：

1. allowlist 模式下过滤 `os.Environ()`；
2. 任何模式都剔除 `HTTP(S)_PROXY/ALL_PROXY/NO_PROXY/GOPROXY/GOTOOLCHAIN/GOWORK/GOFLAGS/CARGO_NET_OFFLINE/NPM_CONFIG_OFFLINE` 继承值；
3. 按策略追加空代理、`GIT_TERMINAL_PROMPT=0` 与离线变量；
4. `GOWORK=off`（构建隔离）；Go 适配器在项目根存在 `go.work` 时显式指向该文件。

## 4. 实际生效证据

每条执行记录新增：

```json
{
  "adapter": "ts-compiler-api",
  "contextDigests": {"config": "sha256:...", "arguments": "sha256:..."},
  "capabilities": {"resolvedCalls": "complete", "callGraph": "partial"},
  "outputDigest": "sha256:...",
  "policy": {
    "network": "deny",
    "dependencyDownload": "deny",
    "toolchainAutoInstall": "deny",
    "sourceReadonly": true,
    "buildIsolated": true,
    "environmentInherit": "allowlist",
    "enforced": ["process-tree-kill", "timeout", "output-limited", "env-allowlist", "network-env-disabled", "dependency-download-denied", "toolchain-auto-install-denied", "source-readonly-verified", "build-temp-dirs"],
    "notEnforced": ["network-namespace", "filesystem-namespace"]
  }
}
```

`enforced` 只列出实际落地的机制；未实现的操作系统级隔离如实写入 `notEnforced`，不伪装隔离保证。若执行期间受检源码被修改，记录 `source-readonly（执行期间源码被修改）` 到 `notEnforced` 并追加 `source_modified` 故障（退出码 2、不可发布）。

## 5. 平台差异

- Windows：新进程组 + `taskkill /T /F` 终止进程树；环境变量大小写不敏感匹配；临时副本位于 OS 临时目录。
- Linux/macOS：`Setpgid` 进程组终止（负 PID `SIGKILL`）；同样使用临时副本与临时 Cargo target。
- 两平台暂未实现：网络命名空间、只读挂载/沙箱文件系统、cgroup/seccomp 级资源限制、进程数硬限制。需要完整隔离的环境应在外层容器/沙箱中运行并另行审批。

## 6. 与门禁关系

- 未批准工具/适配器：只登记不执行；语义能力缺失按规则 `on_missing` 处理，发布阶段默认阻断；
- 工具摘要变化需重新审批（`trust approve-tool`）；`IsApprovedToolDigest` 复核真实文件摘要；
- 能力协商失败（版本/目标不匹配）记录 `toolchain_mismatch`/`unsupported`，不进入确认判定；
- 基线/例外不能绕过执行策略失败或缺失能力。