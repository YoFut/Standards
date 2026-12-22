// 本文件校验 schema 2 多工程配置、工程根路径安全与工具链策略语法。
package config

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/YoFut/Standards/internal/compat"
)

var allowedProjectKinds = map[string]bool{
	"go-module":    true,
	"go-workspace": true,
	"vite":         true,
	"react":        true,
	"vue":          true,
	"node":         true,
	"typescript":   true,
	"package":      true,
	"cargo":        true,
	"rust":         true,
	"platformio":   true,
	"cmake":        true,
	"compile-db":   true,
	"cpp":          true,
	"c":            true,
	"generic":      true,
}

var allowedToolchainNames = map[string]bool{
	"go":         true,
	"typescript": true,
	"node":       true,
	"react":      true,
	"vue":        true,
	"rust":       true,
	"gcc":        true,
	"clang":      true,
}

// defaultIncludeForKind 返回省略 include 时按工程类型给出的默认源码范围。
// 任何默认都不扩大工作区根；仅用于项目内部匹配。
func defaultIncludeForKind(kind string) []string {
	switch kind {
	case "go-module", "go-workspace":
		return []string{"**/*.go"}
	case "vite", "react", "vue", "node", "typescript", "package":
		return []string{"**/*.ts", "**/*.tsx", "**/*.js", "**/*.jsx", "**/*.mjs", "**/*.cjs", "**/*.vue"}
	case "cargo", "rust":
		return []string{"**/*.rs"}
	case "platformio", "cpp", "c", "cmake", "compile-db":
		return []string{"**/*.c", "**/*.cc", "**/*.cpp", "**/*.cxx", "**/*.h", "**/*.hpp", "**/*.hh"}
	default:
		return []string{"**/*"}
	}
}

// ValidateProjectRootSyntax 校验工程根相对路径语法，拒绝绝对路径、盘符、UNC、.. 与反斜杠。
func ValidateProjectRootSyntax(raw, field string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("字段 %s 不能为空", field)
	}
	if raw == "." {
		return raw, nil
	}
	if strings.ContainsRune(raw, 0) {
		return "", fmt.Errorf("字段 %s 路径 %q 含非法字符", field, raw)
	}
	if strings.Contains(raw, "\\") {
		return "", fmt.Errorf("字段 %s 路径 %q 必须使用 / 分隔", field, raw)
	}
	if strings.HasPrefix(raw, "/") || strings.Contains(raw, ":") {
		return "", fmt.Errorf("字段 %s 路径 %q 不允许绝对路径、盘符或 UNC", field, raw)
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("字段 %s 路径 %q 含非法段 %q", field, raw, seg)
		}
		if strings.TrimSpace(seg) != seg || strings.HasSuffix(seg, ".") {
			return "", fmt.Errorf("字段 %s 路径 %q 含别名或首尾空白段 %q", field, raw, seg)
		}
	}
	clean := path.Clean(raw)
	if clean != raw {
		return "", fmt.Errorf("字段 %s 路径 %q 未规范化", field, raw)
	}
	return raw, nil
}

// ValidateProjectRoot 校验工程根目录存在、逐段无符号链接/junction 且位于工作区根内。
func ValidateProjectRoot(workspaceRoot, rel string) (string, error) {
	rootAbs, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return "", fmt.Errorf("解析工作区根失败: %w", err)
	}
	rootAbs = filepath.Clean(rootAbs)
	cur := rootAbs
	if rel != "." {
		for _, seg := range strings.Split(rel, "/") {
			cur = filepath.Join(cur, seg)
			info, statErr := os.Lstat(cur)
			if statErr != nil {
				return "", fmt.Errorf("工程根 %q 不存在或不可读: %w", rel, statErr)
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return "", fmt.Errorf("工程根 %q 路径含符号链接或 junction: %s", rel, seg)
			}
			if !info.IsDir() {
				return "", fmt.Errorf("工程根 %q 的路径段不是目录: %s", rel, seg)
			}
		}
	}
	if !withinRoot(rootAbs, cur) {
		return "", fmt.Errorf("工程根 %q 越出工作区根", rel)
	}
	return cur, nil
}

// ConfigHasToolchains 返回配置是否声明了隔离工具链。
func (c *Config) ConfigHasToolchains() bool {
	return c != nil && len(c.Toolchains) > 0
}

