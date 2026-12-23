// 本文件完整解析 PlatformIO 工程：ini、default_envs、环境继承、board JSON、MCU、架构与工具链前缀。
package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// PIOBoard 表示 boards/<board>.json 的解析结果。
type PIOBoard struct {
	Name       string
	MCU        string
	Variant    string
	ExtraFlags string
	SourcePath string
}

// PIOEnv 表示合并继承后的 PlatformIO 环境配置。
type PIOEnv struct {
	Name             string
	Extends          []string
	Platform         string
	Board            string
	BoardJSON        string
	Framework        []string
	MCU              string
	Variant          string
	Architecture     string
	ToolchainPrefix  string
	BoardExtraFlags  []string
	BuildFlags       []string
	BuildUnflags     []string
	PlatformPackages []string
	MemoryType       string
	LibExtraDirs     []string
	BuildSrcFilter   []string
	Active           bool
}

// PIOInfo 表示一个 PlatformIO 工程的完整声明式解析结果。
type PIOInfo struct {
	Root        string
	DefaultEnvs []string
	BoardsDirs  []string
	Conflicts   []string
	Envs        []PIOEnv
	Primary     *PIOEnv
	Warnings    []string
}

type iniSection struct {
	Name  string
	Keys  map[string]string
	Order []string
}

// ParsePlatformIO 解析 platformio.ini、环境继承与 board JSON；不执行任何外部程序。
func ParsePlatformIO(root string) (*PIOInfo, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(rootAbs, "platformio.ini"))
	if err != nil {
		return nil, fmt.Errorf("读取 platformio.ini 失败: %w", err)
	}
	sections, order := parseINI(string(data))
	info := &PIOInfo{Root: rootAbs}
	if pioSec, ok := sections["platformio"]; ok {
		info.DefaultEnvs = splitList(pioSec.Keys["default_envs"])
		// 自定义 boards_dir：仅允许项目内安全相对目录。
		for _, bd := range splitCommaList([]string{pioSec.Keys["boards_dir"]}) {
			clean := strings.TrimSpace(bd)
			if clean == "" {
				continue
			}
			clean = filepath.ToSlash(clean)
			if strings.Contains(clean, "\\") || strings.HasPrefix(clean, "/") || strings.Contains(clean, ":") {
				info.Warnings = append(info.Warnings, "忽略非法 boards_dir: "+bd)
				continue
			}
			bad := false
			for _, seg := range strings.Split(clean, "/") {
				if seg == "" || seg == "." || seg == ".." {
					bad = true
				}
			}
			if bad {
				info.Warnings = append(info.Warnings, "忽略越界 boards_dir: "+bd)
				continue
			}
			abs := filepath.Join(rootAbs, filepath.FromSlash(clean))
			if !withinRootAbs(rootAbs, abs) {
				info.Warnings = append(info.Warnings, "忽略越界 boards_dir: "+bd)
				continue
			}
			if real, rerr := filepath.EvalSymlinks(abs); rerr == nil && !withinRootAbs(rootAbs, real) {
				info.Warnings = append(info.Warnings, "忽略链接越界的 boards_dir: "+bd)
				continue
			}
			info.BoardsDirs = append(info.BoardsDirs, abs)
		}
	}
	global := sections["env"]
	usedAsBase := map[string]bool{}
	envNames := []string{}
	for _, name := range order {
		if !strings.HasPrefix(name, "env:") {
			continue
		}
		n := strings.TrimPrefix(name, "env:")
		envNames = append(envNames, n)
	}
	// 解析继承链。
	var resolve func(name string, stack []string) (map[string]string, map[string][]string, error)
	resolve = func(name string, stack []string) (map[string]string, map[string][]string, error) {
		for _, s := range stack {
			if s == name {
				return nil, nil, fmt.Errorf("PlatformIO 环境继承环: %s", strings.Join(append(stack, name), " -> "))
			}
		}
		raw, ok := sections["env:"+name]
		if !ok {
			if alt, ok2 := sections[name]; ok2 {
				raw = alt
			} else {
				return nil, nil, fmt.Errorf("PlatformIO 环境 %q 引用了不存在的 extends 目标", name)
			}
		}
		keys := map[string]string{}
		lists := map[string][]string{}
		for _, k := range raw.Order {
			keys[k] = raw.Keys[k]
		}
		for _, parent := range splitList(keys["extends"]) {
			pn := strings.TrimPrefix(parent, "env:")
			if pn == "" {
				continue
			}
			usedAsBase[pn] = true
			pk, pl, perr := resolve(pn, append(stack, name))
			if perr != nil {
				return nil, nil, perr
			}
			for k, v := range pk {
				if k == "extends" {
					continue
				}
				keys[k] = v
			}
			for k, v := range pl {
				lists[k] = append(lists[k], v...)
			}
		}
		// 子配置覆盖标量；列表字段拼接父后子。
		for _, k := range raw.Order {
			switch k {
			case "build_flags", "build_unflags", "platform_packages", "lib_extra_dirs", "build_src_filter":
				if v := raw.Keys[k]; v != "" {
					lists[k] = append(lists[k], v)
				}
			}
		}
		return keys, lists, nil
	}
	for _, name := range envNames {
		merged, lists, rerr := resolve(name, nil)
		if rerr != nil {
			return nil, rerr
		}
		if global != nil {
			// [env] 全局段位于继承链之上，作为缺省值。
			for k, v := range global.Keys {
				if _, exists := merged[k]; !exists {
					merged[k] = v
				}
			}
			for _, k := range []string{"build_flags", "build_unflags", "platform_packages", "lib_extra_dirs", "build_src_filter"} {
				if v := global.Keys[k]; v != "" {
					lists[k] = append([]string{v}, lists[k]...)
				}
			}
		}
		// 展开 ${env.key} / ${section.key} / ${this.key} 变量引用；循环或未解析单列。
		expandedMerged := map[string]string{}
		for k, v := range merged {
			expandedMerged[k] = expandPIOValue(v, name, merged, sections, global, 0, map[string]bool{}, &info.Warnings)
		}
		merged = expandedMerged
		expandedLists := map[string][]string{}
		for k, vals := range lists {
			for _, v := range vals {
				exp := expandPIOValue(v, name, merged, sections, global, 0, map[string]bool{}, &info.Warnings)
				switch k {
				case "build_flags", "build_unflags":
					// 列表变量（如 ${common.build_flags}）展开后按空白拆分为多个标志。
					expandedLists[k] = append(expandedLists[k], splitListTokens([]string{exp})...)
				case "platform_packages":
					expandedLists[k] = append(expandedLists[k], splitCommaList([]string{exp})...)
				case "lib_extra_dirs", "build_src_filter":
					expandedLists[k] = append(expandedLists[k], splitListTokens([]string{exp})...)
				default:
					expandedLists[k] = append(expandedLists[k], exp)
				}
			}
		}
		lists = expandedLists
		env := PIOEnv{Name: name, Active: true}
		env.Extends = splitList(merged["extends"])
		env.Platform = strings.TrimSpace(merged["platform"])
		env.Board = strings.TrimSpace(merged["board"])
		env.Framework = splitList(merged["framework"])
		env.BuildFlags = splitListTokens(lists["build_flags"])
		env.BuildUnflags = splitListTokens(lists["build_unflags"])
		env.PlatformPackages = splitCommaList(lists["platform_packages"])
		env.MemoryType = strings.TrimSpace(merged["board_build.arduino.memory_type"])
		env.LibExtraDirs = splitListTokens(lists["lib_extra_dirs"])
		env.BuildSrcFilter = splitListTokens(lists["build_src_filter"])
		board, berr := resolvePIOBoard(rootAbs, env.Board, info.BoardsDirs)
		if berr != nil {
			info.Warnings = append(info.Warnings, fmt.Sprintf("环境 %s: %v", name, berr))
		}
		if board != nil {
			env.BoardJSON = board.SourcePath
			env.BoardExtraFlags = shellSplit(board.ExtraFlags)
			overrideMCU := strings.TrimSpace(merged["board_build.mcu"])
			env.MCU = overrideMCU
			if env.MCU == "" {
				env.MCU = board.MCU
			} else if board.MCU != "" && !strings.EqualFold(overrideMCU, board.MCU) {
				msg := fmt.Sprintf("环境 %s 的 board_build.mcu=%s 与开发板 %s 的 build.mcu=%s 冲突，按显式覆盖处理", name, overrideMCU, env.Board, board.MCU)
				info.Conflicts = append(info.Conflicts, msg)
				info.Warnings = append(info.Warnings, msg)
			}
			env.Variant = strings.TrimSpace(merged["board_build.variant"])
			if env.Variant == "" {
				env.Variant = board.Variant
			}
		} else {
			env.MCU = strings.TrimSpace(merged["board_build.mcu"])
			env.Variant = strings.TrimSpace(merged["board_build.variant"])
		}
		if override := strings.TrimSpace(merged["board_build.extra_flags"]); override != "" {
			env.BoardExtraFlags = append(env.BoardExtraFlags, shellSplit(override)...)
		}
		env.Architecture, env.ToolchainPrefix, _ = MCUTarget(env.MCU)
		env.Active = false
		info.Envs = append(info.Envs, env)
	}
	if len(info.DefaultEnvs) > 0 {
		for i := range info.Envs {
			for _, d := range info.DefaultEnvs {
				if info.Envs[i].Name == d {
					info.Envs[i].Active = true
					break
				}
			}
		}
	} else {
		for i := range info.Envs {
			if usedAsBase[info.Envs[i].Name] && info.Envs[i].Board == "" && info.Envs[i].MCU == "" {
				info.Envs[i].Active = false
			}
		}
	}
	for i := range info.Envs {
		if info.Envs[i].Active {
			envCopy := info.Envs[i]
			info.Primary = &envCopy
			break
		}
	}
	if info.Primary == nil && len(info.Envs) > 0 {
		envCopy := info.Envs[0]
		info.Primary = &envCopy
	}
	return info, nil
}

