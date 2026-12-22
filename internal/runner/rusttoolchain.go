// 本文件实现隔离 Rust 工具链分类、发现、目标能力与信任摘要校验（不下载）。
package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/YoFut/Standards/internal/compat"
	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/trust"
)

// RustToolchainSpec 表示解析后的 Rust 隔离工具链执行规格。
type RustToolchainSpec struct {
	Configured       bool
	Provider         string // 展示：project-local / system PATH 等
	ConfiguredFor    string // rustup / path
	Channel          string
	Target           string
	Kind             string // official-semver / official-channel / custom-alias / unknown
	ToolchainRoot    string
	BinDir           string
	RustupHome       string
	CargoHome        string
	AllowCustom      bool
	RustcPath        string
	CargoPath        string
	ClippyPath       string
	ClippyDriverPath string
	RustcVersion     string
	CargoVersion     string
	ClippyVersion    string
}

// RustToolchainDiscovery 表示 Rust 工具链发现结果。
type RustToolchainDiscovery struct {
	Spec       RustToolchainSpec
	Tools      map[string]compat.Candidate
	Rejections []string
	Unapproved bool
	Reason     string
}

var rustSemverRe = regexp.MustCompile(`^[0-9]+\.[0-9]+(\.[0-9]+)?$`)

// ClassifyRustChannel 将通道/版本声明分为官方稳定版、官方通道、自定义别名或未知。
func ClassifyRustChannel(channel string) string {
	ch := strings.TrimSpace(channel)
	if ch == "" {
		return "unknown"
	}
	if rustSemverRe.MatchString(ch) {
		return "official-semver"
	}
	if ch == "stable" {
		return "official-channel"
	}
	if ch == "beta" || ch == "nightly" {
		return "unknown"
	}
	return "custom-alias"
}