// validateConfigV2 校验 M6 多工程配置。
func validateConfigV2(root string, cfg *Config) error {
	if strings.TrimSpace(cfg.Workspace.Name) == "" {
		return fmt.Errorf("字段 workspace.name 不能为空")
	}
	if len(cfg.Projects) == 0 {
		return fmt.Errorf("字段 projects 不能为空，至少声明一个工程")
	}
	if err := ValidatePatterns(cfg.Policy.Directories, "policy.directories"); err != nil {
		return err
	}
	if _, err := ValidatePolicyDirSyntax(cfg.Policy.Directories, "policy.directories"); err != nil {
		return err
	}
	for rid, sev := range cfg.Rules {
		if !catalogSeverity(sev) {
			return fmt.Errorf("规则 %s 的目标级别 %q 不是 forbid、error、warn、off 之一", rid, sev)
		}
	}
	names := map[string]bool{}
	for i := range cfg.Projects {
		p := &cfg.Projects[i]
		prefix := fmt.Sprintf("projects[%d]", i)
		if strings.TrimSpace(p.Name) == "" {
			return fmt.Errorf("%s.name 不能为空", prefix)
		}
		if names[p.Name] {
			return fmt.Errorf("%s.name %q 重复", prefix, p.Name)
		}
		names[p.Name] = true
		if strings.TrimSpace(p.Kind) == "" {
			return fmt.Errorf("工程 %q 的 kind 不能为空", p.Name)
		}
		if !allowedProjectKinds[p.Kind] {
			return fmt.Errorf("工程 %q 的 kind %q 不受支持", p.Name, p.Kind)
		}
		normRoot, err := ValidateProjectRootSyntax(p.Root, "projects.root")
		if err != nil {
			return fmt.Errorf("工程 %q: %w", p.Name, err)
		}
		p.Root = normRoot
		if _, err := ValidateProjectRoot(root, normRoot); err != nil {
			return fmt.Errorf("工程 %q: %w", p.Name, err)
		}
		if len(p.Include) == 0 {
			p.Include = defaultIncludeForKind(p.Kind)
		}
		if err := ValidatePatterns(p.Include, "projects.include"); err != nil {
			return fmt.Errorf("工程 %q: %w", p.Name, err)
		}
		if err := ValidatePatterns(p.Exclude, "projects.exclude"); err != nil {
			return fmt.Errorf("工程 %q: %w", p.Name, err)
		}
		for rid, sev := range p.Rules {
			if !catalogSeverity(sev) {
				return fmt.Errorf("工程 %q 规则 %s 的目标级别 %q 不是 forbid、error、warn、off 之一", p.Name, rid, sev)
			}
		}
		toolNames := make([]string, 0, len(p.Toolchain))
		for name := range p.Toolchain {
			toolNames = append(toolNames, name)
		}
		sort.Strings(toolNames)
		for _, name := range toolNames {
			if !allowedToolchainNames[name] {
				return fmt.Errorf("工程 %q 的 toolchain 引用未知工具 %q", p.Name, name)
			}
			if _, err := compat.ParsePolicy(p.Toolchain[name]); err != nil {
				return fmt.Errorf("工程 %q 的 toolchain.%s 无效: %w", p.Name, name, err)
			}
		}
		// 工作区级预设与工程预设不得同时缺失。
		if len(cfg.Workspace.Extends) == 0 && len(p.Extends) == 0 {
			return fmt.Errorf("工程 %q 没有任何 extends 预设", p.Name)
		}
	}
	if err := validateToolchains(root, cfg); err != nil {
		return err
	}
	return nil
}

