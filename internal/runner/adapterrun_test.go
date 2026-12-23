// 本文件验证通用外部适配器协议：请求/响应、协商、失败分类与合成 Rust 语义范围。
package runner

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/factsproto"
)

func adapterTestOpt(mode string) Options {
	t, _ := os.LookupEnv("YOFUT_TEST_ADAPTER_MODE")
	_ = t
	allow := append(config.DefaultEnvironmentAllow(), "YOFUT_TEST_ADAPTER_MODE")
	return Options{
		Root:   ".",
		Config: &config.Config{Execution: config.ExecutionConfig{EnvironmentAllow: allow}},
	}
}

// TestAdapterHelperProcess 作为外部适配器子进程运行，按环境变量返回不同响应。
func TestAdapterHelperProcess(t *testing.T) {
	mode := os.Getenv("YOFUT_TEST_ADAPTER_MODE")
	if mode == "" {
		return
	}
	data, _ := io.ReadAll(os.Stdin)
	var req factsproto.AdapterRequest
	_ = json.Unmarshal(data, &req)
	switch mode {
	case "corrupt":
		_, _ = os.Stdout.WriteString("not-json")
	case "fail":
		resp := factsproto.AdapterResponse{SchemaVersion: 1, ExitCode: 1, ParseStatus: "failed", FailureCode: "tool_crashed", Reason: "合成适配器失败"}
		out, _ := json.Marshal(resp)
		_, _ = os.Stdout.Write(out)
	case "mismatch":
		f := factsproto.New("go")
		f.Adapter = factsproto.Adapter{Name: "rust-semantic", Version: "0.1.0", Protocol: factsproto.ProtocolName}
		f.Toolchain = factsproto.Toolchain{Name: "rustc", Version: "1.90.0", Digest: "sha256:0000000000000000000000000000000000000000000000000000000000000000"}
		f.Context = factsproto.Context{Root: "."}
		f.Capabilities = factsproto.Capabilities{Syntax: "complete"}
		f.Coverage = factsproto.Coverage{DiscoveredFiles: len(req.Files), AnalyzedFiles: len(req.Files)}
		resp := factsproto.AdapterResponse{SchemaVersion: 1, Facts: f, ExitCode: 0, ParseStatus: "ok"}
		out, _ := json.Marshal(resp)
		_, _ = os.Stdout.Write(out)
	case "rust":
		f := factsproto.New("rust")
		f.Adapter = factsproto.Adapter{Name: "rust-semantic", Version: "0.1.0", Protocol: factsproto.ProtocolName}
		f.Toolchain = factsproto.Toolchain{Name: "rustc", Version: "1.90.0", Digest: "sha256:0000000000000000000000000000000000000000000000000000000000000000"}
		f.Context = factsproto.Context{Root: ".", Target: req.Target, Edition: "2021"}
		f.Capabilities = factsproto.Capabilities{
			Syntax: "complete", NativeDiagnostics: "complete", TypeInformation: "complete",
			ResolvedSymbols: "complete", ResolvedCalls: "complete", CallGraph: "partial",
			ConstantEvaluation: "complete", Dataflow: "unavailable",
		}
		f.Coverage = factsproto.Coverage{DiscoveredFiles: len(req.Files), AnalyzedFiles: len(req.Files)}
		f.Symbols = append(f.Symbols,
			factsproto.Symbol{ID: "app::Reader::expect", Name: "expect", Kind: "method", ReceiverType: "app::Reader", Language: "rust"},
			factsproto.Symbol{ID: "core::option::Option::expect", Name: "expect", Kind: "method", ReceiverType: "core::option::Option", Language: "rust"},
		)
		f.Calls = append(f.Calls,
			factsproto.Call{Site: factsproto.Location{Path: "src/lib.rs", Line: 10, Column: 5}, CalleeName: "expect",
				ReceiverType: "app::Reader", Target: factsproto.CallTarget{Status: "resolved", SymbolID: "app::Reader::expect", Source: "local"}},
			factsproto.Call{Site: factsproto.Location{Path: "src/lib.rs", Line: 20, Column: 5}, CalleeName: "expect",
				ReceiverType: "core::option::Option", Target: factsproto.CallTarget{Status: "resolved", SymbolID: "core::option::Option::expect", Source: "stdlib"}},
		)
		f.Normalize()
		resp := factsproto.AdapterResponse{SchemaVersion: 1, Facts: f, ExitCode: 0, ParseStatus: "ok"}
		out, _ := json.Marshal(resp)
		_, _ = os.Stdout.Write(out)
	}
	os.Exit(0)
}

func rustAdapterManifest() factsproto.AdapterManifest {
	return factsproto.AdapterManifest{
		Name: "rust-semantic", Version: "0.1.0", Protocol: factsproto.ProtocolName,
		Languages:    []string{"rust"},
		Capabilities: []string{"syntax.ast", "native.compile_diagnostics", "call.resolved", "receiver.type", "call.graph", "constant.evaluation"},
	}
}