// DiscoverRustToolchain 按配置解析隔离 Rust 工具链，校验路径、摘要、信任、版本与目标能力。
func DiscoverRustToolchain(workspaceRoot, projectRoot string, tc *config.ToolchainConfig) RustToolchainDiscovery {
	out := RustToolchainDiscovery{Tools: map[string]compat.Candidate{}}
	if tc == nil {
		return out
	}
	out.Spec.Configured = true
	out.Spec.Channel = strings.TrimSpace(tc.Channel)
	out.Spec.Target = strings.TrimSpace(tc.Target)
	out.Spec.AllowCustom = tc.AllowCustom
	provider := strings.TrimSpace(tc.Provider)
	if provider == "" {
		if strings.TrimSpace(tc.Path) != "" {
			provider = "path"
		} else {
			provider = "rustup"
		}
	}
	out.Spec.ConfiguredFor = provider
	out.Spec.Kind = ClassifyRustChannel(out.Spec.Channel)
	workspaceAbs, _ := filepath.Abs(workspaceRoot)
	_ = projectRoot

	fail := func(reason string, unapproved bool) RustToolchainDiscovery {
		out.Reason = reason
		out.Unapproved = unapproved
		out.Rejections = append(out.Rejections, reason)
		return out
	}
	if out.Spec.Kind == "unknown" {
		return fail("不支持的 Rust 通道或未验证工具链: "+out.Spec.Channel, false)
	}
	if out.Spec.Kind == "custom-alias" && !tc.AllowCustom {
		return fail("自定义 Rust 工具链 "+out.Spec.Channel+" 需要显式 allow_custom = true", false)
	}
	// 隔离目录解析与校验。
	if tc.RustupHome != "" {
		out.Spec.RustupHome = filepath.Join(workspaceAbs, filepath.FromSlash(tc.RustupHome))
	}
	if tc.CargoHome != "" {
		out.Spec.CargoHome = filepath.Join(workspaceAbs, filepath.FromSlash(tc.CargoHome))
	}
	var toolchainRoot string
	var allowedRoot string
	switch provider {
	case "path":
		p := strings.TrimSpace(tc.Path)
		if p == "" {
			return fail("toolchains.rust.path 为空", false)
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(workspaceAbs, filepath.FromSlash(p))
		}
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			return fail("Rust 工具链路径无法解析: "+tc.Path, false)
		}
		real, _ = filepath.Abs(real)
		base := filepath.Base(real)
		if base == "bin" {
			toolchainRoot = filepath.Dir(real)
		} else if filepath.Base(filepath.Dir(real)) == "bin" {
			toolchainRoot = filepath.Dir(filepath.Dir(real))
		} else {
			toolchainRoot = real
		}
		allowedRoot = toolchainRoot
	case "rustup":
		if out.Spec.RustupHome == "" {
			// 无项目隔离目录时仅允许官方通道走 PATH；自定义别名必须项目隔离。
			if out.Spec.Kind == "custom-alias" {
				return fail("自定义 Rust 工具链需要项目隔离 rustup_home", false)
			}
			return discoverPathRust(out, workspaceRoot, out.Spec)
		}
		// 校验隔离目录不是链接且位于工作区。
		if !withinRootAbs(workspaceAbs, out.Spec.RustupHome) {
			return fail("rustup_home 越出工作区", false)
		}
		realHome, err := filepath.EvalSymlinks(out.Spec.RustupHome)
		if err != nil {
			return fail("rustup_home 不存在或无法解析: "+out.Spec.RustupHome, false)
		}
		if !withinRootAbs(workspaceAbs, realHome) {
			return fail("rustup_home 链接越出工作区", false)
		}
		root, reason := findRustupToolchainDir(realHome, out.Spec.Channel, out.Spec.Kind, workspaceAbs)
		if reason != "" {
			return fail(reason, false)
		}
		realRoot, rerr := filepath.EvalSymlinks(root)
		if rerr != nil {
			return fail("Rust 工具链目录无法解析: "+root, false)
		}
		realRoot, _ = filepath.Abs(realRoot)
		if !withinRootAbs(workspaceAbs, realRoot) {
			return fail("Rust 工具链目录链接越出工作区", false)
		}
		toolchainRoot = realRoot
		allowedRoot = workspaceAbs
	default:
		return fail("不支持的 Rust provider: "+provider, false)
	}
	out.Spec.ToolchainRoot = toolchainRoot
	binDir := filepath.Join(toolchainRoot, "bin")
	out.Spec.BinDir = binDir
	// 先做路径与摘要校验，再判断审批；未批准不执行任何探测。
	names := map[string][]string{
		"rustc":  {"rustc"},
		"cargo":  {"cargo"},
		"clippy": {"cargo-clippy", "clippy-driver"},
	}
	type resolvedTool struct {
		name, path, real, digest string
	}
	resolved := map[string]resolvedTool{}
	for _, tool := range []string{"rustc", "cargo", "clippy"} {
		found := ""
		for _, bin := range names[tool] {
			for _, ext := range compilerExts() {
				cand := filepath.Join(binDir, bin+ext)
				if st, err := os.Stat(cand); err == nil && st.Mode().IsRegular() {
					found = cand
					break
				}
			}
			if found != "" {
				break
			}
		}
		if found == "" {
			return fail(fmt.Sprintf("Rust 工具链 %s 缺少 %s 可执行文件", out.Spec.Channel, tool), false)
		}
		real, err := filepath.EvalSymlinks(found)
		if err != nil {
			return fail(fmt.Sprintf("Rust 工具 %s 路径无法解析", tool), false)
		}
		real, _ = filepath.Abs(real)
		if !withinRootAbs(allowedRoot, real) {
			return fail(fmt.Sprintf("Rust 工具 %s 链接越出允许范围", tool), false)
		}
		digest, derr := fileDigestHex(real)
		if derr != nil {
			return fail(fmt.Sprintf("读取 Rust 工具 %s 摘要失败: %v", tool, derr), false)
		}
		resolved[tool] = resolvedTool{name: tool, path: found, real: real, digest: digest}
	}
	// 若 clippy-driver 存在，同样校验真实路径与摘要（由 cargo-clippy 实际调用）。
	driverPath := ""
	if drv := filepath.Join(binDir, "clippy-driver"+compilerExts()[0]); fileExists(drv) {
		if real, err := filepath.EvalSymlinks(drv); err == nil {
			real, _ = filepath.Abs(real)
			if !withinRootAbs(allowedRoot, real) {
				return fail("Rust 工具 clippy-driver 链接越出允许范围", false)
			}
			if digest, derr := fileDigestHex(real); derr == nil {
				driverPath = real
				resolved["clippy-driver"] = resolvedTool{name: "clippy-driver", path: drv, real: real, digest: digest}
			}
		}
	}
	// 信任审批：所有配置的隔离工具链均需要显式批准绑定真实路径与摘要。
	unapproved := false
	for _, tool := range []string{"rustc", "cargo", "clippy"} {
		rt := resolved[tool]
		if !trust.IsApprovedTool(workspaceRoot, tool, rt.real, rt.digest) {
			unapproved = true
		}
	}
	if drv, ok := resolved["clippy-driver"]; ok {
		if !trust.IsApprovedTool(workspaceRoot, "clippy", drv.real, drv.digest) && !trust.IsApprovedTool(workspaceRoot, "clippy-driver", drv.real, drv.digest) {
			unapproved = true
		}
	}
	out.Spec.Provider = "project-local"
	if unapproved {
		label := "Rust 工具链"
		if out.Spec.Kind == "custom-alias" {
			label = "自定义 Rust 工具链"
		}
		return fail(fmt.Sprintf("已发现%s %s，尚未批准（需 trust approve-tool rustc/cargo/clippy 批准真实路径与摘要）", label, out.Spec.Channel), true)
	}
	// 隔离环境：禁止下载，固定 RUSTUP_HOME / CARGO_HOME。
	env := sanitizedToolEnv()
	if out.Spec.RustupHome != "" {
		env = setEnv(env, "RUSTUP_HOME", out.Spec.RustupHome)
	}
	if out.Spec.CargoHome != "" {
		env = setEnv(env, "CARGO_HOME", out.Spec.CargoHome)
	}
	env = setEnv(env, "PATH", binDir+string(os.PathListSeparator)+envValue(env, "PATH"))
	env = setEnv(env, "RUSTC", resolved["rustc"].real)
	// 版本探测与通道校验。
	versions := map[string]string{}
	for _, tool := range []string{"rustc", "cargo", "clippy"} {
		args := []string{"--version"}
		raw, err := probeToolVersionWithEnv(env, resolved[tool].real, args...)
		if err != nil {
			return fail(fmt.Sprintf("Rust %s 版本探测失败: %v", tool, err), false)
		}
		ver, verr := compat.ExtractVersion(raw)
		if verr != nil {
			return fail(fmt.Sprintf("Rust %s 版本输出损坏: %v", tool, verr), false)
		}
		versions[tool] = raw
		if tool == "rustc" {
			if out.Spec.Kind == "official-semver" {
				want, _ := compat.ParseVersion(normalizeSemver(out.Spec.Channel))
				if ver.Major != want.Major || ver.Minor != want.Minor {
					return fail(fmt.Sprintf("Rust 官方稳定版 %s 与实际 rustc %s 不兼容", out.Spec.Channel, ver.String()), false)
				}
			}
			out.Spec.RustcVersion = raw
		}
		if tool == "cargo" {
			out.Spec.CargoVersion = raw
		}
		if tool == "clippy" {
			out.Spec.ClippyVersion = raw
		}
	}
	// 定制目标能力校验：--print target-list 或 rustlib 目录。
	if out.Spec.Target != "" {
		if !rustTargetSupported(env, resolved["rustc"].real, toolchainRoot, out.Spec.Target) {
			return fail(fmt.Sprintf("Rust 工具链 %s 不支持目标 %s", out.Spec.Channel, out.Spec.Target), false)
		}
	}
	out.Spec.RustcPath = resolved["rustc"].path
	out.Spec.CargoPath = resolved["cargo"].path
	out.Spec.ClippyPath = resolved["clippy"].path
	out.Spec.ClippyDriverPath = driverPath
	priority := 1
	for _, tool := range []string{"rustc", "cargo", "clippy"} {
		rt := resolved[tool]
		ver, _ := compat.ExtractVersion(versions[tool])
		out.Tools[tool] = compat.Candidate{
			Tool: tool, Source: "project-local", Priority: priority, Path: rt.path, Digest: rt.digest,
			Raw: versions[tool], Version: ver, Verified: true, Approved: true, Platform: runtime.GOOS + "/" + runtime.GOARCH,
		}
	}
	return out
}

