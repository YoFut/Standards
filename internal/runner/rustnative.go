// 本文件实现 Rust 原生增强：按最近 Cargo 清单分组、隔离构建目录、Clippy JSON 诊断映射。
package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/YoFut/Standards/internal/compat"
	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/progress"
	"github.com/YoFut/Standards/internal/report"
)

// findRustManifestDirs 为每个生产 .rs 文件向上定位最近的 Cargo.toml 目录（相对根）。
func findRustManifestDirs(root string, rsFiles []config.File) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range rsFiles {
		if isRustTestPath(f.Rel) {
			continue
		}
		dir := path.Dir(f.Rel)
		for {
			candidate := dir
			if candidate == "." {
				candidate = ""
			}
			manifestRel := path.Join(candidate, "Cargo.toml")
			if manifestRel != "" {
				if st, err := os.Stat(filepath.Join(root, filepath.FromSlash(manifestRel))); err == nil && st.Mode().IsRegular() {
					key := candidate
					if key == "" {
						key = "."
					}
					if !seen[key] {
						seen[key] = true
						out = append(out, key)
					}
					break
				}
			}
			if dir == "." || dir == "" {
				break
			}
			dir = path.Dir(dir)
		}
	}
	sort.Strings(out)
	return out
}

// rustManifestUnsafe 判断清单是否为过程宏或带 build.rs 等无法安全隔离的构建输入。
func rustManifestUnsafe(root, dir string) string {
	base := root
	relDir := dir
	if relDir == "." {
		relDir = ""
	}
	if relDir != "" {
		base = filepath.Join(root, filepath.FromSlash(relDir))
	} else {
		relDir = ""
	}
	if _, err := os.Stat(filepath.Join(base, "build.rs")); err == nil {
		return "包含 build.rs 构建脚本，未证明可安全隔离，跳过 Rust 原生增强"
	}
	manifest := filepath.Join(base, "Cargo.toml")
	data, err := os.ReadFile(manifest)
	if err == nil {
		lower := strings.ToLower(string(data))
		if strings.Contains(lower, "proc-macro") {
			return "包含过程宏声明，未证明可安全隔离，跳过 Rust 原生增强"
		}
	}
	return ""
}