// expandPIOValue 递归展开 PlatformIO 变量引用，检测循环与未解析引用。
func expandPIOValue(s, envName string, merged map[string]string, sections map[string]*iniSection, global *iniSection, depth int, visited map[string]bool, warnings *[]string) string {
	if !strings.Contains(s, "${") {
		return s
	}
	if depth > 8 {
		*warnings = append(*warnings, "PlatformIO 变量引用循环: "+s)
		return s
	}
	var out strings.Builder
	rest := s
	for {
		idx := strings.Index(rest, "${")
		if idx < 0 {
			out.WriteString(rest)
			break
		}
		out.WriteString(rest[:idx])
		end := strings.Index(rest[idx:], "}")
		if end < 0 {
			out.WriteString(rest[idx:])
			break
		}
		ref := rest[idx+2 : idx+end]
		rest = rest[idx+end+1:]
		if visited[ref] {
			*warnings = append(*warnings, "PlatformIO 变量引用循环: "+ref)
			out.WriteString("${" + ref + "}")
			continue
		}
		val, ok := resolvePIOVar(ref, envName, merged, sections, global)
		if !ok {
			*warnings = append(*warnings, "PlatformIO 变量引用无法解析: "+ref)
			out.WriteString("${" + ref + "}")
			continue
		}
		visited[ref] = true
		out.WriteString(expandPIOValue(val, envName, merged, sections, global, depth+1, visited, warnings))
		delete(visited, ref)
	}
	return out.String()
}

// resolvePIOVar 解析 env./this./platformio./自定义段引用。
func resolvePIOVar(ref, envName string, merged map[string]string, sections map[string]*iniSection, global *iniSection) (string, bool) {
	ref = strings.TrimSpace(ref)
	dot := strings.Index(ref, ".")
	if dot <= 0 || dot == len(ref)-1 {
		return "", false
	}
	section, key := ref[:dot], ref[dot+1:]
	switch section {
	case "this":
		if v, ok := merged[key]; ok {
			return v, true
		}
		if sec, ok := sections["env:"+envName]; ok {
			if v, ok := sec.Keys[key]; ok {
				return v, true
			}
		}
		return "", false
	case "env":
		if v, ok := merged[key]; ok {
			return v, true
		}
		if global != nil {
			if v, ok := global.Keys[key]; ok {
				return v, true
			}
		}
		return "", false
	default:
		if sec, ok := sections[section]; ok {
			if v, ok := sec.Keys[key]; ok {
				return v, true
			}
		}
		if global != nil {
			if v, ok := global.Keys[section+"."+key]; ok {
				return v, true
			}
		}
		if sec, ok := sections["env:"+envName]; ok {
			if v, ok := sec.Keys[key]; ok && section == envName {
				return v, true
			}
		}
		return "", false
	}
}