// discoverPathRust 在未配置隔离目录时解析官方通道 PATH 工具链（兼容既有行为）。
func discoverPathRust(out RustToolchainDiscovery, workspaceRoot string, spec RustToolchainSpec) RustToolchainDiscovery {
	out.Spec.Provider = "system PATH"
	probe := func(name string) (compat.Candidate, string) {
		bin := name
		if name == "clippy" {
			bin = "cargo-clippy"
		}
		p, err := exec.LookPath(bin)
		if err != nil {
			return compat.Candidate{}, "未找到 " + bin
		}
		if isWrapperScript(p) {
			return compat.Candidate{}, bin + " 为脚本包装器，拒绝执行"
		}
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			return compat.Candidate{}, "路径无法解析: " + p
		}
		raw, perr := probeToolVersion(real, "--version")
		if perr != nil {
			return compat.Candidate{}, perr.Error()
		}
		ver, verr := compat.ExtractVersion(raw)
		if verr != nil {
			return compat.Candidate{}, verr.Error()
		}
		if spec.Kind == "official-semver" && name == "rustc" {
			want, _ := compat.ParseVersion(normalizeSemver(spec.Channel))
			if ver.Major != want.Major || ver.Minor != want.Minor {
				return compat.Candidate{}, fmt.Sprintf("Rust 官方稳定版 %s 与实际 rustc %s 不兼容", spec.Channel, ver.String())
			}
		}
		digest, _ := fileDigestHex(real)
		return compat.Candidate{Tool: name, Source: "system PATH", Priority: 4, Path: real, Digest: digest, Raw: raw, Version: ver, Verified: true, Approved: true}, ""
	}
	toolPaths := []string{}
	for _, name := range []string{"rustc", "cargo", "clippy"} {
		cand, reason := probe(name)
		if reason != "" {
			out.Reason = reason
			out.Rejections = append(out.Rejections, reason)
			return out
		}
		out.Tools[name] = cand
		toolPaths = append(toolPaths, cand.Path)
	}
	if spec.Target != "" {
		env := sanitizedToolEnv()
		if !rustTargetSupported(env, out.Tools["rustc"].Path, "", spec.Target) {
			out.Reason = fmt.Sprintf("Rust 工具链不支持目标 %s", spec.Target)
			out.Rejections = append(out.Rejections, out.Reason)
			return out
		}
	}
	out.Spec.RustcPath = out.Tools["rustc"].Path
	out.Spec.CargoPath = out.Tools["cargo"].Path
	out.Spec.ClippyPath = out.Tools["clippy"].Path
	out.Spec.RustcVersion = out.Tools["rustc"].Raw
	out.Spec.CargoVersion = out.Tools["cargo"].Raw
	out.Spec.ClippyVersion = out.Tools["clippy"].Raw
	out.Spec.ToolchainRoot = filepath.Dir(out.Spec.RustcPath)
	out.Spec.BinDir = filepath.Dir(out.Spec.RustcPath)
	return out
}