// runRustNative 按批准工具与隔离副本执行 Cargo Clippy 并映射诊断。
func runRustNative(ctx context.Context, root string, opt Options, res engineResult, byCheck map[string]planRule, rsFiles []config.File) engineResult {
	mode := opt.analysisMode()
	manifests := findRustManifestDirs(root, rsFiles)
	if len(manifests) == 0 {
		reason := "未找到匹配源码所属的 Cargo.toml 清单"
		res.Capabilities = append(res.Capabilities, report.Capability{Tool: "cargo", Name: "cargo-metadata", Installed: false, Available: false, Optional: mode != "native", Reason: reason})
		if mode == "native" {
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: reason, ReasonCode: "tool_not_installed"})
		}
		return res
	}
	// 选中工具检查。
	tools := map[string]string{}
	for _, name := range []string{"rustc", "cargo", "clippy"} {
		ts, ok := opt.toolSelection(name)
		source := "PATH"
		if ok && ts.Source != "" {
			source = ts.Source
		}
		if !ok {
			ts, ok = fallbackProbeRustTool(name)
		}
		if !ok || !ts.Available {
			reason := "工具不可用"
			if ok {
				reason = ts.Reason
			}
			res.Capabilities = append(res.Capabilities, report.Capability{Tool: name, Name: "rust/clippy", Installed: false, Available: false, Optional: mode != "native", Reason: reason})
			if mode == "native" {
				res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: "Rust 原生工具不可用（" + name + "）: " + reason, ReasonCode: "tool_not_installed"})
			}
			continue
		}
		tools[name] = ts.Path
		res.Tools = append(res.Tools, report.Tool{Name: name, Version: ts.Version, Digest: ts.Digest})
		res.Capabilities = append(res.Capabilities, report.Capability{Tool: name, Name: "rust/clippy", Installed: true, Available: true, Version: ts.Version, Digest: ts.Digest, Source: source})
	}
	if len(tools) < 3 {
		return res
	}
	// 过滤不安全清单与无法验证/不匹配的工具链约束。
	safeManifests := make([]string, 0, len(manifests))
	rustSelected := ""
	if ts, ok := opt.toolSelection("rustc"); ok {
		rustSelected = ts.Version
	}
	for _, dir := range manifests {
		if reason := rustManifestUnsafe(root, dir); reason != "" {
			res.Capabilities = append(res.Capabilities, report.Capability{Tool: "cargo", Name: "rust/clippy", Installed: true, Available: false, Optional: mode != "native", Reason: reason})
			if mode == "native" {
				res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: reason, ReasonCode: "untrusted_build"})
			}
			continue
		}
		if reason := rustToolchainMismatchForSpec(root, dir, rustSelected, opt.Rust); reason != "" {
			res.Capabilities = append(res.Capabilities, report.Capability{Tool: "rust-toolchain", Name: "rust/clippy", Installed: false, Available: false, Optional: mode != "native", Reason: reason})
			if mode == "native" {
				res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: reason, ReasonCode: "tool_not_installed"})
			}
			continue
		}
		safeManifests = append(safeManifests, dir)
	}
	if len(safeManifests) == 0 {
		return res
	}
	targetDir, err := os.MkdirTemp("", "yofut-cargo-target-")
	if err != nil {
		res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: "创建 Cargo 目标缓存失败: " + err.Error()})
		return res
	}
	defer os.RemoveAll(targetDir)
	rustSpec := opt.Rust
	tempCargoHome := ""
	if rustSpec != nil && rustSpec.Configured && rustSpec.CargoHome == "" {
		if home, herr := os.MkdirTemp("", "yofut-cargo-home-"); herr == nil {
			tempCargoHome = home
			defer os.RemoveAll(home)
		}
	}
	buildRustEnv := func() []string {
		env := envForPolicy(executionPolicyFor(opt))
		if rustSpec != nil && rustSpec.Configured {
			cargoHome := rustSpec.CargoHome
			if cargoHome == "" {
				cargoHome = tempCargoHome
			}
			if cargoHome != "" {
				env = setEnv(env, "CARGO_HOME", cargoHome)
			}
			if rustSpec.RustupHome != "" {
				env = setEnv(env, "RUSTUP_HOME", rustSpec.RustupHome)
			}
			if tools["rustc"] != "" {
				binDir := filepath.Dir(tools["rustc"])
				env = setEnv(env, "PATH", binDir+string(os.PathListSeparator)+envValue(env, "PATH"))
				env = setEnv(env, "RUSTC", tools["rustc"])
			}
		}
		env = setEnv(env, "CARGO_TARGET_DIR", targetDir)
		env = setEnv(env, "RUST_BACKTRACE", "0")
		return env
	}
	lintArgs := []string{
		"-W", "clippy::unwrap_used", "-W", "clippy::expect_used",
		"-W", "clippy::panic", "-W", "clippy::todo", "-W", "clippy::unimplemented", "-W", "clippy::unreachable",
		"-W", "clippy::undocumented_unsafe_blocks", "-W", "clippy::missing_safety_doc",
		"-W", "unsafe_op_in_unsafe_fn", "-W", "improper_ctypes", "-W", "improper_ctypes_definitions",
		"-W", "clippy::indexing_slicing",
		"-W", "clippy::arithmetic_side_effects", "-W", "clippy::cast_possible_truncation", "-W", "clippy::cast_sign_loss",
		"-W", "clippy::large_stack_arrays",
		"-W", "unused_must_use", "-W", "static_mut_refs",
	}
	matchedRel := map[string]bool{}
	for _, f := range rsFiles {
		matchedRel[f.Rel] = true
	}
	type clippySpan struct {
		FileName    string `json:"file_name"`
		LineStart   int    `json:"line_start"`
		ColumnStart int    `json:"column_start"`
		IsPrimary   bool   `json:"is_primary"`
	}
	type clippyCode struct {
		Code string `json:"code"`
	}
	type clippyMsg struct {
		Level   string       `json:"level"`
		Code    *clippyCode  `json:"code"`
		Message string       `json:"message"`
		Spans   []clippySpan `json:"spans"`
	}
	type clippyLine struct {
		Reason  string    `json:"reason"`
		Message clippyMsg `json:"message"`
	}
	seen := map[string]bool{}
	emitProgress(opt, progress.Event{Phase: "engine", Engine: "rust.diag", Message: "准备 Clippy 隔离构建", LocalDone: 0, LocalTotal: len(safeManifests), Unit: "manifests"})
	for idx, dir := range safeManifests {
		emitProgress(opt, progress.Event{Phase: "engine", Engine: "rust.diag", Message: "准备 Clippy 隔离构建", LocalDone: idx, LocalTotal: len(safeManifests), Unit: "manifests"})
		srcRoot := root
		if dir != "." {
			srcRoot = filepath.Join(root, filepath.FromSlash(dir))
		}
		workDir, cleanup, copyErr := copyRustProject(root, srcRoot)
		if copyErr != nil {
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: "准备隔离 Rust 构建目录失败: " + copyErr.Error()})
			continue
		}
		args := []string{"clippy", "--offline", "--quiet", "--message-format=json", "--no-deps"}
		if rustSpec != nil && rustSpec.Configured && rustSpec.Target != "" {
			args = append(args, "--target", rustSpec.Target)
		}
		args = append(args, "--")
		args = append(args, lintArgs...)
		emitProgress(opt, progress.Event{Phase: "engine", Engine: "rust.diag", Message: "Clippy 编译与分析", LocalDone: idx, LocalTotal: len(safeManifests), Unit: "manifests"})
		runCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
		cmd := exec.CommandContext(runCtx, tools["cargo"], args...)
		cmd.Dir = workDir
		cmd.Env = buildRustEnv()
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			cancel()
			cleanup()
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: "读取 cargo clippy 输出管道失败: " + err.Error(), ReasonCode: "tool_crashed"})
			continue
		}
		stderrBuf := &syncLimitedBuffer{limit: 256 * 1024}
		cmd.Stderr = stderrBuf
		if err := cmd.Start(); err != nil {
			cancel()
			cleanup()
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: "启动 cargo clippy 失败: " + err.Error(), ReasonCode: "tool_crashed"})
			continue
		}
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		sawError := false
		sawJSON := false
		sawNonEmpty := false
		runStart := time.Now()
		runAdded := 0
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			sawNonEmpty = true
			if !strings.HasPrefix(line, "{") {
				continue
			}
			var probe map[string]any
			if json.Unmarshal([]byte(line), &probe) == nil {
				sawJSON = true
			}
			var rec clippyLine
			if err := json.Unmarshal([]byte(line), &rec); err != nil || rec.Reason != "compiler-message" {
				continue
			}
			if rec.Message.Level == "error" {
				sawError = true
				code := ""
				if rec.Message.Code != nil {
					code = rec.Message.Code.Code
				}
				if code == "" || strings.HasPrefix(code, "rustc") || strings.HasPrefix(code, "E") {
					file := ""
					lineNo := 1
					if len(rec.Message.Spans) > 0 {
						file = filepath.ToSlash(rec.Message.Spans[0].FileName)
						lineNo = rec.Message.Spans[0].LineStart
					}
					res.Failures = append(res.Failures, report.Failure{Kind: "tool", Path: file,
						Message: fmt.Sprintf("Rust 编译失败 %s:%d: %s", file, lineNo, truncateText(rec.Message.Message, 240))})
				}
			}
			code := ""
			if rec.Message.Code != nil {
				code = rec.Message.Code.Code
			}
			checkID, ok := rustLintToCheck[code]
			if !ok {
				continue
			}
			pr, selected := byCheck[checkID]
			if !selected {
				continue
			}
			span := clippySpan{}
			foundSpan := false
			for _, sp := range rec.Message.Spans {
				if sp.IsPrimary {
					span = sp
					foundSpan = true
					break
				}
			}
			if !foundSpan && len(rec.Message.Spans) > 0 {
				span = rec.Message.Spans[0]
				foundSpan = true
			}
			if !foundSpan {
				continue
			}
			rel := resolveRustSpanPath(workDir, dir, span.FileName)
			if rel == "" {
				continue
			}
			if isRustTestPath(rel) || !matchedRel[rel] {
				continue
			}
			if data, ok, rerr := safeReadRootFile(root, rel); rerr == nil && ok && rustLineInTestScope(data, span.LineStart) {
				continue
			}
			key := fmt.Sprintf("%s|%s|%d|%d", pr.Rule.ID, rel, span.LineStart, span.ColumnStart)
			if seen[key] {
				continue
			}
			seen[key] = true
			res.Diags = append(res.Diags, rawEngineDiag{RuleID: pr.Rule.ID, Path: rel, Line: span.LineStart, Column: span.ColumnStart, Origin: diagOriginNative})
			runAdded++
		}
		if scanErr := scanner.Err(); scanErr != nil {
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: "读取 cargo clippy 输出失败: " + scanErr.Error(), ReasonCode: "tool_crashed"})
		}
		waitErr := cmd.Wait()
		cancel()
		cleanup()
		if sawNonEmpty && !sawJSON {
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: "cargo clippy 输出不是有效 JSON 协议", ReasonCode: "tool_crashed"})
		}
		stderrText := strings.TrimSpace(stderrBuf.String())
		if runCtx.Err() == context.DeadlineExceeded {
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: "cargo clippy 执行超时", ReasonCode: "tool_timeout"})
		} else if waitErr != nil && !sawError {
			msg := "cargo clippy 执行失败: " + waitErr.Error()
			if stderrText != "" {
				msg += "；stderr: " + truncateText(strings.ReplaceAll(stderrText, "\n", " | "), 400)
			}
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: msg, ReasonCode: "tool_crashed"})
		}
		exitCode := 0
		if waitErr != nil {
			var ee *exec.ExitError
			if errors.As(waitErr, &ee) {
				exitCode = ee.ExitCode()
			} else {
				exitCode = -1
			}
		}
		execEv := report.Execution{
			Tool: "clippy", Operation: "clippy", RequestedMode: mode, ActualMode: "native",
			Entry: tools["cargo"], Files: len(rsFiles),
			StartedAt: runStart.UTC().Format(time.RFC3339Nano), FinishedAt: time.Now().UTC().Format(time.RFC3339Nano),
			DurationMs: time.Since(runStart).Milliseconds(), ExitCode: exitCode, ValidDiagnostics: runAdded,
		}
		if cargoTS, ok := opt.toolSelection("cargo"); ok {
			execEv.ToolVersion, execEv.ToolDigest, execEv.Source = cargoTS.Version, cargoTS.Digest, cargoTS.Source
		}
		if rustSpec != nil && rustSpec.Configured {
			execEv.ToolchainTarget = rustSpec.Target
			if execEv.Source == "" {
				execEv.Source = rustSpec.Provider
			}
			if execEv.ToolVersion == "" {
				execEv.ToolVersion = rustSpec.CargoVersion
			}
		}
		switch {
		case runCtx.Err() == context.DeadlineExceeded:
			execEv.ParseStatus, execEv.FailureCode = "timeout", "tool_timeout"
		case sawNonEmpty && !sawJSON:
			execEv.ParseStatus, execEv.FailureCode = "invalid_json", "tool_crashed"
		case waitErr != nil && !sawError:
			execEv.ParseStatus, execEv.FailureCode = "failed", "tool_crashed"
			if stderrText != "" {
				execEv.Reason = truncateText(strings.ReplaceAll(stderrText, "\n", " | "), 240)
			}
		case sawError:
			execEv.ParseStatus = "diagnostics"
		default:
			execEv.ParseStatus = "ok_json"
		}
		res.Executions = append(res.Executions, execEv)
	}
	res.Evidence = append(res.Evidence, report.Evidence{
		Engine: "rust.diag", Kind: "native", Level: "compiler-diagnostics", Source: "cargo clippy --message-format=json", Native: true, Path: filepath.Base(tools["cargo"]),
	})
	return res
}

