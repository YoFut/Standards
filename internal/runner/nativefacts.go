// 本文件为 Rust/C/C++/TypeScript 原生诊断引擎产出统一事实协议记录与执行上下文摘要。
package runner

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/factsproto"
	"github.com/YoFut/Standards/internal/progress"
	"github.com/YoFut/Standards/internal/report"
)

// enrichNativeFacts 在引擎执行后补充事实协议记录与执行证据元数据；已有事实（如 Go）保持不变。
func enrichNativeFacts(engineName, root string, opt Options, matched []config.File, out *engineResult, rules ...planRule) {
	if out == nil || out.Facts != nil {
		return
	}
	var facts *factsproto.Facts
	switch engineName {
	case "rust.diag":
		facts = buildRustFacts(root, opt, matched, out)
	case "c.ast":
		facts = buildCFacts(root, opt, matched, out)
		if facts != nil && clangSemanticRequired(rules) {
			emitProgress(opt, progress.Event{Phase: "engine", Engine: engineName, Message: "Clang AST 语义事实分析", LocalDone: 0, LocalTotal: 1, Unit: "steps"})
			sem, ex := runClangASTAdapter(context.Background(), root, opt, matched)
			emitProgress(opt, progress.Event{Phase: "engine", Engine: engineName, Message: "Clang AST 语义事实分析", LocalDone: 1, LocalTotal: 1, Unit: "steps"})
			out.Executions = append(out.Executions, ex)
			if sem != nil {
				facts = overlaySemanticFacts(facts, sem)
			} else {
				facts.UnknownEdges = append(facts.UnknownEdges, factsproto.UnknownEdge{
					Kind: "tool_limit", Site: factsproto.Location{Path: "."},
					Detail: "Clang AST 语义适配器未产生事实: " + ex.FailureCode + " " + ex.Reason,
				})
			}
		}
	case "js.ast":
		facts = buildJSFacts(root, opt, matched, out)
		if facts != nil && tsSemanticRequired(rules) {
			emitProgress(opt, progress.Event{Phase: "engine", Engine: engineName, Message: "TypeScript Compiler API 分析", LocalDone: 0, LocalTotal: 1, Unit: "steps"})
			sem, ex := runTSSemanticAdapter(context.Background(), root, opt, matched)
			emitProgress(opt, progress.Event{Phase: "engine", Engine: engineName, Message: "TypeScript Compiler API 分析", LocalDone: 1, LocalTotal: 1, Unit: "steps"})
			out.Executions = append(out.Executions, ex)
			if sem != nil {
				facts = overlaySemanticFacts(facts, sem)
			} else {
				facts.UnknownEdges = append(facts.UnknownEdges, factsproto.UnknownEdge{
					Kind: "tool_limit", Site: factsproto.Location{Path: "."},
					Detail: "TS Compiler API 语义适配器未产生事实: " + ex.FailureCode + " " + ex.Reason,
				})
			}
		}
	default:
		return
	}
	if facts == nil {
		return
	}
	facts.Normalize()
	out.Facts = facts
	digests := factsContextDigests(facts)
	caps := factsCapabilityMap(facts)
	sum := facts.Digest()
	for i := range out.Executions {
		ex := &out.Executions[i]
		if ex.Adapter == "" {
			ex.Adapter = facts.Adapter.Name
		}
		if ex.OutputDigest == "" {
			ex.OutputDigest = sum
		}
		if ex.ContextDigests == nil && digests != nil {
			ex.ContextDigests = digests
		}
		if ex.Capabilities == nil && caps != nil {
			ex.Capabilities = caps
		}
	}
}

// nativeRunState 汇总指定操作的原生执行结果状态。
func nativeRunState(out *engineResult, ops ...string) (ran bool, ok bool, failed bool) {
	for _, ex := range out.Executions {
		if ex.ActualMode != "native" {
			continue
		}
		match := len(ops) == 0
		for _, op := range ops {
			if ex.Operation == op {
				match = true
				break
			}
		}
		if !match {
			continue
		}
		if ex.ParseStatus == "skipped" || ex.ParseStatus == "deferred" {
			continue
		}
		ran = true
		switch ex.ParseStatus {
		case "ok", "ok_json", "ok_zero", "ok_zero_diagnostics", "diagnostics", "passed", "findings", "partial_failure":
			ok = true
		default:
			failed = true
		}
	}
	return ran, ok, failed
}

