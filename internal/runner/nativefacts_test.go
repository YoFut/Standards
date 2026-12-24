// 本文件验证 Rust/C/C++/TypeScript 原生诊断事实、上下文摘要与能力边界。
package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/factsproto"
	"github.com/YoFut/Standards/internal/report"
)

func writeNativeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBuildRustFactsNativeClippy(t *testing.T) {
	root := t.TempDir()
	writeNativeFile(t, root, "Cargo.toml", "[package]\nname = \"demo\"\nedition = \"2021\"\n")
	out := &engineResult{Executions: []report.Execution{{
		Tool: "clippy", Operation: "clippy", ActualMode: "native", ParseStatus: "ok_json",
		ToolVersion: "0.1.90", ToolDigest: "sha256:0000000000000000000000000000000000000000000000000000000000000000",
		ToolchainTarget: "xtensa-esp32s3-none-elf", Entry: "cargo",
	}}}
	opt := Options{Rust: &RustToolchainSpec{Configured: true, Target: "xtensa-esp32s3-none-elf", Channel: "custom-alias", CargoVersion: "1.90.0", RustcVersion: "1.90.0"}}
	f := buildRustFacts(root, opt, []config.File{{Rel: "src/lib.rs"}}, out)
	if issues := f.Validate(); len(issues) > 0 {
		t.Fatalf("事实无效: %v", issues)
	}
	if f.Language != "rust" || f.Adapter.Name != "cargo-clippy" {
		t.Fatalf("适配器身份异常: %+v", f.Adapter)
	}
	if f.Context.Edition != "2021" || f.Context.Target != "xtensa-esp32s3-none-elf" || f.Context.ConfigDigest == "" {
		t.Fatalf("Rust 上下文不完整: %+v", f.Context)
	}
	if f.Capabilities.NativeDiagnostics != "complete" || f.Capabilities.TypeInformation != "unavailable" || f.Capabilities.ResolvedCalls != "unavailable" {
		t.Fatalf("Rust 能力边界异常: %+v", f.Capabilities)
	}
	if f.Coverage.DiscoveredFiles != 1 || f.Coverage.AnalyzedFiles != 1 {
		t.Fatalf("覆盖统计异常: %+v", f.Coverage)
	}
	if f.Toolchain.RawVersion != "rustc 1.90.0" || f.Toolchain.Version != "1.90.0" {
		t.Fatalf("工具链身份异常: %+v", f.Toolchain)
	}
}

func TestBuildRustFactsWithoutNativeIsHonest(t *testing.T) {
	root := t.TempDir()
	out := &engineResult{Executions: []report.Execution{{Tool: "clippy", Operation: "clippy", ActualMode: "native", ParseStatus: "skipped", Reason: "未批准"}}}
	f := buildRustFacts(root, Options{}, []config.File{{Rel: "src/lib.rs"}}, out)
	if f.Capabilities.NativeDiagnostics != "unavailable" {
		t.Fatalf("未执行原生诊断应为 unavailable: %+v", f.Capabilities)
	}
	if len(f.UnknownEdges) == 0 || f.UnknownEdges[0].Kind != "tool_limit" {
		t.Fatalf("应记录能力缺口: %+v", f.UnknownEdges)
	}
}