// fallbackProbeRustTool 在无上层工具计划时兼容旧入口，按 PATH 探测。
func fallbackProbeRustTool(name string) (ToolSelection, bool) {
	if name == "clippy" {
		p, ok := findSystemTool("clippy")
		if !ok {
			return ToolSelection{}, false
		}
		v, err := probeToolVersion(p)
		if err != nil {
			return ToolSelection{Name: name, Available: false, Reason: err.Error()}, true
		}
		d, _ := fileDigestHex(p)
		return ToolSelection{Name: name, Path: p, Version: v, Digest: d, Selected: v, Available: true, Approved: true}, true
	}
	p, ok := findSystemTool(name)
	if !ok {
		return ToolSelection{}, false
	}
	v, err := probeToolVersion(p)
	if err != nil {
		return ToolSelection{Name: name, Available: false, Reason: err.Error()}, true
	}
	d, _ := fileDigestHex(p)
	return ToolSelection{Name: name, Path: p, Version: v, Digest: d, Selected: v, Available: true, Approved: true}, true
}

// resolveRustSpanPath 将 Clippy 相对隔离副本的路径解析为相对目标根的路径。
func resolveRustSpanPath(workDir, manifestDir, file string) string {
	f := filepath.ToSlash(file)
	var rel string
	if filepath.IsAbs(f) {
		r, err := filepath.Rel(workDir, f)
		if err != nil {
			return ""
		}
		rel = filepath.ToSlash(r)
	} else {
		rel = filepath.ToSlash(filepath.Clean(filepath.FromSlash(f)))
		rel = strings.TrimPrefix(rel, "./")
	}
	if manifestDir != "." && manifestDir != "" {
		rel = path.Join(manifestDir, rel)
	}
	return rel
}