func firstExec(out *engineResult, tool string, native bool) (report.Execution, bool) {
	for _, ex := range out.Executions {
		if ex.Tool != tool {
			continue
		}
		if native && ex.ActualMode != "native" {
			continue
		}
		return ex, true
	}
	// 回退：任一原生执行。
	for _, ex := range out.Executions {
		if ex.ActualMode == "native" {
			return ex, true
		}
	}
	return report.Execution{}, false
}

func fileCountByExt(files []config.File, exts ...string) int {
	want := map[string]bool{}
	for _, e := range exts {
		want[e] = true
	}
	n := 0
	for _, f := range files {
		if want[strings.ToLower(filepath.Ext(f.Rel))] {
			n++
		}
	}
	return n
}

// buildRustFacts 从 rust.diag 执行记录构造事实：上下文/能力/覆盖如实标记 L2 边界。
func buildRustFacts(root string, opt Options, matched []config.File, out *engineResult) *factsproto.Facts {
	f := factsproto.New("rust")
	f.Adapter = factsproto.Adapter{Name: "cargo-clippy", Version: "1.0.0", Protocol: factsproto.ProtocolName}
	ex, hasEx := firstExec(out, "clippy", true)
	toolchain := factsproto.Toolchain{Name: "cargo", Version: "unknown", Digest: "builtin:cargo-clippy", Source: "builtin"}
	if hasEx {
		toolchain.Version = ex.ToolVersion
		if toolchain.Version == "" {
			toolchain.Version = "unknown"
		}
		if ex.ToolDigest != "" {
			toolchain.Digest = ex.ToolDigest
		}
		toolchain.Path = ex.Entry
		toolchain.Source = ex.Source
	}
	if opt.Rust != nil && opt.Rust.Configured {
		if opt.Rust.CargoVersion != "" {
			toolchain.Version = opt.Rust.CargoVersion
		}
		if opt.Rust.RustcVersion != "" {
			toolchain.RawVersion = "rustc " + opt.Rust.RustcVersion
		}
		if opt.Rust.Channel != "" {
			toolchain.Source = "channel:" + opt.Rust.Channel
		}
	}
	f.Toolchain = toolchain
	edition := ""
	if m := regexp.MustCompile(`(?m)^\s*edition\s*=\s*"([^"]+)"`).FindStringSubmatch(readTextFile(filepath.Join(root, "Cargo.toml"))); m != nil {
		edition = m[1]
	}
	target := ""
	if opt.Rust != nil {
		target = opt.Rust.Target
	}
	if target == "" && hasEx {
		target = ex.ToolchainTarget
	}
	configDigest := hashFiles(filepath.Join(root, "Cargo.toml"), filepath.Join(root, "Cargo.lock"),
		filepath.Join(root, "rust-toolchain.toml"), filepath.Join(root, ".cargo", "config.toml"))
	f.Context = factsproto.Context{
		Root: ".", Target: target, Edition: edition, ConfigDigest: configDigest,
		Ext: map[string]any{"ext.rust.channel": optRustChannel(opt)},
	}
	if len(f.Context.Ext) == 0 || f.Context.Ext["ext.rust.channel"] == "" {
		delete(f.Context.Ext, "ext.rust.channel")
	}
	rsCount := fileCountByExt(matched, ".rs")
	ran, ok, failed := nativeRunState(out, "clippy")
	syntax := string(factsproto.StatusPartial)
	native := string(factsproto.StatusUnavailable)
	if ok {
		syntax = string(factsproto.StatusComplete)
		native = string(factsproto.StatusComplete)
	} else if failed {
		native = string(factsproto.StatusFailed)
	} else if !ran {
		native = string(factsproto.StatusUnavailable)
	}
	// 显式 L1 能力兜底：引擎始终执行词法分析。
	if syntax == string(factsproto.StatusUnavailable) {
		syntax = string(factsproto.StatusPartial)
	}
	f.Coverage = factsproto.Coverage{DiscoveredFiles: rsCount, AnalyzedFiles: rsCount}
	f.Capabilities = factsproto.Capabilities{
		Syntax:             syntax,
		NativeDiagnostics:  native,
		TypeInformation:    string(factsproto.StatusUnavailable),
		ResolvedSymbols:    string(factsproto.StatusUnavailable),
		ResolvedCalls:      string(factsproto.StatusUnavailable),
		CallGraph:          string(factsproto.StatusUnavailable),
		ConstantEvaluation: string(factsproto.StatusUnavailable),
		Dataflow:           string(factsproto.StatusUnavailable),
	}
	if !ok {
		f.UnknownEdges = append(f.UnknownEdges, factsproto.UnknownEdge{
			Kind: "tool_limit", Site: factsproto.Location{Path: "."},
			Detail: "Rust 原生诊断未完整执行；方法解析/类型/常量求值能力不可用，需要语义适配器",
		})
	}
	return f
}

