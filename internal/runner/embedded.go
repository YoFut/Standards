// 本文件实现嵌入式交叉编译器发现：PlatformIO 多来源优先级、信任审批、版本与目标架构校验。
package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/YoFut/Standards/internal/compat"
	"github.com/YoFut/Standards/internal/trust"
)

// UnapprovedCompiler 表示已发现但尚未获信任批准的交叉编译器候选。
type UnapprovedCompiler struct {
	Path        string
	Source      string
	Prefix      string
	Environment string
}

// EnvToolchainDiscovery 表示 PlatformIO 目标对应的编译器发现结果。
type EnvToolchainDiscovery struct {
	PIO            *PIOInfo
	MCU            string
	Architecture   string
	ExpectedPrefix string
	Candidates     []compat.Candidate
	Unapproved     []UnapprovedCompiler
	Rejections     []string
	ExplicitError  string
}

// DiscoverPlatformIOCompilers 按用户指定、可信 compile_commands、platform_packages、
// PLATFORMIO_PACKAGES_DIR、PLATFORMIO_CORE_DIR/packages、默认 .platformio/packages、PATH 顺序发现目标编译器。
func DiscoverPlatformIOCompilers(workspaceRoot, projectRoot string, pio *PIOInfo, explicitPath string) EnvToolchainDiscovery {
	out := EnvToolchainDiscovery{PIO: pio}
	if pio == nil || pio.Primary == nil {
		out.Rejections = append(out.Rejections, "未解析到 PlatformIO 活动环境")
		return out
	}
	env := pio.Primary
	out.MCU = env.MCU
	out.Architecture = env.Architecture
	out.ExpectedPrefix = env.ToolchainPrefix
	expected := env.ToolchainPrefix
	if expected == "" && env.MCU != "" {
		out.Rejections = append(out.Rejections, fmt.Sprintf("未适配 MCU %q 的目标工具链", env.MCU))
	}
	workspaceAbs, _ := filepath.Abs(workspaceRoot)
	projectAbs, _ := filepath.Abs(projectRoot)
	pkgRoots := platformIOPackageRoots()
	seen := map[string]bool{}
	addCandidate := func(c compat.Candidate) {
		key := strings.ToLower(filepath.Clean(c.Path))
		if seen[key] {
			return
		}
		seen[key] = true
		out.Candidates = append(out.Candidates, c)
	}
	noteUnapproved := func(path, source, prefix string) {
		real := path
		if r, err := filepath.EvalSymlinks(path); err == nil {
			real = r
		}
		for _, u := range out.Unapproved {
			if samePathFold(u.Path, real) {
				return
			}
		}
		out.Unapproved = append(out.Unapproved, UnapprovedCompiler{Path: real, Source: source, Prefix: prefix, Environment: env.Name})
	}
	// 1. 用户显式指定工具链：失败时不静默回退。
	if strings.TrimSpace(explicitPath) != "" {
		p := strings.TrimSpace(explicitPath)
		if !filepath.IsAbs(p) {
			p = filepath.Join(workspaceAbs, filepath.FromSlash(p))
		}
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			out.ExplicitError = "显式工具链路径无法解析: " + explicitPath
			return out
		}
		real, _ = filepath.Abs(real)
		st, err := os.Stat(real)
		if err != nil || !st.Mode().IsRegular() {
			out.ExplicitError = "显式工具链不是普通文件: " + explicitPath
			return out
		}
		// 相对路径必须位于工作区内且无链接越界；绝对路径由信任摘要绑定。
		if !filepath.IsAbs(explicitPath) && !withinRootAbs(workspaceAbs, real) {
			out.ExplicitError = "显式工具链路径越出工作区: " + explicitPath
			return out
		}
		cand, reason := validatePIOCompiler(workspaceRoot, real, "显式工具链", expected, 0, true)
		if cand == nil {
			out.ExplicitError = reason
			return out
		}
		addCandidate(*cand)
		return out
	}
	// 2. 已有且可信的 compile_commands.json。
	if entries := readCompileDBCompilers(projectAbs); len(entries) > 0 {
		for _, comp := range entries {
			pathPath, _, ok := resolveNamedCompiler(comp, workspaceAbs, pkgRoots)
			if !ok {
				out.Rejections = append(out.Rejections, "compile_commands.json 编译器无法定位: "+comp)
				continue
			}
			cand, reason := validatePIOCompiler(workspaceRoot, pathPath, "compile_commands.json", expected, 2, false)
			if cand == nil {
				out.Rejections = append(out.Rejections, "compile_commands.json 候选被拒绝: "+reason)
				if strings.Contains(reason, "未批准") {
					noteUnapproved(pathPath, "compile_commands.json", expected)
				}
				continue
			}
			cand.Source = "compile_commands.json"
			addCandidate(*cand)
		}
		if len(out.Candidates) > 0 {
			sortCandidates(out.Candidates)
			return out
		}
	}
	// 3. 项目 platform_packages。
	for _, spec := range env.PlatformPackages {
		for _, dir := range resolvePlatformPackageDirs(workspaceAbs, pkgRoots, spec) {
			for _, bin := range gccBinariesIn(dir, expected) {
				cand, reason := validatePIOCompiler(workspaceRoot, bin, "platform_packages", expected, 3, false)
				if cand == nil {
					out.Rejections = append(out.Rejections, "platform_packages 候选被拒绝: "+reason)
					if strings.Contains(reason, "未批准") {
						noteUnapproved(bin, "platform_packages", expected)
					}
					continue
				}
				addCandidate(*cand)
			}
		}
	}
	// 4-6. 各类包目录优先级。
	type rootEntry struct {
		root     string
		priority int
		source   string
	}
	var rootEntries []rootEntry
	if v := os.Getenv("PLATFORMIO_PACKAGES_DIR"); v != "" {
		rootEntries = append(rootEntries, rootEntry{root: v, priority: 4, source: "PLATFORMIO_PACKAGES_DIR"})
	}
	if v := os.Getenv("PLATFORMIO_CORE_DIR"); v != "" {
		rootEntries = append(rootEntries, rootEntry{root: filepath.Join(v, "packages"), priority: 5, source: "PLATFORMIO_CORE_DIR/packages"})
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		rootEntries = append(rootEntries, rootEntry{root: filepath.Join(home, ".platformio", "packages"), priority: 6, source: "~/.platformio/packages"})
	}
	for _, re := range rootEntries {
		abs, _ := filepath.Abs(re.root)
		if _, err := os.Stat(abs); err != nil {
			continue
		}
		entries, err := os.ReadDir(abs)
		if err != nil {
			continue
		}
		var names []string
		for _, e := range entries {
			if e.IsDir() && strings.HasPrefix(strings.ToLower(e.Name()), "toolchain-") {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, n := range names {
			dir := filepath.Join(abs, n)
			for _, bin := range gccBinariesIn(dir, expected) {
				cand, reason := validatePIOCompiler(workspaceRoot, bin, re.source, expected, re.priority, false)
				if cand == nil {
					out.Rejections = append(out.Rejections, re.source+" 候选被拒绝: "+reason)
					if strings.Contains(reason, "未批准") {
						noteUnapproved(bin, re.source, expected)
					}
					continue
				}
				addCandidate(*cand)
			}
		}
	}
	// 7. 系统 PATH。
	if expected != "" {
		binName := expected + "-gcc"
		if runtime.GOOS == "windows" {
			binName += ".exe"
		}
		if p, err := exec.LookPath(expected + "-gcc"); err == nil {
			cand, reason := validatePIOCompiler(workspaceRoot, p, "system PATH", expected, 7, false)
			if cand == nil {
				out.Rejections = append(out.Rejections, "system PATH 候选被拒绝: "+reason)
				if strings.Contains(reason, "未批准") {
					noteUnapproved(p, "system PATH", expected)
				}
			} else {
				addCandidate(*cand)
			}
		} else if p != "" {
			_ = p
		}
		_ = binName
	}
	sortCandidates(out.Candidates)
	return out
}

func sortCandidates(cands []compat.Candidate) {
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].Priority != cands[j].Priority {
			return cands[i].Priority < cands[j].Priority
		}
		if c := cands[i].Version.Compare(cands[j].Version); c != 0 {
			return c > 0
		}
		return cands[i].Path < cands[j].Path
	})
}