// parseINI 解析 PlatformIO INI，支持多行缩进值与注释。
func parseINI(content string) (map[string]*iniSection, []string) {
	sections := map[string]*iniSection{}
	var order []string
	var cur *iniSection
	curKey := ""
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	for _, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, ";") || strings.HasPrefix(trim, "#") {
			continue
		}
		if strings.HasPrefix(trim, "[") && strings.HasSuffix(trim, "]") && !strings.Contains(trim, "=") {
			name := strings.TrimSpace(trim[1 : len(trim)-1])
			sec, ok := sections[name]
			if !ok {
				sec = &iniSection{Name: name, Keys: map[string]string{}}
				sections[name] = sec
				order = append(order, name)
			}
			cur = sec
			curKey = ""
			continue
		}
		if cur == nil {
			continue
		}
		indented := strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")
		if idx := strings.Index(trim, "="); idx > 0 && !indented {
			key := strings.TrimSpace(trim[:idx])
			val := strings.TrimSpace(trim[idx+1:])
			val = stripInlineComment(val)
			if _, exists := cur.Keys[key]; !exists {
				cur.Order = append(cur.Order, key)
			}
			cur.Keys[key] = val
			curKey = key
			continue
		}
		if indented && curKey != "" {
			cur.Keys[curKey] = strings.TrimSpace(cur.Keys[curKey] + " " + stripInlineComment(trim))
		}
	}
	return sections, order
}

func stripInlineComment(s string) string {
	inQuote := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote != 0 {
			if c == inQuote {
				inQuote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			inQuote = c
			continue
		}
		if (c == ';' || c == '#') && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t') {
			return strings.TrimSpace(s[:i])
		}
	}
	return strings.TrimSpace(s)
}