// validateToolchains 校验 [toolchains.*] 的声明范围、隔离目录与策略字段。
func validateToolchains(root string, cfg *Config) error {
	if len(cfg.Toolchains) == 0 {
		return nil
	}
	allowed := map[string]bool{"rust": true, "gcc": true, "clang": true}
	names := make([]string, 0, len(cfg.Toolchains))
	for name := range cfg.Toolchains {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		tc := cfg.Toolchains[name]
		if !allowed[name] {
			return fmt.Errorf("toolchains 引用未知工具链 %q", name)
		}
		if err := validateTokenField(tc.Channel, "toolchains."+name+".channel"); err != nil {
			return err
		}
		if err := validateTokenField(tc.Target, "toolchains."+name+".target"); err != nil {
			return err
		}
		switch name {
		case "rust":
			switch tc.Provider {
			case "", "rustup", "path":
			default:
				return fmt.Errorf("toolchains.rust.provider 值 %q 不受支持（仅 rustup 或 path）", tc.Provider)
			}
			if tc.Provider == "" && tc.Channel == "" && tc.Path == "" {
				return fmt.Errorf("toolchains.rust 需要 provider/channel 或 path")
			}
			if tc.Provider != "path" && strings.TrimSpace(tc.Channel) == "" && strings.TrimSpace(tc.Path) == "" {
				return fmt.Errorf("toolchains.rust.channel 不能为空")
			}
			if err := validateWorkspaceRelDir(root, tc.RustupHome, "toolchains.rust.rustup_home"); err != nil {
				return err
			}
			if err := validateWorkspaceRelDir(root, tc.CargoHome, "toolchains.rust.cargo_home"); err != nil {
				return err
			}
			if tc.Path != "" {
				if err := validateToolchainPath(root, tc.Path, "toolchains.rust.path"); err != nil {
					return err
				}
			}
		default:
			if tc.Provider != "" && tc.Provider != "path" {
				return fmt.Errorf("toolchains.%s.provider 值 %q 不受支持（仅 path）", name, tc.Provider)
			}
			if tc.Path == "" {
				return fmt.Errorf("toolchains.%s 需要显式 path", name)
			}
			if err := validateToolchainPath(root, tc.Path, "toolchains."+name+".path"); err != nil {
				return err
			}
			if tc.Channel != "" && tc.Channel != "auto" {
				return fmt.Errorf("toolchains.%s 不接受 channel，请使用 path 与版本策略", name)
			}
			if tc.AllowCustom {
				return fmt.Errorf("toolchains.%s 不接受 allow_custom", name)
			}
		}
	}
	return nil
}

// validateTokenField 限制工具链通道/目标名称为安全标识符。
func validateTokenField(v, field string) error {
	if v == "" {
		return nil
	}
	if len(v) > 128 {
		return fmt.Errorf("字段 %s 过长", field)
	}
	if strings.HasPrefix(v, "-") || strings.ContainsAny(v, "\\/ :;'\"$&|<>()[]{}*?") || strings.ContainsRune(v, '`') || strings.ContainsAny(v, "\r\n\t") {
		return fmt.Errorf("字段 %s 值 %q 含非法字符", field, v)
	}
	return nil
}