func normalizeSemver(s string) string {
	if strings.Count(s, ".") == 1 {
		return s + ".0"
	}
	return s
}

func envValue(env []string, key string) string {
	for _, kv := range env {
		if i := strings.IndexByte(kv, '='); i > 0 && strings.EqualFold(kv[:i], key) {
			return kv[i+1:]
		}
	}
	return ""
}

// probeToolVersionWithEnv 在指定环境下运行版本探测。
func probeToolVersionWithEnv(env []string, path string, args ...string) (string, error) {
	if len(args) == 0 {
		args = []string{"--version"}
	}
	er := runExternal(context.Background(), externalSpec{Path: path, Args: args, Env: env, Timeout: probeTimeoutGo, OutputLimit: 64 * 1024})
	if er.StartErr != nil {
		return "", er.StartErr
	}
	if er.TimedOut {
		return "", fmt.Errorf("工具版本探测超时: %s", filepath.Base(path))
	}
	if er.OutputExceeded {
		return "", fmt.Errorf("工具输出超过限制")
	}
	if er.Err != nil {
		return "", fmt.Errorf("执行工具版本探测失败: %s", truncateText(er.Output, 200))
	}
	return firstNonEmptyLine(er.Output), nil
}

// findRustupToolchainDir 在 rustup_home/toolchains 中查找匹配通道目录（不下载）。
func findRustupToolchainDir(rustupHome, channel, kind string, allowRoots ...string) (string, string) {
	tcDir := filepath.Join(rustupHome, "toolchains")
	entries, err := os.ReadDir(tcDir)
	if err != nil {
		return "", fmt.Sprintf("未找到 rustup 工具链目录 %s（不自动下载）", tcDir)
	}
	var names []string
	for _, e := range entries {
		full := filepath.Join(tcDir, e.Name())
		if st, serr := os.Stat(full); serr == nil && st.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	var matches []string
	for _, n := range names {
		ok := false
		switch kind {
		case "custom-alias":
			ok = n == channel || strings.HasPrefix(n, channel+"-")
		case "official-semver":
			want := normalizeSemver(channel)
			parts := strings.Split(want, ".")
			ok = n == want || strings.HasPrefix(n, channel+"-") || strings.HasPrefix(n, want+"-") ||
				(len(parts) >= 2 && (strings.HasPrefix(n, parts[0]+"."+parts[1]) || n == parts[0]+"."+parts[1]))
		case "official-channel":
			ok = n == channel || strings.HasPrefix(n, channel+"-")
		}
		if ok {
			matches = append(matches, n)
		}
	}
	if len(matches) == 0 {
		return "", fmt.Sprintf("未找到与 %s 匹配的已安装 Rust 工具链（不自动下载）", channel)
	}
	// 优先完整匹配，其次字典序最小，保证确定性。
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i] == channel {
			return true
		}
		if matches[j] == channel {
			return false
		}
		return matches[i] < matches[j]
	})
	dir := filepath.Join(tcDir, matches[0])
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", "Rust 工具链目录无法解析: " + dir
	}
	allowed := withinRootAbs(rustupHome, real)
	for _, root := range allowRoots {
		if root != "" && withinRootAbs(root, real) {
			allowed = true
		}
	}
	if !allowed {
		return "", "Rust 工具链目录链接越出 rustup_home: " + dir
	}
	return real, ""
}

