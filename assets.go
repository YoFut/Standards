// Package standards 提供仓库根目录内嵌的规则、预设与夹具资源。
//
// 文件类型：资源嵌入入口
//
// 用法：
//
//	var fsys fs.FS = standards.Assets
//	cat, err := catalog.Load(fsys)
//
// 依赖方向：本包只依赖标准库 embed，不包含业务逻辑。
package standards

import "embed"

// Assets 内嵌 rules、presets、fixtures 与兼容目标矩阵，运行时二进制不依赖源码工作目录。
//
//go:embed rules/*/YF-*.toml presets/*.toml fixtures/YF-* compatibility/targets.toml
var Assets embed.FS