// readCompileDBCompilers 读取 compile_commands.json 首个编译器列表（仅声明性解析）。
func readCompileDBCompilers(root string) []string {
	data, err := os.ReadFile(filepath.Join(root, "compile_commands.json"))
	if err != nil {
		return nil
	}
	var entries []compileDBEntry
	if json.Unmarshal(data, &entries) != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, e := range entries {
		comp := ""
		if len(e.Arguments) > 0 {
			comp = e.Arguments[0]
		} else if e.Command != "" {
			comp = shellSplit(e.Command)[0]
		}
		if comp != "" && !seen[comp] {
			seen[comp] = true
			out = append(out, comp)
		}
	}
	return out
}

// resolveNamedCompiler 定位 compile_commands 中的编译器路径。
func resolveNamedCompiler(name, workspaceRoot string, pkgRoots []string) (string, string, bool) {
	if filepath.IsAbs(name) || strings.ContainsAny(name, `/\`) {
		p := name
		if !filepath.IsAbs(p) {
			p = filepath.Join(workspaceRoot, filepath.FromSlash(p))
		}
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p, "compile_commands.json", true
		}
		return "", "", false
	}
	base := strings.ToLower(strings.TrimSuffix(name, ".exe"))
	for _, root := range pkgRoots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || !strings.HasPrefix(strings.ToLower(e.Name()), "toolchain-") {
				continue
			}
			binDir := filepath.Join(root, e.Name(), "bin")
			for _, ext := range compilerExts() {
				cand := filepath.Join(binDir, base+ext)
				if st, serr := os.Stat(cand); serr == nil && st.Mode().IsRegular() {
					return cand, "compile_commands.json", true
				}
			}
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, "compile_commands.json", true
	}
	return "", "", false
}

// resolvePlatformPackageDirs 解析 platform_packages 条目对应的包目录。
func resolvePlatformPackageDirs(workspaceRoot string, pkgRoots []string, spec string) []string {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil
	}
	if strings.HasPrefix(spec, "link:") {
		rel := strings.TrimSpace(strings.TrimPrefix(spec, "link:"))
		if rel == "" || filepath.IsAbs(rel) {
			return nil
		}
		abs := filepath.Join(workspaceRoot, filepath.FromSlash(rel))
		if !withinRootAbs(workspaceRoot, abs) {
			return nil
		}
		if st, err := os.Stat(abs); err == nil && st.IsDir() {
			return []string{abs}
		}
		return nil
	}
	name := spec
	if idx := strings.IndexAny(name, "@="); idx >= 0 {
		name = name[:idx]
	}
	name = strings.TrimSpace(filepath.Base(name))
	if name == "" || strings.Contains(name, "..") {
		return nil
	}
	var out []string
	for _, root := range pkgRoots {
		for _, cand := range []string{name} {
			p := filepath.Join(root, cand)
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				out = append(out, p)
				break
			}
			// 版本化目录名：toolchain-xxx@version。
			if entries, err := os.ReadDir(root); err == nil {
				for _, e := range entries {
					if e.IsDir() && strings.HasPrefix(e.Name(), name+"@") {
						out = append(out, filepath.Join(root, e.Name()))
					}
				}
			}
		}
		if len(out) > 0 {
			break
		}
	}
	return out
}

func compilerExts() []string {
	if runtime.GOOS == "windows" {
		return []string{".exe", ""}
	}
	return []string{""}
}

// gccBinariesIn 在包目录中查找匹配目标前缀的 gcc 可执行文件。
func gccBinariesIn(dir, expectedPrefix string) []string {
	var out []string
	var dirs []string
	dirs = append(dirs, dir, filepath.Join(dir, "bin"))
	if entries, err := os.ReadDir(dir); err == nil {
		for i, e := range entries {
			if i >= 32 {
				break
			}
			if e.IsDir() && e.Name() != "bin" {
				dirs = append(dirs, filepath.Join(dir, e.Name(), "bin"))
			}
		}
	}
	seen := map[string]bool{}
	for _, d := range dirs {
		entries, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := strings.ToLower(e.Name())
			if !strings.HasSuffix(name, "-gcc") && !strings.HasSuffix(name, "-gcc.exe") {
				continue
			}
			if expectedPrefix != "" {
				ep := strings.ToLower(expectedPrefix)
				if !strings.HasPrefix(name, ep+"-gcc") && !strings.Contains(name, ep) {
					// 允许同架构但命名略异的工具链，后续以 -dumpmachine 校验。
					if !plausiblePrefix(name, ep) {
						continue
					}
				}
			}
			p := filepath.Join(d, e.Name())
			if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
				continue
			}
			key := strings.ToLower(p)
			if !seen[key] {
				seen[key] = true
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	return out
}

// plausiblePrefix 判断二进制名称是否与期望工具链同架构族。
func plausiblePrefix(name, expected string) bool {
	tokens := strings.Split(expected, "-")
	if len(tokens) == 0 {
		return false
	}
	family := tokens[0]
	if family == "" || !strings.Contains(name, family) {
		return false
	}
	for _, t := range tokens {
		if strings.HasPrefix(t, "esp32") && !strings.Contains(name, t) {
			return false
		}
	}
	return true
}

// validatePIOCompiler 校验候选编译器真实路径、摘要、信任审批、版本与目标架构。
func validatePIOCompiler(workspaceRoot, path, source, expectedPrefix string, priority int, explicit bool) (*compat.Candidate, string) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, "路径无法解析: " + path
	}
	real, _ = filepath.Abs(real)
	st, err := os.Stat(real)
	if err != nil || !st.Mode().IsRegular() {
		return nil, "不是普通可执行文件: " + path
	}
	digest, derr := fileDigestHex(real)
	if derr != nil {
		return nil, "读取摘要失败: " + derr.Error()
	}
	if !trust.IsApprovedTool(workspaceRoot, "gcc", real, digest) {
		return nil, "交叉编译器未批准: " + real
	}
	raw, perr := probeToolVersion(real, "--version")
	if perr != nil {
		return nil, "版本探测失败: " + perr.Error()
	}
	ver, verr := compat.ExtractVersion(raw)
	if verr != nil {
		return nil, "版本输出损坏: " + verr.Error()
	}
	if expectedPrefix != "" {
		dump, derr := probeCompilerTarget(real)
		if derr != "" {
			return nil, derr
		}
		if !compilerTargetMatches(expectedPrefix, dump, filepath.Base(real)) {
			return nil, fmt.Sprintf("目标架构不匹配: 期望 %s，实际 %s", expectedPrefix, dump)
		}
	}
	return &compat.Candidate{
		Tool: "gcc", Source: source, Priority: priority, Path: real, Digest: digest,
		Raw: raw, Version: ver, Verified: true, Approved: true, Platform: runtime.GOOS + "/" + runtime.GOARCH,
	}, ""
}

// probeCompilerTarget 运行 -dumpmachine 校验目标三元组。
func probeCompilerTarget(path string) (string, string) {
	raw, err := probeToolVersion(path, "-dumpmachine")
	if err != nil {
		return "", "目标架构探测失败: " + err.Error()
	}
	line := strings.TrimSpace(strings.SplitN(raw, "\n", 2)[0])
	if line == "" {
		return "", "目标架构输出为空"
	}
	return line, ""
}

func compilerTargetMatches(expectedPrefix, dump, binaryName string) bool {
	exp := strings.ToLower(strings.TrimSpace(expectedPrefix))
	d := strings.ToLower(strings.TrimSpace(dump))
	if exp == "" {
		return true
	}
	if d == exp || strings.HasPrefix(d, exp) || strings.HasPrefix(exp, d) && len(d) >= len(strings.Split(exp, "-")[0])+4 {
		return true
	}
	// 允许平台三元组带 ABI 后缀（如 xtensa-esp32s3-elf -> xtensa-esp32s3-elf-gcc）；
	// 以 -dumpmachine 为权威，不能仅凭文件名伪装匹配。
	expParts := strings.Split(exp, "-")
	dParts := strings.Split(d, "-")
	if len(expParts) >= 2 && len(dParts) >= 2 {
		if expParts[0] == dParts[0] && expParts[1] == dParts[1] {
			return true
		}
	}
	return false
}

// CompilerDiscoveryObservations 返回用于报告的发现结果（不含执行）。
func (d *EnvToolchainDiscovery) CompilerDiscoveryObservations() []string {
	if d == nil {
		return nil
	}
	var out []string
	for _, c := range d.Unapproved {
		out = append(out, fmt.Sprintf("已发现 %s 交叉编译器（%s），尚未批准: %s", d.MCUDisplay(), c.Source, c.Path))
	}
	return out
}

// MCUDisplay 返回发现的 MCU 展示名。
func (d *EnvToolchainDiscovery) MCUDisplay() string {
	if d == nil {
		return ""
	}
	return MCUDisplayName(d.MCU)
}