func TestBuildCFactsTargetContextAndCoverage(t *testing.T) {
	root := t.TempDir()
	writeNativeFile(t, root, "compile_commands.json", "[]")
	writeNativeFile(t, root, "platformio.ini", "[env:app]\nplatform = espressif32\nboard = esp32-s3-devkitc-1\n")
	out := &engineResult{Executions: []report.Execution{{
		Tool: "gcc", Operation: "syntax", ActualMode: "native", ParseStatus: "diagnostics",
		ToolVersion: "xtensa-gcc 12.2", ToolDigest: "sha256:1111111111111111111111111111111111111111111111111111111111111111",
		ToolchainTarget: "xtensa-esp32s3-elf", Entry: "xtensa-esp32s3-elf-gcc",
		Args: []string{"-std=gnu++17", "-DFOO=1", "-Iinclude"}, Includes: []string{"include"}, Macros: []string{"-DFOO=1"},
	}}}
	opt := Options{Config: &config.Config{}, PIO: &PIOInfo{Primary: &PIOEnv{Name: "app", ToolchainPrefix: "xtensa-esp32s3-elf", MCU: "esp32s3", Architecture: "xtensa"}}}
	matched := []config.File{{Rel: "src/main.cpp"}}
	f := buildCFacts(root, opt, matched, out)
	if issues := f.Validate(); len(issues) > 0 {
		t.Fatalf("事实无效: %v", issues)
	}
	if f.Language != "cpp" || f.Context.Target != "xtensa-esp32s3-elf" || f.Context.Standard != "gnu++17" || f.Context.Environment != "app" {
		t.Fatalf("C/C++ 上下文异常: %+v", f.Context)
	}
	if f.Context.DefinesDigest == "" || f.Context.IncludeDigest == "" || f.Context.ArgumentsDigest == "" || f.Context.ConfigDigest == "" {
		t.Fatalf("上下文摘要缺失: %+v", f.Context)
	}
	if f.Capabilities.NativeDiagnostics != "complete" || f.Capabilities.ConstantEvaluation != "unavailable" || f.Capabilities.TypeInformation != "unavailable" {
		t.Fatalf("C/C++ 能力边界异常: %+v", f.Capabilities)
	}
	ev := evidenceFromEngine("c.ast", opt, *out)
	// 使用事实覆盖：目标上下文完整，常量求值仍不可用。
	ev2 := evidenceFromEngine("c.ast", opt, engineResult{Facts: f})
	_ = ev
	st, _ := capabilityStatusFromEvidence("cpp.target_context", ev2)
	if st != "complete" {
		t.Fatalf("目标上下文应完整: %s", st)
	}
	st, _ = capabilityStatusFromEvidence("cpp.array.bound_kind", ev2)
	if st != "unavailable" {
		t.Fatalf("数组边界能力应不可用: %s", st)
	}
}

func TestBuildCFactsMissingTargetToolCoverageGap(t *testing.T) {
	root := t.TempDir()
	out := &engineResult{Executions: []report.Execution{{Tool: "gcc", Operation: "syntax", ActualMode: "native", ParseStatus: "skipped", Reason: "缺少交叉工具"}}}
	opt := Options{Config: &config.Config{Execution: config.ExecutionConfig{}}, AnalysisMode: "auto"}
	f := buildCFacts(root, opt, []config.File{{Rel: "src/main.c"}, {Rel: "src/util.c"}}, out)
	if f.Coverage.UnknownFiles != 2 || f.Coverage.AnalyzedFiles != 0 || len(f.Coverage.UnknownReasons) == 0 {
		t.Fatalf("缺少目标工具应计入覆盖缺口: %+v", f.Coverage)
	}
	if f.Capabilities.NativeDiagnostics != "unavailable" {
		t.Fatalf("未执行诊断不得声称可用: %+v", f.Capabilities)
	}
}

func TestBuildJSFactsContextAndCapabilities(t *testing.T) {
	root := t.TempDir()
	writeNativeFile(t, root, "tsconfig.json", `{"compilerOptions":{"strict":true}}`)
	writeNativeFile(t, root, "package.json", `{"devDependencies":{"typescript":"5.9.2"}}`)
	out := &engineResult{
		Executions: []report.Execution{{
			Tool: "typescript", Operation: "typecheck", ActualMode: "native", ParseStatus: "ok_zero",
			ToolVersion: "5.9.2", ToolDigest: "sha256:2222222222222222222222222222222222222222222222222222222222222222",
			Entry: "node_modules/typescript/bin/tsc",
		}},
		Capabilities: []report.Capability{{Tool: "node", Name: "version/esm", Available: true, Version: "v22.1.0"}},
	}
	f := buildJSFacts(root, Options{}, []config.File{{Rel: "src/app.tsx"}}, out)
	if issues := f.Validate(); len(issues) > 0 {
		t.Fatalf("事实无效: %v", issues)
	}
	if f.Language != "typescript" || f.Context.TSVersion != "5.9.2" || f.Context.NodeVersion != "v22.1.0" || f.Context.ConfigDigest == "" || f.Context.TSConfigDigest == "" {
		t.Fatalf("TS 上下文异常: %+v", f.Context)
	}
	if f.Capabilities.NativeDiagnostics != "complete" || f.Capabilities.TypeInformation != "unavailable" || f.Capabilities.ResolvedCalls != "unavailable" {
		t.Fatalf("TS 能力边界异常: %+v", f.Capabilities)
	}
}