// splitList 拆分逗号/空白分隔的标量列表。
func splitList(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	var out []string
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		p := strings.TrimSpace(part)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// splitCommaList 拆分逗号列表（保留含空格的 link: 路径），无逗号时按空白拆分。
func splitCommaList(values []string) []string {
	var out []string
	for _, raw := range values {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		var parts []string
		if strings.Contains(raw, ",") {
			parts = strings.Split(raw, ",")
		} else {
			parts = []string{raw}
		}
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

// splitListTokens 将若干值行合并后做 shell 风格分词。
func splitListTokens(values []string) []string {
	var out []string
	for _, v := range values {
		out = append(out, shellSplit(v)...)
	}
	return out
}

// shellSplit 进行受限引号分词，不执行任何 shell 展开。
func shellSplit(s string) []string {
	var out []string
	var sb strings.Builder
	inQuote := byte(0)
	flush := func() {
		if sb.Len() > 0 {
			out = append(out, sb.String())
			sb.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote != 0 {
			if c == inQuote {
				inQuote = 0
				continue
			}
			if c == '\\' && inQuote == '"' && i+1 < len(s) {
				i++
				sb.WriteByte(s[i])
				continue
			}
			sb.WriteByte(c)
			continue
		}
		switch c {
		case '"', '\'':
			inQuote = c
		case ' ', '\t':
			flush()
		default:
			sb.WriteByte(c)
		}
	}
	flush()
	return out
}

// resolvePIOBoard 依优先级查找 boards/<board>.json：项目 boards/、核心平台、包目录。
func resolvePIOBoard(root, board string, boardsDirs []string) (*PIOBoard, error) {
	board = strings.TrimSpace(board)
	if board == "" {
		return nil, fmt.Errorf("缺少 board 声明")
	}
	if strings.ContainsAny(board, "/\\:") || strings.Contains(board, "..") {
		return nil, fmt.Errorf("board 名称非法: %q", board)
	}
	var candidates []string
	for _, bd := range boardsDirs {
		candidates = append(candidates, filepath.Join(bd, board+".json"))
	}
	candidates = append(candidates, filepath.Join(root, "boards", board+".json"))
	for _, core := range platformIOCoreDirs() {
		platPattern := filepath.Join(core, "platforms")
		if entries, err := os.ReadDir(platPattern); err == nil {
			for _, e := range entries {
				if e.IsDir() {
					candidates = append(candidates, filepath.Join(platPattern, e.Name(), "boards", board+".json"))
				}
			}
		}
		pkgPattern := filepath.Join(core, "packages")
		if entries, err := os.ReadDir(pkgPattern); err == nil {
			for _, e := range entries {
				if e.IsDir() {
					candidates = append(candidates, filepath.Join(pkgPattern, e.Name(), "boards", board+".json"))
				}
			}
		}
	}
	for _, pkg := range platformIOPackageRoots() {
		candidates = append(candidates, filepath.Join(pkg, "boards", board+".json"))
		if entries, err := os.ReadDir(pkg); err == nil {
			for _, e := range entries {
				if e.IsDir() {
					candidates = append(candidates, filepath.Join(pkg, e.Name(), "boards", board+".json"))
				}
			}
		}
	}
	for _, cand := range candidates {
		st, err := os.Stat(cand)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		data, rerr := os.ReadFile(cand)
		if rerr != nil {
			continue
		}
		var raw struct {
			Name  string `json:"name"`
			Build struct {
				MCU        string          `json:"mcu"`
				Variant    string          `json:"variant"`
				ExtraFlags json.RawMessage `json:"extra_flags"`
			} `json:"build"`
		}
		if jerr := json.Unmarshal(data, &raw); jerr != nil {
			return nil, fmt.Errorf("board 定义 %s 解析失败: %v", filepath.Base(cand), jerr)
		}
		b := &PIOBoard{Name: raw.Name, MCU: strings.TrimSpace(raw.Build.MCU), Variant: strings.TrimSpace(raw.Build.Variant), SourcePath: cand}
		if b.Name == "" {
			b.Name = board
		}
		extra := strings.TrimSpace(string(raw.Build.ExtraFlags))
		if strings.HasPrefix(extra, "[") {
			var list []string
			if json.Unmarshal(raw.Build.ExtraFlags, &list) == nil {
				b.ExtraFlags = strings.Join(list, " ")
			}
		} else if extra != "" && extra != "null" {
			var s string
			if json.Unmarshal(raw.Build.ExtraFlags, &s) == nil {
				b.ExtraFlags = s
			}
		}
		return b, nil
	}
	return nil, fmt.Errorf("未找到 board 定义 %s.json", board)
}

// platformIOPackageRoots 返回 PlatformIO 包目录优先级列表。
func platformIOPackageRoots() []string {
	var roots []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return
		}
		abs = filepath.Clean(abs)
		for _, existing := range roots {
			if samePathFold(existing, abs) {
				return
			}
		}
		roots = append(roots, abs)
	}
	if v := os.Getenv("PLATFORMIO_PACKAGES_DIR"); v != "" {
		add(v)
	}
	if v := os.Getenv("PLATFORMIO_CORE_DIR"); v != "" {
		add(filepath.Join(v, "packages"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		add(filepath.Join(home, ".platformio", "packages"))
	}
	return roots
}

// platformIOCoreDirs 返回 PlatformIO 核心目录候选。
func platformIOCoreDirs() []string {
	var dirs []string
	add := func(p string) {
		if p == "" {
			return
		}
		abs, _ := filepath.Abs(p)
		abs = filepath.Clean(abs)
		for _, existing := range dirs {
			if samePathFold(existing, abs) {
				return
			}
		}
		dirs = append(dirs, abs)
	}
	if v := os.Getenv("PLATFORMIO_CORE_DIR"); v != "" {
		add(v)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		add(filepath.Join(home, ".platformio"))
	}
	return dirs
}

// MCUTarget 将 MCU 映射为架构显示名与工具链前缀（常见 ESP32 系列初始适配）。
func MCUTarget(mcu string) (architecture, prefix string, ok bool) {
	n := strings.ToLower(strings.TrimSpace(mcu))
	n = strings.NewReplacer("-", "", "_", "", " ", "").Replace(n)
	switch {
	case n == "":
		return "", "", false
	case strings.HasPrefix(n, "esp32s3"):
		return "Xtensa", "xtensa-esp32s3-elf", true
	case strings.HasPrefix(n, "esp32s2"):
		return "Xtensa", "xtensa-esp32s2-elf", true
	case strings.HasPrefix(n, "esp32c3"), strings.HasPrefix(n, "esp32c6"), strings.HasPrefix(n, "esp32h2"):
		return "RISC-V", "riscv32-esp-elf", true
	case strings.HasPrefix(n, "esp32p4"):
		return "RISC-V", "riscv32-esp-elf", true
	case strings.HasPrefix(n, "esp32"):
		return "Xtensa", "xtensa-esp32-elf", true
	case strings.HasPrefix(n, "stm32"), strings.HasPrefix(n, "rp2040"):
		return "ARM", "arm-none-eabi", true
	case strings.HasPrefix(n, "atmega"), strings.HasPrefix(n, "attiny"):
		return "AVR", "avr", true
	default:
		return "", "", false
	}
}

// MCUDisplayName 返回 MCU 的展示名称。
func MCUDisplayName(mcu string) string {
	n := strings.ToLower(strings.TrimSpace(mcu))
	switch {
	case strings.HasPrefix(n, "esp32s3"):
		return "ESP32-S3"
	case strings.HasPrefix(n, "esp32s2"):
		return "ESP32-S2"
	case strings.HasPrefix(n, "esp32c3"):
		return "ESP32-C3"
	case strings.HasPrefix(n, "esp32c6"):
		return "ESP32-C6"
	case strings.HasPrefix(n, "esp32h2"):
		return "ESP32-H2"
	case strings.HasPrefix(n, "esp32p4"):
		return "ESP32-P4"
	case strings.HasPrefix(n, "esp32"):
		return "ESP32"
	default:
		return strings.ToUpper(mcu)
	}
}

// PIOCompileContext 表示 PlatformIO 编译参数与框架头文件解析结果。
type PIOCompileContext struct {
	Args             []string
	IncludeDirs      []string
	Defines          []string
	MissingFramework string
	RejectedFlags    []string
}

// BuildPIOCompileContext 构造包含框架头文件、宏定义与目标参数的受限编译参数。
func BuildPIOCompileContext(root string, info *PIOInfo, env *PIOEnv) PIOCompileContext {
	var ctx PIOCompileContext
	if info == nil || env == nil {
		ctx.MissingFramework = "PlatformIO 环境未解析"
		return ctx
	}
	rootAbs, _ := filepath.Abs(root)
	pkgRoots := platformIOPackageRoots()
	allowedRoots := append([]string{}, pkgRoots...)
	for _, core := range platformIOCoreDirs() {
		allowedRoots = append(allowedRoots, core)
	}
	allowedRoots = append(allowedRoots, rootAbs)
	// 项目 platform_packages 中的 link: 路径。
	var linkDirs []string
	for _, pp := range env.PlatformPackages {
		if strings.HasPrefix(pp, "link:") {
			rel := strings.TrimSpace(strings.TrimPrefix(pp, "link:"))
			if rel == "" || filepath.IsAbs(rel) {
				ctx.RejectedFlags = append(ctx.RejectedFlags, "platform_packages link 路径非法: "+pp)
				continue
			}
			abs := filepath.Join(rootAbs, filepath.FromSlash(rel))
			if !withinRootAbs(rootAbs, abs) {
				ctx.RejectedFlags = append(ctx.RejectedFlags, "platform_packages link 路径越界: "+pp)
				continue
			}
			linkDirs = append(linkDirs, abs)
		}
	}
	pkgRoots = append(linkDirs, pkgRoots...)
	allowedRoots = append(allowedRoots, linkDirs...)
	// 项目 include/src。
	for _, rel := range []string{"include", "src"} {
		dir := filepath.Join(rootAbs, rel)
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			ctx.IncludeDirs = appendUnique(ctx.IncludeDirs, dir)
		}
	}
	// 项目组件/库目录：PlatformIO lib_extra_dirs（如 components）与常见 components/lib 布局。
	extraBases := make([]string, 0, len(env.LibExtraDirs)+3)
	for _, raw := range env.LibExtraDirs {
		clean := strings.TrimSpace(raw)
		if clean == "" || strings.HasPrefix(clean, "${") {
			continue
		}
		abs := clean
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(rootAbs, filepath.FromSlash(clean))
		}
		abs = filepath.Clean(abs)
		if withinRootAbs(rootAbs, abs) && isDir(abs) {
			extraBases = appendUnique(extraBases, abs)
			allowedRoots = append(allowedRoots, abs)
		}
	}
	for _, rel := range []string{"components", "lib", "libs"} {
		abs := filepath.Join(rootAbs, rel)
		if isDir(abs) {
			extraBases = appendUnique(extraBases, abs)
		}
	}
	for _, base := range extraBases {
		entries, rerr := os.ReadDir(base)
		if rerr != nil {
			if isDir(base) {
				ctx.IncludeDirs = appendUnique(ctx.IncludeDirs, base)
			}
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			comp := filepath.Join(base, e.Name())
			if dirContainsHeader(comp) {
				ctx.IncludeDirs = appendUnique(ctx.IncludeDirs, comp)
			}
			for _, sub := range []string{"include", "src"} {
				if d := filepath.Join(comp, sub); isDir(d) {
					ctx.IncludeDirs = appendUnique(ctx.IncludeDirs, d)
				}
			}
		}
	}
	// .pio/libdeps/<env>/<lib> 依赖库 include/src。
	if libdeps, lerr := os.ReadDir(filepath.Join(rootAbs, ".pio", "libdeps")); lerr == nil {
		for _, envDir := range libdeps {
			if !envDir.IsDir() {
				continue
			}
			envPath := filepath.Join(rootAbs, ".pio", "libdeps", envDir.Name())
			libs, rerr := os.ReadDir(envPath)
			if rerr != nil {
				continue
			}
			for _, lib := range libs {
				if !lib.IsDir() {
					continue
				}
				libPath := filepath.Join(envPath, lib.Name())
				for _, sub := range []string{"include", "src", ""} {
					d := libPath
					if sub != "" {
						d = filepath.Join(libPath, sub)
					}
					if isDir(d) {
						ctx.IncludeDirs = appendUnique(ctx.IncludeDirs, d)
					}
				}
			}
		}
	}
	// 框架头文件与宏。
	fwDirs, missing := resolveFrameworkDirs(pkgRoots, env)
	if missing != "" {
		ctx.MissingFramework = missing
	}
	for _, dir := range fwDirs {
		ctx.IncludeDirs = appendUnique(ctx.IncludeDirs, dir)
	}
	// 只按项目实际 include 闭包补充 SDK 组件头目录，避免 Windows 命令行超长。
	addNeededSDKIncludeDirs(rootAbs, &ctx, env)
	lowerFW := map[string]bool{}
	for _, f := range env.Framework {
		lowerFW[strings.ToLower(strings.TrimSpace(f))] = true
	}
	if lowerFW["arduino"] {
		ctx.Defines = append(ctx.Defines, "-DARDUINO=10812")
	}
	if lowerFW["espidf"] {
		ctx.Defines = append(ctx.Defines, "-DESP_PLATFORM")
	}
	if lowerFW["espidf"] {
		norm := strings.ToUpper(strings.NewReplacer("-", "", "_", "").Replace(env.MCU))
		if norm != "" {
			ctx.Defines = append(ctx.Defines, "-DCONFIG_IDF_TARGET_"+norm)
		}
	}
	if lowerFW["arduino"] && isESP32MCU(env.MCU) {
		ctx.Defines = appendDefinesUnique(ctx.Defines, arduinoESP32FrameworkDefines(env, arduinoIDFVersionFromDirs(fwDirs))...)
	}
	if len(env.Framework) > 0 {
		ctx.Defines = append(ctx.Defines, "-DPLATFORMIO=60100")
	}
	// 合并 build_flags 与 board extra_flags，应用 build_unflags。
	rawFlags := append([]string{}, env.BuildFlags...)
	rawFlags = append(rawFlags, env.BoardExtraFlags...)
	var flags []string
	for _, tok := range rawFlags {
		if containsStringExact(env.BuildUnflags, tok) {
			continue
		}
		flags = append(flags, tok)
	}
	// 受限解析标志。
	for i := 0; i < len(flags); i++ {
		tok := flags[i]
		if tok == "" {
			continue
		}
		switch {
		case tok == "-I" || tok == "-isystem":
			if i+1 >= len(flags) {
				ctx.RejectedFlags = append(ctx.RejectedFlags, tok+" 缺少路径")
				continue
			}
			i++
			if dir, ok := resolveAllowedInclude(rootAbs, allowedRoots, flags[i]); ok {
				ctx.IncludeDirs = appendUnique(ctx.IncludeDirs, dir)
			} else {
				ctx.RejectedFlags = append(ctx.RejectedFlags, "包含路径越界: "+flags[i])
			}
		case strings.HasPrefix(tok, "-I") && len(tok) > 2:
			if dir, ok := resolveAllowedInclude(rootAbs, allowedRoots, tok[2:]); ok {
				ctx.IncludeDirs = appendUnique(ctx.IncludeDirs, dir)
			} else {
				ctx.RejectedFlags = append(ctx.RejectedFlags, "包含路径越界: "+tok)
			}
		case strings.HasPrefix(tok, "-isystem") && len(tok) > len("-isystem"):
			val := strings.TrimPrefix(strings.TrimPrefix(tok, "-isystem"), "=")
			if dir, ok := resolveAllowedInclude(rootAbs, allowedRoots, val); ok {
				ctx.IncludeDirs = appendUnique(ctx.IncludeDirs, dir)
			} else {
				ctx.RejectedFlags = append(ctx.RejectedFlags, "包含路径越界: "+tok)
			}
		case strings.HasPrefix(tok, "-D") || strings.HasPrefix(tok, "-U"):
			if len(tok) > 2 && !strings.ContainsAny(tok, "\x00") {
				ctx.Defines = appendUnique(ctx.Defines, tok)
			}
		case strings.HasPrefix(tok, "-std="), strings.HasPrefix(tok, "-m"), strings.HasPrefix(tok, "-W"), strings.HasPrefix(tok, "-f"):
			if isDangerousPIOFlag(tok) {
				ctx.RejectedFlags = append(ctx.RejectedFlags, "拒绝危险编译参数: "+tok)
				continue
			}
			ctx.Args = appendUnique(ctx.Args, tok)
		case strings.HasPrefix(tok, "-O"):
			// 语法检查忽略优化等级。
		default:
			ctx.RejectedFlags = append(ctx.RejectedFlags, "忽略未知编译参数: "+tok)
		}
	}
	for _, inc := range ctx.IncludeDirs {
		ctx.Args = append(ctx.Args, "-I"+inc)
	}
	for _, def := range ctx.Defines {
		if strings.HasPrefix(def, "-D") || strings.HasPrefix(def, "-U") {
			ctx.Args = append(ctx.Args, def)
		}
	}
	return ctx
}

// isESP32MCU 判断目标是否属于 ESP32 系列。
func isESP32MCU(mcu string) bool {
	norm := strings.ToLower(strings.TrimSpace(mcu))
	norm = strings.NewReplacer("-", "", "_", "", " ", "").Replace(norm)
	return strings.HasPrefix(norm, "esp32")
}

// appendDefinesUnique 按完整参数去重追加宏定义，保持框架与项目的既有顺序。
func appendDefinesUnique(defines []string, values ...string) []string {
	for _, value := range values {
		if value == "" || containsStringExact(defines, value) {
			continue
		}
		defines = append(defines, value)
	}
	return defines
}

// arduinoESP32FrameworkDefines 还原 Arduino-ESP32 框架的全局宏，不执行项目脚本。
func arduinoESP32FrameworkDefines(env *PIOEnv, idfVersion string) []string {
	defines := []string{
		"-DHAVE_CONFIG_H",
		`-DMBEDTLS_CONFIG_FILE="mbedtls/esp_config.h"`,
		"-DUNITY_INCLUDE_CONFIG_H",
		"-DWITH_POSIX",
		"-D_GNU_SOURCE",
		"-D_POSIX_READER_WRITER_LOCKS",
	}
	if idfVersion != "" {
		defines = append(defines, `-DIDF_VER="`+sanitizeMacroString(idfVersion)+`"`)
	}
	defines = append(defines,
		"-DESP_PLATFORM",
		"-DESP32",
		"-DARDUINO_ARCH_ESP32",
	)
	if env != nil {
		if variant := sanitizeMacroString(env.Variant); variant != "" {
			defines = append(defines, `-DARDUINO_VARIANT="`+variant+`"`)
		}
	}
	return defines
}

func sanitizeMacroString(value string) string {
	value = strings.TrimSpace(value)
	value = strings.ReplaceAll(value, `\`, "")
	value = strings.ReplaceAll(value, `"`, "")
	return value
}

// arduinoIDFVersionFromDirs 从框架 SDK 路径定位 versions.txt，读取实际 IDF 版本。
func arduinoIDFVersionFromDirs(fwDirs []string) string {
	for _, dir := range fwDirs {
		sl := filepath.ToSlash(dir)
		idx := strings.Index(sl, "/tools/sdk/")
		if idx < 0 {
			continue
		}
		root := filepath.FromSlash(sl[:idx])
		if version := frameworkIDFVersion(root); version != "" {
			return version
		}
	}
	return ""
}

func frameworkIDFVersion(pkg string) string {
	data, err := os.ReadFile(filepath.Join(pkg, "tools", "sdk", "versions.txt"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "esp-idf:") {
			continue
		}
		fields := strings.Fields(strings.TrimSpace(strings.TrimPrefix(line, "esp-idf:")))
		if len(fields) > 0 {
			return fields[0]
		}
	}
	return ""
}

func isDangerousPIOFlag(tok string) bool {
	lower := strings.ToLower(tok)
	for _, bad := range []string{"@", "-fplugin", "-specs", "-wrapper", "-save-temps", "-fdump", "-fprofile", "-ftest-coverage", "-coverage", "-mllvm"} {
		if strings.HasPrefix(lower, bad) {
			return true
		}
	}
	return false
}

func resolveAllowedInclude(root string, allowed []string, val string) (string, bool) {
	val = strings.TrimSpace(strings.Trim(val, `"'`))
	if val == "" || strings.HasPrefix(val, "-") {
		return "", false
	}
	p := val
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, filepath.FromSlash(p))
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", false
	}
	for _, a := range allowed {
		if withinRootAbs(a, abs) {
			if st, serr := os.Stat(abs); serr == nil && st.IsDir() {
				return filepath.Clean(abs), true
			}
			return "", false
		}
	}
	return "", false
}

// resolveFrameworkDirs 在包目录中定位 Arduino/ESP-IDF 框架头文件目录。
func resolveFrameworkDirs(pkgRoots []string, env *PIOEnv) ([]string, string) {
	var dirs []string
	for _, fw := range env.Framework {
		name := strings.ToLower(strings.TrimSpace(fw))
		switch name {
		case "arduino":
			pkg := findPackageDir(pkgRoots, func(base string) bool {
				return strings.HasPrefix(base, "framework-arduinoespressif32") || strings.HasPrefix(base, "framework-arduino")
			})
			if pkg == "" {
				return nil, "缺少 framework-arduino 包（无法获取 Arduino 头文件目录）"
			}
			for _, inc := range arduinoIncludeDirs(pkg, env) {
				dirs = appendUnique(dirs, inc)
			}
		case "espidf":
			pkg := findPackageDir(pkgRoots, func(base string) bool {
				return strings.HasPrefix(base, "framework-espidf")
			})
			if pkg == "" {
				return nil, "缺少 framework-espidf 包（无法获取 ESP-IDF 头文件目录）"
			}
			comps := filepath.Join(pkg, "components")
			if entries, err := os.ReadDir(comps); err == nil {
				for _, e := range entries {
					if !e.IsDir() {
						continue
					}
					base := filepath.Join(comps, e.Name())
					if inc := filepath.Join(base, "include"); isDir(inc) {
						dirs = appendUnique(dirs, inc)
					}
					// 常见组件二级 include（如 components/esp_common/include）。
					if subs, err2 := os.ReadDir(base); err2 == nil {
						for _, sub := range subs {
							if sub.IsDir() && sub.Name() != "include" {
								if inc := filepath.Join(base, sub.Name(), "include"); isDir(inc) {
									dirs = appendUnique(dirs, inc)
								}
							}
						}
					}
				}
			}
			for _, cand := range []string{
				filepath.Join(pkg, "components", "include"),
				filepath.Join(pkg, "tools", "sdk", env.MCU, "include"),
			} {
				if isDir(cand) {
					dirs = appendUnique(dirs, cand)
				}
			}
		default:
			// 其他框架：按 framework-<name> 包提供 include 目录。
			if name == "" {
				continue
			}
			pkg := findPackageDir(pkgRoots, func(base string) bool {
				return base == "framework-"+name || strings.HasPrefix(base, "framework-"+name+"-")
			})
			if pkg == "" {
				return nil, "缺少 framework-" + name + " 包（无法获取框架头文件目录）"
			}
			for _, cand := range []string{"include", "cores", "src"} {
				if d := filepath.Join(pkg, cand); isDir(d) {
					dirs = appendUnique(dirs, d)
				}
			}
		}
	}
	return dirs, ""
}

func arduinoIncludeDirs(pkg string, env *PIOEnv) []string {
	var sdkDirs, coreDirs, variantDirs, libraryDirs []string
	mcuNorm := strings.ToLower(strings.TrimSpace(env.MCU))
	mcuNorm = strings.NewReplacer("-", "", "_", "", " ", "").Replace(mcuNorm)
	// 与 PlatformIO 框架声明一致：SDK 头优先于 Arduino core/libraries，
	// 避免 WiFiClientSecure 等适配头遮蔽 ESP-IDF 的同名头。
	if mcuNorm != "" {
		if cand := filepath.Join(pkg, "tools", "sdk", mcuNorm, "include"); isDir(cand) {
			sdkDirs = appendUnique(sdkDirs, cand)
		}
	} else if cand := filepath.Join(pkg, "tools", "sdk", "esp32", "include"); isDir(cand) {
		sdkDirs = appendUnique(sdkDirs, cand)
	}
	if cand := filepath.Join(pkg, "tools", "sdk", "include"); isDir(cand) {
		sdkDirs = appendUnique(sdkDirs, cand)
	}
	for _, d := range collectArduinoSDKIncludeDirs(pkg, env) {
		sdkDirs = appendUnique(sdkDirs, d)
	}
	cores := filepath.Join(pkg, "cores")
	if isDir(filepath.Join(cores, "esp32")) {
		coreDirs = appendUnique(coreDirs, filepath.Join(cores, "esp32"))
	} else if entries, err := os.ReadDir(cores); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				coreDirs = appendUnique(coreDirs, filepath.Join(cores, e.Name()))
			}
		}
	}
	if env.Variant != "" {
		if d := filepath.Join(pkg, "variants", env.Variant); isDir(d) {
			variantDirs = appendUnique(variantDirs, d)
		}
	}
	if entries, err := os.ReadDir(filepath.Join(pkg, "libraries")); err == nil {
		count := 0
		for _, e := range entries {
			if !e.IsDir() || count >= 400 {
				continue
			}
			base := filepath.Join(pkg, "libraries", e.Name())
			if isDir(base) {
				libraryDirs = appendUnique(libraryDirs, base)
				count++
			}
			if src := filepath.Join(base, "src"); isDir(src) {
				libraryDirs = appendUnique(libraryDirs, src)
			}
		}
	}
	var dirs []string
	for _, group := range [][]string{sdkDirs, coreDirs, variantDirs, libraryDirs} {
		for _, d := range group {
			dirs = appendUnique(dirs, d)
		}
	}
	return dirs
}