// validateWorkspaceRelDir 校验项目隔离目录为工作区内安全的相对路径（允许尚不存在）。
func validateWorkspaceRelDir(root, rel, field string) error {
	if rel == "" {
		return nil
	}
	norm, err := ValidateProjectRootSyntax(rel, field)
	if err != nil {
		return err
	}
	if norm == "." {
		return fmt.Errorf("字段 %s 不能指向工作区根", field)
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	cur := rootAbs
	for _, seg := range strings.Split(norm, "/") {
		cur = filepath.Join(cur, seg)
		info, lerr := os.Lstat(cur)
		if lerr != nil {
			if os.IsNotExist(lerr) {
				break
			}
			return fmt.Errorf("字段 %s 无法读取: %w", field, lerr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("字段 %s 路径含符号链接或 junction: %s", field, seg)
		}
		if !info.IsDir() {
			return fmt.Errorf("字段 %s 路径段不是目录: %s", field, seg)
		}
	}
	return nil
}

// validateToolchainPath 校验显式工具链路径：相对路径位于工作区内且无链接，绝对路径仅作声明待审批。
func validateToolchainPath(root, raw, field string) error {
	if raw == "" || strings.ContainsRune(raw, 0) || strings.Contains(raw, "\\") {
		return fmt.Errorf("字段 %s 路径非法", field)
	}
	if filepath.IsAbs(raw) || strings.Contains(raw, ":") {
		return nil
	}
	norm := path.Clean(filepath.ToSlash(raw))
	if norm == ".." || strings.HasPrefix(norm, "../") {
		return fmt.Errorf("字段 %s 路径越出工作区: %q", field, raw)
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	cur := rootAbs
	for _, seg := range strings.Split(norm, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("字段 %s 路径含非法段: %q", field, raw)
		}
		cur = filepath.Join(cur, seg)
		info, lerr := os.Lstat(cur)
		if lerr != nil {
			if os.IsNotExist(lerr) {
				break
			}
			return fmt.Errorf("字段 %s 无法读取: %w", field, lerr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("字段 %s 路径含符号链接或 junction", field)
		}
	}
	return nil
}

// catalogSeverity 避免与 catalog 循环依赖时的别名包装。
func catalogSeverity(sev string) bool {
	switch sev {
	case "forbid", "error", "warn", "off":
		return true
	default:
		return false
	}
}

// EffectiveExtends 返回某个工程合并工作区与工程级 extends 后的预设列表。
func EffectiveExtends(cfg *Config, p ProjectConfig) []string {
	if !cfg.IsSchema2() {
		return append([]string{}, p.Extends...)
	}
	out := make([]string, 0, len(cfg.Workspace.Extends)+len(p.Extends))
	out = append(out, cfg.Workspace.Extends...)
	out = append(out, p.Extends...)
	return out
}

// EffectiveRules 返回某个工程合并全局与工程级规则覆盖后的映射。
func EffectiveRules(cfg *Config, p ProjectConfig) map[string]string {
	out := map[string]string{}
	for k, v := range cfg.Rules {
		out[k] = v
	}
	for k, v := range p.Rules {
		out[k] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ConfigDigestM6 计算 schema 2 配置的规范化摘要；策略写法 1.27/1.27.x 与空白注释不影响摘要。
func ConfigDigestM6(cfg *Config) string {
	if cfg == nil {
		return HashEntries(nil)
	}
	entries := map[string][]byte{
		"schema":    []byte(fmt.Sprintf("%d", cfg.Schema)),
		"workspace": []byte(cfg.Workspace.Name),
		"w.extends": []byte(strings.Join(cfg.Workspace.Extends, "\n")),
		"policy":    []byte(strings.Join(cfg.Policy.Directories, "\n")),
	}
	ruleIDs := make([]string, 0, len(cfg.Rules))
	for k := range cfg.Rules {
		ruleIDs = append(ruleIDs, k)
	}
	sort.Strings(ruleIDs)
	for _, k := range ruleIDs {
		entries["rule/"+k] = []byte(cfg.Rules[k])
	}
	projects := append([]ProjectConfig{}, cfg.Projects...)
	sort.SliceStable(projects, func(i, j int) bool { return projects[i].Name < projects[j].Name })
	for _, p := range projects {
		prefix := "project/" + p.Name + "/"
		entries[prefix+"root"] = []byte(p.Root)
		entries[prefix+"kind"] = []byte(p.Kind)
		entries[prefix+"extends"] = []byte(strings.Join(p.Extends, "\n"))
		inc := append([]string{}, p.Include...)
		sort.Strings(inc)
		exc := append([]string{}, p.Exclude...)
		sort.Strings(exc)
		entries[prefix+"include"] = []byte(strings.Join(inc, "\n"))
		entries[prefix+"exclude"] = []byte(strings.Join(exc, "\n"))
		toolNames := make([]string, 0, len(p.Toolchain))
		for name := range p.Toolchain {
			toolNames = append(toolNames, name)
		}
		sort.Strings(toolNames)
		for _, name := range toolNames {
			entries[prefix+"toolchain/"+name] = []byte(canonicalOrRawPolicy(p.Toolchain[name]))
		}
		rids := make([]string, 0, len(p.Rules))
		for k := range p.Rules {
			rids = append(rids, k)
		}
		sort.Strings(rids)
		for _, k := range rids {
			entries[prefix+"rule/"+k] = []byte(p.Rules[k])
		}
	}
	tcNames := make([]string, 0, len(cfg.Toolchains))
	for name := range cfg.Toolchains {
		tcNames = append(tcNames, name)
	}
	sort.Strings(tcNames)
	for _, name := range tcNames {
		tc := cfg.Toolchains[name]
		prefix := "toolchains/" + name + "/"
		entries[prefix+"provider"] = []byte(tc.Provider)
		entries[prefix+"channel"] = []byte(tc.Channel)
		entries[prefix+"target"] = []byte(tc.Target)
		entries[prefix+"path"] = []byte(filepath.ToSlash(tc.Path))
		entries[prefix+"rustup_home"] = []byte(tc.RustupHome)
		entries[prefix+"cargo_home"] = []byte(tc.CargoHome)
		entries[prefix+"allow_custom"] = []byte(fmt.Sprintf("%t", tc.AllowCustom))
	}
	return HashEntries(entries)
}

func canonicalOrRawPolicy(raw string) string {
	if p, err := compat.ParsePolicy(raw); err == nil {
		return p.Canonical()
	}
	return raw
}