// rustToolchainMismatchForSpec 在配置了隔离工具链时以配置通道为准校验项目约束。
func rustToolchainMismatchForSpec(root, dir, selectedVersion string, spec *RustToolchainSpec) string {
	if spec != nil && spec.Configured && spec.Channel != "" {
		channel := readRustToolchainChannel(root, dir)
		if channel == "" || channel == spec.Channel {
			return ""
		}
		return fmt.Sprintf("项目 rust-toolchain 约束 %s 与配置工具链 %s 不一致", channel, spec.Channel)
	}
	return rustToolchainMismatch(root, dir, selectedVersion)
}

// readRustToolchainChannel 读取 crate 根的 rust-toolchain 通道声明。
func readRustToolchainChannel(root, dir string) string {
	base := root
	if dir != "." && dir != "" {
		base = filepath.Join(root, filepath.FromSlash(dir))
	}
	if data, err := os.ReadFile(filepath.Join(base, "rust-toolchain.toml")); err == nil {
		re := regexp.MustCompile(`(?m)^\s*channel\s*=\s*"([^"]+)"`)
		if m := re.FindStringSubmatch(string(data)); m != nil {
			return strings.TrimSpace(m[1])
		}
	} else if data, err := os.ReadFile(filepath.Join(base, "rust-toolchain")); err == nil {
		return strings.TrimSpace(string(data))
	}
	return ""
}