func adapterTestRequest() factsproto.AdapterRequest {
	return factsproto.AdapterRequest{
		SchemaVersion: factsproto.SchemaVersion, WorkspaceRoot: ".", Language: "rust", Target: "xtensa-esp32s3-none-elf",
		Files: []string{"src/lib.rs"}, RequestedCapabilities: []string{"rust.call.resolved", "rust.receiver.type"},
	}
}

func TestRunExternalAdapterSyntheticRustSemantics(t *testing.T) {
	t.Setenv("YOFUT_TEST_ADAPTER_MODE", "rust")
	ts := ToolSelection{Name: "rust-semantic", Path: os.Args[0], Args: []string{"-test.run=TestAdapterHelperProcess"}, Available: true, Approved: true, Version: "0.1.0"}
	res := runExternalAdapter(context.Background(), t.TempDir(), adapterTestOpt("rust"), ts, rustAdapterManifest(), adapterTestRequest())
	if res.Response == nil || res.Response.Facts == nil {
		t.Fatalf("适配器应成功返回事实: %+v", res.Execution)
	}
	f := res.Response.Facts
	if issues := f.Validate(); len(issues) > 0 {
		t.Fatalf("适配器事实无效: %v", issues)
	}
	if f.Language != "rust" || f.Context.Target != "xtensa-esp32s3-none-elf" {
		t.Fatalf("事实语言/上下文异常: %+v %+v", f.Language, f.Context)
	}
	// 自定义 Reader.expect 与标准库 Option.expect 必须可区分。
	byRecv := map[string]string{}
	for _, c := range f.Calls {
		byRecv[c.ReceiverType] = c.Target.SymbolID
	}
	if !strings.Contains(byRecv["app::Reader"], "Reader") || !strings.Contains(byRecv["core::option::Option"], "Option") {
		t.Fatalf("调用目标未按接收者区分: %+v", f.Calls)
	}
	ex := res.Execution
	if ex.ParseStatus != "ok_json" || ex.Adapter != "rust-semantic/0.1.0" || ex.OutputDigest == "" || ex.Capabilities == nil {
		t.Fatalf("执行证据异常: %+v", ex)
	}
	// 能力协商：请求的能力均可被清单声明。
	if missing := factsproto.Negotiate(rustAdapterManifest(), []string{"rust.call.resolved", "rust.receiver.type"}); len(missing) != 0 {
		t.Fatalf("协商不应缺失: %v", missing)
	}
}

func TestRunExternalAdapterNegotiationAndFailures(t *testing.T) {
	root := t.TempDir()
	ts := ToolSelection{Name: "rust-semantic", Path: os.Args[0], Args: []string{"-test.run=TestAdapterHelperProcess"}, Available: true, Approved: true}
	// 能力不足：显式 unsupported，不执行。
	manifest := rustAdapterManifest()
	manifest.Capabilities = []string{"syntax.ast"}
	res := runExternalAdapter(context.Background(), root, adapterTestOpt("rust"), ts, manifest, adapterTestRequest())
	if res.Response != nil || res.Execution.FailureCode != "unsupported" || !strings.Contains(res.Execution.Reason, "rust.call.resolved") {
		t.Fatalf("能力协商失败应显式 unsupported: %+v", res.Execution)
	}
	// 工具未批准：跳过。
	tsBad := ts
	tsBad.Available = false
	tsBad.Reason = "适配器未批准"
	res = runExternalAdapter(context.Background(), root, adapterTestOpt("rust"), tsBad, rustAdapterManifest(), adapterTestRequest())
	if res.Response != nil || res.Execution.ParseStatus != "skipped" || res.Execution.FailureCode != "tool_not_installed" {
		t.Fatalf("未批准适配器应跳过: %+v", res.Execution)
	}
	// 适配器显式失败。
	t.Setenv("YOFUT_TEST_ADAPTER_MODE", "fail")
	res = runExternalAdapter(context.Background(), root, adapterTestOpt("fail"), ts, rustAdapterManifest(), adapterTestRequest())
	if res.Response != nil || res.Execution.FailureCode != "tool_crashed" {
		t.Fatalf("适配器失败应保留分类: %+v", res.Execution)
	}
	// 输出损坏。
	t.Setenv("YOFUT_TEST_ADAPTER_MODE", "corrupt")
	res = runExternalAdapter(context.Background(), root, adapterTestOpt("corrupt"), ts, rustAdapterManifest(), adapterTestRequest())
	if res.Response != nil || res.Execution.FailureCode != "corrupt_output" {
		t.Fatalf("损坏输出应分类: %+v", res.Execution)
	}
	// 语言不匹配。
	t.Setenv("YOFUT_TEST_ADAPTER_MODE", "mismatch")
	res = runExternalAdapter(context.Background(), root, adapterTestOpt("mismatch"), ts, rustAdapterManifest(), adapterTestRequest())
	if res.Response != nil || res.Execution.FailureCode != "protocol_mismatch" {
		t.Fatalf("语言不匹配应拒绝: %+v", res.Execution)
	}
}