// rustTargetSupported 校验目标能力：目标列表或 rustlib 目录。
func rustTargetSupported(env []string, rustcPath, toolchainRoot, target string) bool {
	if toolchainRoot != "" {
		if st, err := os.Stat(filepath.Join(toolchainRoot, "lib", "rustlib", target)); err == nil && st.IsDir() {
			return true
		}
	}
	er := runExternal(context.Background(), externalSpec{Path: rustcPath, Args: []string{"--print", "target-list"}, Env: env, Timeout: probeTimeoutGo, OutputLimit: 256 * 1024})
	if er.StartErr != nil || er.Err != nil || er.TimedOut || er.OutputExceeded {
		return false
	}
	for _, line := range strings.Split(strings.ReplaceAll(er.Output, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == target {
			return true
		}
	}
	return false
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// AutoDetectRustToolchainConfig 从项目 rust-toolchain.toml、.cargo/config.toml 与
// 工作区 .tools 隔离目录推断项目本地 Rust 工具链配置；未发现时返回 nil。
func AutoDetectRustToolchainConfig(workspaceRoot, projectRoot string) *config.ToolchainConfig {
	workspaceAbs, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return nil
	}
	var channel, target string
	for _, dir := range []string{projectRoot, filepath.Join(projectRoot, "rust")} {
		if channel == "" {
			channel = readRustToolchainChannel("", dir)
		}
		if target == "" {
			target = readCargoConfigTarget(filepath.Join(dir, ".cargo", "config.toml"))
		}
	}
	if strings.TrimSpace(channel) == "" {
		return nil
	}
	rustupAbs := filepath.Join(workspaceAbs, ".tools", "rustup")
	cargoAbs := filepath.Join(workspaceAbs, ".tools", "cargo")
	if st, serr := os.Stat(rustupAbs); serr != nil || !st.IsDir() {
		return nil
	}
	kind := ClassifyRustChannel(channel)
	realHome, rerr := filepath.EvalSymlinks(rustupAbs)
	if rerr != nil || !withinRootAbs(workspaceAbs, realHome) {
		return nil
	}
	if _, reason := findRustupToolchainDir(realHome, channel, kind, workspaceAbs); reason != "" {
		return nil
	}
	tc := &config.ToolchainConfig{
		Provider:    "rustup",
		Channel:     channel,
		Target:      target,
		RustupHome:  ".tools/rustup",
		AllowCustom: kind == "custom-alias",
	}
	if st, serr := os.Stat(cargoAbs); serr == nil && st.IsDir() {
		tc.CargoHome = ".tools/cargo"
	}
	return tc
}

// readCargoConfigTarget 读取 .cargo/config.toml 中 [build] target。
func readCargoConfigTarget(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	inBuild := false
	for _, line := range strings.Split(string(data), "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") {
			inBuild = strings.TrimSpace(t) == "[build]"
			continue
		}
		if inBuild && strings.HasPrefix(t, "target") {
			if idx := strings.Index(t, "="); idx > 0 {
				v := strings.TrimSpace(t[idx+1:])
				v = strings.Trim(v, "\"'")
				return v
			}
		}
	}
	return ""
}