func optRustChannel(opt Options) string {
	if opt.Rust != nil {
		return opt.Rust.Channel
	}
	return ""
}

func readTextFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

// buildCFacts 从 c.ast 执行记录构造目标编译器上下文与能力事实。
func buildCFacts(root string, opt Options, matched []config.File, out *engineResult) *factsproto.Facts {
	lang := "c"
	if fileCountByExt(matched, ".cpp", ".cc", ".cxx", ".hpp", ".hh") > 0 {
		lang = "cpp"
	}
	f := factsproto.New(lang)
	f.Adapter = factsproto.Adapter{Name: "gcc-syntax-only", Version: "1.0.0", Protocol: factsproto.ProtocolName}
	ex, hasEx := firstExec(out, "gcc", true)
	toolchain := factsproto.Toolchain{Name: "gcc", Version: "unknown", Digest: "builtin:gcc-syntax", Source: "builtin"}
	if hasEx {
		toolchain.Version = ex.ToolVersion
		if toolchain.Version == "" {
			toolchain.Version = "unknown"
		}
		if ex.ToolDigest != "" {
			toolchain.Digest = ex.ToolDigest
		}
		toolchain.Path = ex.Entry
		toolchain.Source = ex.Source
	}
	f.Toolchain = toolchain
	ctx := factsproto.Context{Root: "."}
	if hasEx {
		ctx.Target = ex.ToolchainTarget
		ctx.Compiler = ex.Tool
		ctx.DefinesDigest = digestStrings(ex.Macros)
		ctx.IncludeDigest = digestStrings(ex.Includes)
		ctx.ArgumentsDigest = digestStrings(ex.Args)
		for _, a := range ex.Args {
			if strings.HasPrefix(a, "-std=") {
				ctx.Standard = strings.TrimPrefix(a, "-std=")
			}
		}
	}
	if opt.PIO != nil && opt.PIO.Primary != nil {
		p := opt.PIO.Primary
		ctx.Environment = p.Name
		if ctx.Target == "" {
			ctx.Target = p.ToolchainPrefix
		}
		if ctx.Standard == "" && p.Architecture != "" {
			ctx.Ext = map[string]any{"ext.c.architecture": p.Architecture, "ext.c.mcu": p.MCU}
		}
	}
	cfgFiles := []string{filepath.Join(root, "compile_commands.json"), filepath.Join(root, "platformio.ini")}
	if opt.PIO != nil {
		for _, env := range opt.PIO.Envs {
			if env.BoardJSON != "" {
				cfgFiles = append(cfgFiles, env.BoardJSON)
			}
		}
	}
	ctx.ConfigDigest = hashFiles(cfgFiles...)
	ctx.SDKDigest = hashFiles(cfgFiles...)
	f.Context = ctx

	cCount := fileCountByExt(matched, ".c", ".cc", ".cpp", ".cxx", ".h", ".hpp", ".hh")
	gccTU := fileCountByExt(matched, ".c", ".cc", ".cpp", ".cxx")
	ran, ok, failed := nativeRunState(out, "syntax")
	// GCC 只提供原生诊断与目标上下文；规则可用的 AST/数组边界事实来自 Clang 等适配器。
	syntax := string(factsproto.StatusPartial)
	native := string(factsproto.StatusUnavailable)
	if ok {
		native = string(factsproto.StatusComplete)
	} else if failed {
		native = string(factsproto.StatusFailed)
	}
	analyzed := cCount
	unknown := 0
	var reasons []string
	if cCount > 0 && gccTU > 0 && modeIsNonBasic(opt) && !ran {
		unknown = gccTU
		if unknown > cCount {
			unknown = cCount
		}
		analyzed = cCount - unknown
		reasons = append(reasons, "目标编译工具未执行，部分翻译单元缺少编译上下文")
	}
	cov := factsproto.Coverage{DiscoveredFiles: cCount, AnalyzedFiles: analyzed, ExcludedFiles: 0, UnknownFiles: unknown, UnknownReasons: reasons}
	f.Coverage = cov
	f.Capabilities = factsproto.Capabilities{
		Syntax:             syntax,
		NativeDiagnostics:  native,
		TypeInformation:    string(factsproto.StatusUnavailable),
		ResolvedSymbols:    string(factsproto.StatusUnavailable),
		ResolvedCalls:      string(factsproto.StatusUnavailable),
		CallGraph:          string(factsproto.StatusUnavailable),
		ConstantEvaluation: string(factsproto.StatusUnavailable),
		Dataflow:           string(factsproto.StatusUnavailable),
	}
	if unknown > 0 || !ok {
		f.UnknownEdges = append(f.UnknownEdges, factsproto.UnknownEdge{
			Kind: "tool_limit", Site: factsproto.Location{Path: "."},
			Detail: "目标编译器诊断未完整覆盖；常量求值与数组边界能力不可用，需 Clang AST/目标 GCC 语义能力",
		})
	}
	return f
}

