# 兼容性矩阵（自动生成）

目标复核日期：2026-12-22；策略：range；通道：stable；平台：windows/amd64、linux/amd64。

状态说明：仅当存在与样本匹配的真实执行记录时才标记“已实测”或“真实失败”；其余保持“未实测”。文档声明与适配器存在不计为通过。

## clang

| 系列 | 样本 | 状态 | 平台 / 版本 | 能力 | 说明 |
|---|---|---|---|---|---|
| 14.x | 14.x | 未实测 | - | syntax-only、diagnostics、target | 待验 |
| 16.x | 16.x | 未实测 | - | syntax-only、diagnostics、target | 待验 |
| 20.x | 20.x | 未实测 | - | syntax-only、diagnostics、target | 待验 |
| 23.x | 23.1.x | 未实测 | - | syntax-only、diagnostics、target | 待验 |

## gcc

| 系列 | 样本 | 状态 | 平台 / 版本 | 能力 | 说明 |
|---|---|---|---|---|---|
| 8.x | 8.x | 未实测 | - | syntax-only、diagnostics、target | 待验 |
| 12.x | 12.x | 未实测 | - | syntax-only、diagnostics、target | 待验 |
| 14.x | 14.x | 未实测 | - | syntax-only、diagnostics、target | 待验 |
| 16.x | 16.2.x | 未实测 | - | syntax-only、diagnostics、target | 待验 |

## go

| 系列 | 样本 | 状态 | 平台 / 版本 | 能力 | 说明 |
|---|---|---|---|---|---|
| 1.22.x | 1.22.2 | 未实测（仅探测） | windows/amd64 go version go1.22.2 windows/amd64 仅探测 | module-load、stdlib-types、alias-resolution | 本机 PATH 探测 |
| 1.26.x | 1.26.8 | 未实测 | - | module-load、stdlib-types、alias-resolution | 待验 |
| 1.26.x | 1.26.9 | 未实测 | - | module-load、stdlib-types、alias-resolution | 待验 |
| 1.27.x | 1.27.4 | 未实测 | - | module-load、stdlib-types、alias-resolution | 待验 |
| 1.27.x | 1.27.5 | 未实测 | - | module-load、stdlib-types、alias-resolution | 待验 |

## node

| 系列 | 样本 | 状态 | 平台 / 版本 | 能力 | 说明 |
|---|---|---|---|---|---|
| 22.x | 22.x | 未实测 | - | version、esm | 待验 |
| 24.x | 24.x | 未实测（仅探测） | windows/amd64 v24.22.1 仅探测 | version、esm | 本机 PATH 探测 |
| 26.x | 26.x | 未实测 | - | version、esm | 待验 |

## react

| 系列 | 样本 | 状态 | 平台 / 版本 | 能力 | 说明 |
|---|---|---|---|---|---|
| 17.x | 17.x | 未实测 | - | jsx、tsx、hooks | 待验 |
| 18.x | 18.x | 未实测 | - | jsx、tsx、hooks | 待验 |
| 19.x | 19.3.x | 未实测 | - | jsx、tsx、hooks | 待验 |

## rust

| 系列 | 样本 | 状态 | 平台 / 版本 | 能力 | 说明 |
|---|---|---|---|---|---|
| 1.75.x | 1.75.x | 未实测 | - | cargo-metadata、clippy-json、target | 待验 |
| 1.85.x | 1.85.x | 未实测 | - | cargo-metadata、clippy-json、target | 待验 |
| 1.90.x | 1.90.x | 未实测 | - | cargo-metadata、clippy-json、target | 待验 |
| 1.100.x | 1.100.1 | 未实测 | - | cargo-metadata、clippy-json、target | 待验 |

## typescript

| 系列 | 样本 | 状态 | 平台 / 版本 | 能力 | 说明 |
|---|---|---|---|---|---|
| 5.x | 5.9.x | 未实测 | - | project-config、no-emit、diagnostics | 待验 |
| 6.x | 6.0.x | 未实测 | - | project-config、no-emit、diagnostics | 待验 |
| 7.x | 7.0.2 | 未实测 | - | project-config、no-emit、diagnostics | 待验 |
| 7.x | 7.1.x | 未实测 | - | project-config、no-emit、diagnostics | 待验 |

## vue

| 系列 | 样本 | 状态 | 平台 / 版本 | 能力 | 说明 |
|---|---|---|---|---|---|
| 2.7.x | 2.7.x | 未实测 | - | sfc、template、script | 待验 |
| 3.x | 3.4.x | 未实测 | - | sfc、template、script | 待验 |
| 3.x | 3.5.x | 未实测 | - | sfc、template、script | 待验 |