func TestBuildJSFactsWithoutNative(t *testing.T) {
	root := t.TempDir()
	out := &engineResult{Executions: []report.Execution{{Tool: "typescript", Operation: "typecheck", ActualMode: "basic", ParseStatus: "skipped", FailureCode: "tool_not_installed"}}}
	f := buildJSFacts(root, Options{}, []config.File{{Rel: "src/app.ts"}}, out)
	if f.Capabilities.NativeDiagnostics != "unavailable" || len(f.UnknownEdges) == 0 {
		t.Fatalf("未执行 TS 原生诊断应诚实标记: %+v %+v", f.Capabilities, f.UnknownEdges)
	}
}

func TestEnrichNativeFactsAttachesExecutionMetadata(t *testing.T) {
	root := t.TempDir()
	writeNativeFile(t, root, "tsconfig.json", `{"compilerOptions":{}}`)
	out := &engineResult{Executions: []report.Execution{{
		Tool: "typescript", Operation: "typecheck", ActualMode: "native", ParseStatus: "ok_zero", ToolVersion: "5.9.2",
	}}}
	enrichNativeFacts("js.ast", root, Options{}, []config.File{{Rel: "src/app.ts"}}, out)
	if out.Facts == nil || out.Facts.Language != "typescript" {
		t.Fatalf("应附加事实: %+v", out.Facts)
	}
	ex := out.Executions[0]
	if ex.Adapter != "tsc-native" || ex.OutputDigest == "" || ex.ContextDigests == nil || ex.Capabilities == nil {
		t.Fatalf("执行证据元数据缺失: %+v", ex)
	}
	if ex.Capabilities["nativeDiagnostics"] != "complete" {
		t.Fatalf("执行能力快照异常: %+v", ex.Capabilities)
	}
	// 已有事实（如 Go）不得被覆盖。
	goFacts := factsproto.New("go")
	out2 := &engineResult{Facts: goFacts}
	enrichNativeFacts("js.ast", root, Options{}, nil, out2)
	if out2.Facts != goFacts {
		t.Fatalf("已有事实不应被覆盖")
	}
}

func TestEvidenceFromEngineUsesNativeFacts(t *testing.T) {
	root := t.TempDir()
	out := &engineResult{Executions: []report.Execution{{
		Tool: "clippy", Operation: "clippy", ActualMode: "native", ParseStatus: "ok_json",
		ToolVersion: "1.90.0", ToolDigest: "sha256:0000000000000000000000000000000000000000000000000000000000000000",
		ToolchainTarget: "x86_64-unknown-linux-gnu",
	}}}
	enrichNativeFacts("rust.diag", root, Options{}, []config.File{{Rel: "src/lib.rs"}}, out)
	ev := evidenceFromEngine("rust.diag", Options{}, *out)
	st, _ := capabilityStatusFromEvidence("rust.native.compile_diagnostics", ev)
	if st != "complete" {
		t.Fatalf("Rust 原生诊断能力应完整: %s", st)
	}
	st, _ = capabilityStatusFromEvidence("rust.call.resolved", ev)
	if st == "complete" {
		t.Fatalf("Rust 无调用解析能力，不得声称完整: %s", st)
	}
	if ev.Coverage == nil || ev.Coverage.AnalyzedFiles != 1 {
		t.Fatalf("应带出覆盖摘要: %+v", ev.Coverage)
	}
	_ = strings.TrimSpace("")
}
