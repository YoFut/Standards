// 本文件校验并构造 docs/local-policy.md 约定的本地策略目录，拒绝越界与链接。
package config

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/YoFut/Standards/internal/catalog"
)

// ValidatePolicyDirSyntax 校验 policy.directories 的语法、规范形式与互相重叠。
//
// 返回规范化后的相对路径列表（使用 / 分隔）。不访问文件系统。
func ValidatePolicyDirSyntax(dirs []string, field string) ([]string, error) {
	if len(dirs) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(dirs))
	for _, raw := range dirs {
		if raw == "" {
			return nil, fmt.Errorf("字段 %s 含空目录路径", field)
		}
		if strings.ContainsRune(raw, 0) {
			return nil, fmt.Errorf("字段 %s 目录 %q 含非法字符", field, raw)
		}
		if strings.Contains(raw, "\\") {
			return nil, fmt.Errorf("字段 %s 目录 %q 必须使用 / 分隔", field, raw)
		}
		if strings.HasPrefix(raw, "/") || strings.Contains(raw, ":") {
			return nil, fmt.Errorf("字段 %s 目录 %q 不允许绝对路径、盘符或 UNC", field, raw)
		}
		segs := strings.Split(raw, "/")
		for _, seg := range segs {
			if seg == "" || seg == "." || seg == ".." {
				return nil, fmt.Errorf("字段 %s 目录 %q 含非法路径段 %q", field, raw, seg)
			}
			if strings.TrimSpace(seg) != seg || strings.HasSuffix(seg, ".") {
				return nil, fmt.Errorf("字段 %s 目录 %q 含别名或首尾空白段 %q", field, raw, seg)
			}
		}
		clean := strings.Join(segs, "/")
		if clean != raw {
			return nil, fmt.Errorf("字段 %s 目录 %q 未规范化", field, raw)
		}
		out = append(out, clean)
	}
	// 重复、互相包含或指向项目根均拒绝。
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			a, b := out[i], out[j]
			if runtime.GOOS == "windows" {
				a, b = strings.ToLower(a), strings.ToLower(b)
			}
			if a == b || strings.HasPrefix(b, a+"/") || strings.HasPrefix(a, b+"/") {
				return nil, fmt.Errorf("字段 %s 目录 %q 与 %q 重叠或重复", field, out[i], out[j])
			}
		}
	}
	return out, nil
}

// ValidatePolicyDirectories 逐段校验本地策略目录并检查其文件树安全性。
//
// 参数：
//   - root：项目根目录绝对路径
//   - dirs：配置声明的相对目录列表
//
// 返回：规范化相对路径；拒绝绝对路径、盘符、UNC、..、符号链接、junction、
// 重叠、缺失、不可读、空目录或没有有效规则文件的目录。
func ValidatePolicyDirectories(root string, dirs []string) ([]string, error) {
	norm, err := ValidatePolicyDirSyntax(dirs, "policy.directories")
	if err != nil {
		return nil, err
	}
	if len(norm) == 0 {
		return nil, nil
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("解析项目根失败: %w", err)
	}
	rootAbs = filepath.Clean(rootAbs)

	for _, rel := range norm {
		cur := rootAbs
		segs := strings.Split(rel, "/")
		for _, seg := range segs {
			cur = filepath.Join(cur, seg)
			info, err := os.Lstat(cur)
			if err != nil {
				return nil, fmt.Errorf("策略目录 %q 不存在或不可读: %w", rel, err)
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("策略目录 %q 路径含符号链接或 junction: %s", rel, filepath.ToSlash(seg))
			}
			if !info.IsDir() {
				return nil, fmt.Errorf("策略目录 %q 的路径段不是目录: %s", rel, filepath.ToSlash(seg))
			}
		}
		if !withinRoot(rootAbs, cur) {
			return nil, fmt.Errorf("策略目录 %q 越出项目根", rel)
		}
		ruleCount := 0
		err := filepath.WalkDir(cur, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return fmt.Errorf("读取策略目录 %q 失败: %w", rel, walkErr)
			}
			if p == cur {
				return nil
			}
			info, lerr := os.Lstat(p)
			if lerr != nil {
				return fmt.Errorf("读取策略目录 %q 项 %s 失败: %w", rel, filepath.ToSlash(p), lerr)
			}
			if info.Mode()&os.ModeSymlink != 0 {
				inner, _ := filepath.Rel(cur, p)
				return fmt.Errorf("策略目录 %q 含禁止的符号链接或 junction: %s", rel, filepath.ToSlash(inner))
			}
			if d.IsDir() {
				return nil
			}
			inner, _ := filepath.Rel(cur, p)
			parts := strings.Split(filepath.ToSlash(inner), "/")
			if len(parts) == 3 && parts[0] == "rules" && strings.HasSuffix(parts[2], ".toml") {
				ruleCount++
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if ruleCount == 0 {
			return nil, fmt.Errorf("策略目录 %q 无有效规则（需包含 rules/<类别>/<ID>.toml）", rel)
		}
	}
	return norm, nil
}

// LocalSources 校验策略目录并构造受限的本地规则来源。
//
// 参数：
//   - root：项目根目录
//   - cfg：已加载项目配置
//
// 返回：来源列表；未声明 policy.directories 时返回空列表，保持原有行为。
func LocalSources(root string, cfg *Config) ([]catalog.Source, error) {
	if cfg == nil || len(cfg.Policy.Directories) == 0 {
		return nil, nil
	}
	norm, err := ValidatePolicyDirectories(root, cfg.Policy.Directories)
	if err != nil {
		return nil, err
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("解析项目根失败: %w", err)
	}
	out := make([]catalog.Source, 0, len(norm))
	for _, rel := range norm {
		abs := filepath.Join(rootAbs, filepath.FromSlash(rel))
		out = append(out, catalog.Source{
			Kind: "local",
			Root: rel,
			FS:   os.DirFS(abs),
		})
	}
	return out, nil
}

// BusinessExcludePatterns 返回业务源码扫描需要追加的排除模式，避免本地规则目录与夹具被业务扫描。
func BusinessExcludePatterns(cfg *Config) []string {
	if cfg == nil || len(cfg.Policy.Directories) == 0 {
		return nil
	}
	out := make([]string, 0, len(cfg.Policy.Directories)*2)
	for _, rel := range cfg.Policy.Directories {
		out = append(out, rel, rel+"/**")
	}
	return out
}