// collectArduinoSDKIncludeDirs 收集 ESP32 Arduino SDK 组件头目录与 sdkconfig 头目录。
//
// PlatformIO 构建会生成大量 -I；这里只读框架包内实际存在的头文件目录，
// 覆盖 freertos/include、driver/include、json/cJSON 以及 memory_type 对应的 sdkconfig.h。
func collectArduinoSDKIncludeDirs(pkg string, env *PIOEnv) []string {
	mcu := strings.ToLower(strings.TrimSpace(env.MCU))
	mcu = strings.NewReplacer("-", "", "_", "", " ", "").Replace(mcu)
	if mcu == "" {
		return nil
	}
	sdk := filepath.Join(pkg, "tools", "sdk", mcu)
	if !isDir(sdk) {
		return nil
	}
	var dirs []string
	incRoot := filepath.Join(sdk, "include")
	if isDir(incRoot) {
		dirs = appendUnique(dirs, incRoot)
	}
	// 框架构建脚本固定提供 mbedTLS 端口与证书束头目录；
	// esp_config.h 通过宏展开被包含，include 闭包扫描看不到它。
	for _, rel := range []string{
		filepath.Join("mbedtls", "port", "include"),
		filepath.Join("mbedtls", "esp_crt_bundle", "include"),
	} {
		if d := filepath.Join(incRoot, rel); isDir(d) {
			dirs = appendUnique(dirs, d)
		}
	}
	mem := strings.ToLower(strings.TrimSpace(env.MemoryType))
	memSelected := false
	if mem != "" {
		cand := filepath.Join(sdk, mem, "include")
		if isDir(cand) {
			dirs = appendUnique(dirs, cand)
			memSelected = true
		}
	}
	entries, rerr := os.ReadDir(sdk)
	if rerr == nil && !memSelected {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if e.IsDir() {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		fallback := filepath.Join(sdk, "qio_qspi", "include")
		if isDir(fallback) {
			dirs = appendUnique(dirs, fallback)
		} else {
			for _, n := range names {
				cand := filepath.Join(sdk, n, "include")
				if isDir(cand) && fileExists(filepath.Join(cand, "sdkconfig.h")) {
					dirs = appendUnique(dirs, cand)
					break
				}
			}
		}
	}
	sort.Strings(dirs)
	return dirs
}

// isStandardCHeader 判断是否为应由工具链提供的标准 C 头文件名。
func isStandardCHeader(name string) bool {
	switch strings.ToLower(name) {
	case "assert.h", "complex.h", "ctype.h", "errno.h", "fenv.h", "float.h", "inttypes.h",
		"iso646.h", "limits.h", "locale.h", "math.h", "setjmp.h", "signal.h", "stdalign.h",
		"stdarg.h", "stdatomic.h", "stdbool.h", "stddef.h", "stdint.h", "stdio.h", "stdlib.h",
		"stdnoreturn.h", "string.h", "tgmath.h", "threads.h", "time.h", "uchar.h", "wchar.h",
		"wctype.h", "alloca.h", "unistd.h", "fcntl.h", "malloc.h", "memory.h", "sys/types.h":
		return true
	}
	return false
}

var cIncludeDirectiveRe = regexp.MustCompile(`(?m)^\s*#\s*include\s*[<"]([^>"]+)[>"]`)

var sdkIncludeDirCacheMu sync.Mutex
var sdkIncludeDirCache = map[string][]string{}

// addNeededSDKIncludeDirs 根据项目源码 include 闭包补充最少的 SDK 组件头目录。
// 结果按项目根+初始 include 集合缓存，避免每个翻译单元重复扫描 SDK。
func addNeededSDKIncludeDirs(rootAbs string, ctx *PIOCompileContext, env *PIOEnv) {
	key := sha256Hex(append([]string{rootAbs}, ctx.IncludeDirs...)...)
	sdkIncludeDirCacheMu.Lock()
	if extras, ok := sdkIncludeDirCache[key]; ok {
		sdkIncludeDirCacheMu.Unlock()
		ctx.IncludeDirs = insertSDKIncludeDirs(ctx.IncludeDirs, extras)
		return
	}
	sdkIncludeDirCacheMu.Unlock()
	initial := map[string]bool{}
	for _, d := range ctx.IncludeDirs {
		initial[filepath.Clean(d)] = true
	}
	dirs := append([]string{}, ctx.IncludeDirs...)
	addUnique := func(dir string) bool {
		clean := filepath.Clean(dir)
		for _, d := range dirs {
			if samePathFold(d, clean) {
				return false
			}
		}
		dirs = append(dirs, clean)
		return true
	}
	var sdkRoots []string
	mcuNorm := ""
	if env != nil {
		mcuNorm = strings.ToLower(strings.TrimSpace(env.MCU))
		mcuNorm = strings.NewReplacer("-", "", "_", "", " ", "").Replace(mcuNorm)
	}
	for _, d := range dirs {
		sl := filepath.ToSlash(d)
		if !strings.Contains(sl, "/tools/sdk/") || !strings.HasSuffix(sl, "/include") {
			continue
		}
		if mcuNorm != "" && !strings.Contains(sl, "/tools/sdk/"+mcuNorm+"/") {
			continue
		}
		sdkRoots = append(sdkRoots, d)
	}
	if len(sdkRoots) == 0 {
		return
	}
	byBase := map[string][]string{}
	for _, r := range sdkRoots {
		_ = filepath.WalkDir(r, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				rel, _ := filepath.Rel(r, p)
				if rel != "." && strings.Count(filepath.ToSlash(rel), "/") >= 6 {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.EqualFold(filepath.Ext(d.Name()), ".h") {
				key := strings.ToLower(d.Name())
				byBase[key] = append(byBase[key], p)
			}
			return nil
		})
	}
	skip := map[string]bool{".git": true, ".pio": true, ".tools": true, ".venv": true, ".yofut": true, "target": true, "node_modules": true, "build": true, "dist": true, ".ds-work": true, ".cache": true, "release": true, "deliverables": true, "python": true, "docs": true}
	var queue []string
	_ = filepath.WalkDir(rootAbs, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != rootAbs && skip[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		switch strings.ToLower(filepath.Ext(d.Name())) {
		case ".c", ".cc", ".cpp", ".cxx", ".h", ".hpp", ".hh":
			queue = append(queue, p)
		}
		return nil
	})
	visited := map[string]bool{}
	enqueued := map[string]bool{}
	for _, p := range queue {
		enqueued[p] = true
	}
	for head := 0; head < len(queue) && head < 8000; head++ {
		p := queue[head]
		if visited[p] {
			continue
		}
		visited[p] = true
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for _, m := range cIncludeDirectiveRe.FindAllStringSubmatch(string(data), -1) {
			target := strings.TrimSpace(filepath.ToSlash(m[1]))
			if target == "" || strings.HasPrefix(target, "/") || strings.Contains(target, "..") {
				continue
			}
			if !strings.Contains(target, "/") && isStandardCHeader(target) {
				continue
			}
			resolved := ""
			for _, inc := range dirs {
				cand := filepath.Join(inc, filepath.FromSlash(target))
				if st, serr := os.Stat(cand); serr == nil && !st.IsDir() {
					resolved = cand
					break
				}
			}
			if resolved == "" {
				baseName := strings.ToLower(filepath.Base(filepath.FromSlash(target)))
				targetLower := strings.ToLower(target)
				for _, cand := range byBase[baseName] {
					norm := filepath.ToSlash(cand)
					normLower := strings.ToLower(norm)
					suffix := "/" + targetLower
					if !strings.HasSuffix(normLower, suffix) {
						continue
					}
					if strings.Contains(normLower, "/tests/") || strings.Contains(normLower, "/test/") {
						continue
					}
					root := norm[:len(norm)-len(suffix)]
					if !strings.Contains(target, "/") {
						baseRoot := strings.ToLower(filepath.Base(root))
						if baseRoot == "sys" || baseRoot == "bits" || baseRoot == "machine" || baseRoot == "lwip" {
							continue
						}
					}
					if root != "" && isDir(filepath.FromSlash(root)) {
						addUnique(filepath.FromSlash(root))
					}
					resolved = cand
					break
				}
			}
			if resolved != "" && !enqueued[resolved] && len(queue) < 8000 {
				enqueued[resolved] = true
				queue = append(queue, resolved)
			}
		}
	}
	var extras []string
	for _, d := range dirs {
		if !initial[filepath.Clean(d)] {
			extras = append(extras, d)
		}
	}
	sdkIncludeDirCacheMu.Lock()
	if len(sdkIncludeDirCache) >= 16 {
		sdkIncludeDirCache = map[string][]string{}
	}
	sdkIncludeDirCache[key] = append([]string{}, extras...)
	sdkIncludeDirCacheMu.Unlock()
	ctx.IncludeDirs = insertSDKIncludeDirs(ctx.IncludeDirs, extras)
}

func isPIOFrameworkSDKDir(dir string) bool {
	return strings.Contains(strings.ToLower(filepath.ToSlash(dir)), "/tools/sdk/")
}

// insertSDKIncludeDirs 将闭包发现的 SDK 目录插回 SDK 组，避免追加到 Arduino libraries 之后。
func insertSDKIncludeDirs(list, extras []string) []string {
	if len(extras) == 0 {
		return list
	}
	last := -1
	for i, dir := range list {
		if isPIOFrameworkSDKDir(dir) {
			last = i
		}
	}
	if last < 0 {
		for _, extra := range extras {
			list = appendUnique(list, extra)
		}
		return list
	}
	out := make([]string, 0, len(list)+len(extras))
	out = append(out, list[:last+1]...)
	for _, extra := range extras {
		exists := false
		for _, dir := range list {
			if samePathFold(dir, extra) {
				exists = true
				break
			}
		}
		if !exists {
			out = append(out, extra)
		}
	}
	out = append(out, list[last+1:]...)
	return out
}

// dirContainsHeader 判断目录直接包含 .h 头文件（用于库根目录作为 include 根）。
func dirContainsHeader(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".h") {
			return true
		}
	}
	return false
}