// rustToolchainMismatch 检查 crate 根 rust-toolchain 约束是否能用当前已批准上游工具链满足。
func rustToolchainMismatch(root, dir, selectedVersion string) string {
	base := root
	if dir != "." && dir != "" {
		base = filepath.Join(root, filepath.FromSlash(dir))
	}
	channel := ""
	if data, err := os.ReadFile(filepath.Join(base, "rust-toolchain.toml")); err == nil {
		re := regexp.MustCompile(`(?m)^\s*channel\s*=\s*"([^"]+)"`)
		if m := re.FindStringSubmatch(string(data)); m != nil {
			channel = strings.TrimSpace(m[1])
		}
	} else if data, err := os.ReadFile(filepath.Join(base, "rust-toolchain")); err == nil {
		channel = strings.TrimSpace(string(data))
	}
	if channel == "" {
		return ""
	}
	// 非上游数字通道（如定制 Xtensa 工具链别名、beta/nightly）不以上游 Clippy 替代。
	upstream := regexp.MustCompile(`^([0-9]+)\.([0-9]+)(\.[0-9]+)?$`)
	m := upstream.FindStringSubmatch(channel)
	if m == nil {
		return "Rust 工具链约束 " + channel + " 非已批准上游稳定版本，不以上游 Clippy 替代"
	}
	if selectedVersion == "" {
		return "无法确认已批准 rustc 版本是否满足工具链约束 " + channel
	}
	sel, err := compat.ExtractVersion(selectedVersion)
	if err != nil {
		return "已批准 rustc 版本输出不可识别，无法验证工具链约束 " + channel
	}
	if fmt.Sprintf("%d", sel.Major) != m[1] || fmt.Sprintf("%d", sel.Minor) != m[2] {
		return fmt.Sprintf("项目 rust-toolchain 约束 %s 与已批准 rustc %s 不匹配", channel, sel.String())
	}
	return ""
}