func digestStrings(items []string) string {
	if len(items) == 0 {
		return ""
	}
	cp := append([]string{}, items...)
	sort.Strings(cp)
	return sha256Hex(cp...)
}

func modeIsNonBasic(opt Options) bool {
	return opt.analysisMode() != "basic"
}

// buildJSFacts 从 js.ast 执行记录构造 TypeScript/JavaScript 上下文与能力事实。
func buildJSFacts(root string, opt Options, matched []config.File, out *engineResult) *factsproto.Facts {
	lang := "javascript"
	if fileCountByExt(matched, ".ts", ".tsx", ".mts", ".cts", ".vue") > 0 {
		lang = "typescript"
	}
	f := factsproto.New(lang)
	f.Adapter = factsproto.Adapter{Name: "tsc-native", Version: "1.0.0", Protocol: factsproto.ProtocolName}
	tsEx, hasTS := firstExec(out, "typescript", true)
	vueEx, hasVue := firstExec(out, "vue", true)
	toolchain := factsproto.Toolchain{Name: "tsc", Version: "unknown", Digest: "builtin:tsc-native", Source: "builtin"}
	if hasTS {
		toolchain.Version = tsEx.ToolVersion
		if toolchain.Version == "" {
			toolchain.Version = "unknown"
		}
		if tsEx.ToolDigest != "" {
			toolchain.Digest = tsEx.ToolDigest
		}
		toolchain.Path = tsEx.Entry
		toolchain.Source = tsEx.Source
	}
	if hasTS && lang == "javascript" {
		lang = "typescript"
		f.Language = "typescript"
	}
	f.Toolchain = toolchain
	ctx := factsproto.Context{Root: ".", ConfigDigest: hashFiles(
		filepath.Join(root, "tsconfig.json"), filepath.Join(root, "jsconfig.json"),
		filepath.Join(root, "package.json"), filepath.Join(root, "package-lock.json"),
		filepath.Join(root, "pnpm-lock.yaml"), filepath.Join(root, "yarn.lock"))}
	ctx.TSConfigDigest = hashFiles(filepath.Join(root, "tsconfig.json"), filepath.Join(root, "jsconfig.json"))
	if hasTS {
		ctx.TSVersion = tsEx.ToolVersion
	}
	if hasVue {
		ctx.VueTSCVersion = vueEx.ToolVersion
	}
	for _, c := range out.Capabilities {
		if c.Tool == "node" && c.Version != "" {
			ctx.NodeVersion = c.Version
		}
	}
	f.Context = ctx
	jsCount := fileCountByExt(matched, ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts", ".vue")
	if jsCount == 0 {
		jsCount = len(matched)
	}
	ran, ok, failed := nativeRunState(out, "typecheck")
	syntax := string(factsproto.StatusPartial)
	native := string(factsproto.StatusUnavailable)
	if ok {
		syntax = string(factsproto.StatusComplete)
		native = string(factsproto.StatusComplete)
	} else if failed {
		native = string(factsproto.StatusFailed)
	}
	_ = ran
	f.Coverage = factsproto.Coverage{DiscoveredFiles: jsCount, AnalyzedFiles: jsCount}
	f.Capabilities = factsproto.Capabilities{
		Syntax:             syntax,
		NativeDiagnostics:  native,
		TypeInformation:    string(factsproto.StatusUnavailable),
		ResolvedSymbols:    string(factsproto.StatusUnavailable),
		ResolvedCalls:      string(factsproto.StatusUnavailable),
		CallGraph:          string(factsproto.StatusUnavailable),
		ConstantEvaluation: string(factsproto.StatusUnavailable),
		Dataflow:           string(factsproto.StatusUnavailable),
	}
	if !ok {
		f.UnknownEdges = append(f.UnknownEdges, factsproto.UnknownEdge{
			Kind: "tool_limit", Site: factsproto.Location{Path: "."},
			Detail: "TypeScript 原生诊断未完整执行；类型/符号/调用目标能力不可用，需要 Compiler API 适配器",
		})
	}
	return f
}