// pioFilterMatch 按 PlatformIO src filter 风格匹配相对 src 的路径。
func pioFilterMatch(pattern, inner string) bool {
	pattern = filepath.ToSlash(strings.TrimSpace(pattern))
	inner = filepath.ToSlash(inner)
	if pattern == "*" {
		return true
	}
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		switch c {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				b.WriteString(".*")
				i++
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		case '.', '+', '(', ')', '|', '^', '$', '[', ']', '{', '}', '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return false
	}
	return re.MatchString(inner)
}

// buildSrcFilterAllows 判断 src 下文件是否被 build_src_filter 选中。
func buildSrcFilterAllows(filters []string, rel string) bool {
	rel = filepath.ToSlash(rel)
	if !strings.HasPrefix(rel, "src/") {
		return true
	}
	inner := strings.TrimPrefix(rel, "src/")
	var tokens []string
	for _, f := range filters {
		for _, tok := range strings.Fields(f) {
			if strings.HasPrefix(tok, "+") || strings.HasPrefix(tok, "-") {
				tokens = append(tokens, tok)
			}
		}
	}
	if len(tokens) == 0 {
		return true
	}
	allowed := true
	for _, tok := range tokens {
		if strings.HasPrefix(tok, "+") {
			allowed = false
			break
		}
	}
	for _, tok := range tokens {
		op := tok[0]
		pat := tok[1:]
		if strings.HasPrefix(pat, "<") && strings.HasSuffix(pat, ">") {
			pat = pat[1 : len(pat)-1]
		}
		if pioFilterMatch(pat, inner) {
			allowed = op == '+'
		}
	}
	return allowed
}

// selectPIOEnvForFile 为文件选择匹配 build_src_filter 的环境；无法匹配时回退主环境。
func selectPIOEnvForFile(rel string, pio *PIOInfo) *PIOEnv {
	if pio == nil || pio.Primary == nil {
		return nil
	}
	if !strings.HasPrefix(filepath.ToSlash(rel), "src/") {
		return pio.Primary
	}
	if buildSrcFilterAllows(pio.Primary.BuildSrcFilter, rel) {
		return pio.Primary
	}
	for i := range pio.Envs {
		if buildSrcFilterAllows(pio.Envs[i].BuildSrcFilter, rel) {
			return &pio.Envs[i]
		}
	}
	return pio.Primary
}

func findPackageDir(roots []string, match func(base string) bool) string {
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if e.IsDir() {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, n := range names {
			base := strings.ToLower(n)
			if match(base) {
				return filepath.Join(root, n)
			}
		}
	}
	return ""
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func appendUnique(list []string, v string) []string {
	if v == "" {
		return list
	}
	for _, e := range list {
		if samePathFold(e, v) {
			return list
		}
	}
	return append(list, v)
}

func containsStringExact(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
