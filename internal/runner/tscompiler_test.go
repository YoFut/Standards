// 本文件验证 TS Compiler API 适配器脚本语法、版本协商、触发条件与事实叠加。
package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/factsproto"
	"github.com/YoFut/Standards/internal/report"
)

func TestTSCompilerAPIScriptSyntax(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("本机无 node，跳过脚本语法检查")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "adapter.js")
	if err := os.WriteFile(p, []byte(tsCompilerAPIScript), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, "--check", p).CombinedOutput()
	if err != nil {
		t.Fatalf("内嵌 JS 适配器语法错误: %v\n%s", err, out)
	}
}

func TestTSSemanticVersionSupported(t *testing.T) {
	for _, v := range []string{"5.9.2", "Version 5.4.5", "6.0.0", "Version 6.1.0-dev"} {
		if ok, reason := tsSemanticVersionSupported(v); !ok {
			t.Fatalf("版本 %q 应受支持: %s", v, reason)
		}
	}
	for _, v := range []string{"7.0.0", "Version 7.0.0-preview", "4.9.5", "unknown"} {
		if ok, reason := tsSemanticVersionSupported(v); ok || reason == "" {
			t.Fatalf("版本 %q 应被拒绝并说明原因", v)
		}
	}
	_, reason := tsSemanticVersionSupported("7.0.0")
	if !strings.Contains(reason, "7.x") && !strings.Contains(reason, "5.x/6.x") {
		t.Fatalf("TS7 拒绝原因应明确: %s", reason)
	}
}

func TestTSSemanticRequired(t *testing.T) {
	rule := func(caps ...string) planRule {
		return planRule{Rule: &catalog.Rule{Requires: caps}}
	}
	if !tsSemanticRequired([]planRule{rule("ts.call.resolved")}) {
		t.Fatal("ts.call.resolved 应触发 TS 语义适配器")
	}
	if !tsSemanticRequired([]planRule{rule("typescript.receiver.type")}) {
		t.Fatal("typescript.receiver.type 应触发 TS 语义适配器")
	}
	if tsSemanticRequired([]planRule{rule("ts.syntax.ast")}) {
		t.Fatal("仅语法能力不应触发语义适配器")
	}
	if tsSemanticRequired([]planRule{rule("go.call.resolved")}) {
		t.Fatal("Go 能力不应触发 TS 适配器")
	}
	if tsSemanticRequired(nil) {
		t.Fatal("无规则不应触发")
	}
}

func TestTSSemanticAdapterVersionGateAndUnavailable(t *testing.T) {
	root := t.TempDir()
	opt := Options{Root: root, ToolSelections: map[string]ToolSelection{
		"typescript": {Name: "typescript", Path: filepath.Join(root, "fake-tsc"), Version: "Version 7.0.0", Available: true, Approved: true},
	}}
	facts, ex := runTSSemanticAdapter(context.Background(), root, opt, []config.File{{Rel: "a.ts"}})
	if facts != nil || ex.ParseStatus != "failed" || ex.FailureCode != "toolchain_mismatch" {
		t.Fatalf("TS7 应显式失败: facts=%v ex=%+v", facts, ex)
	}
	opt2 := Options{Root: root, ToolSelections: map[string]ToolSelection{
		"typescript": {Name: "typescript", Available: false, Reason: "工具未批准"},
	}}
	facts, ex = runTSSemanticAdapter(context.Background(), root, opt2, []config.File{{Rel: "a.ts"}})
	if facts != nil || ex.ParseStatus != "skipped" || ex.FailureCode != "tool_not_installed" || !strings.Contains(ex.Reason, "未批准") {
		t.Fatalf("未批准 TS 应跳过并说明原因: facts=%v ex=%+v", facts, ex)
	}
}

func TestOverlaySemanticFacts(t *testing.T) {
	base := factsproto.New("typescript")
	base.Adapter = factsproto.Adapter{Name: "tsc-native", Version: "1", Protocol: factsproto.ProtocolName}
	base.Toolchain = factsproto.Toolchain{Name: "tsc", Version: "5.9.2", Digest: "sha256:0000000000000000000000000000000000000000000000000000000000000000"}
	base.Context = factsproto.Context{Root: ".", TSVersion: "5.9.2"}
	base.Capabilities = factsproto.Capabilities{
		Syntax: "complete", NativeDiagnostics: "complete", TypeInformation: "unavailable",
		ResolvedSymbols: "unavailable", ResolvedCalls: "unavailable", CallGraph: "unavailable",
		ConstantEvaluation: "unavailable", Dataflow: "unavailable",
	}
	base.Coverage = factsproto.Coverage{DiscoveredFiles: 2, AnalyzedFiles: 2, ExcludedFiles: 0, UnknownFiles: 0}
	sem := factsproto.New("typescript")
	sem.Adapter = factsproto.Adapter{Name: "ts-compiler-api", Version: "5.9.2", Protocol: factsproto.ProtocolName}
	sem.Toolchain = factsproto.Toolchain{Name: "typescript", Version: "5.9.2", Digest: "sha256:0000000000000000000000000000000000000000000000000000000000000000"}
	sem.Context = factsproto.Context{Root: ".", TSVersion: "5.9.2", NodeVersion: "v22.1.0", ConfigDigest: "sha256:abc"}
	sem.Capabilities = factsproto.Capabilities{
		Syntax: "complete", NativeDiagnostics: "complete", TypeInformation: "complete",
		ResolvedSymbols: "complete", ResolvedCalls: "complete", CallGraph: "partial",
		ConstantEvaluation: "complete", Dataflow: "unavailable",
	}
	sem.Coverage = factsproto.Coverage{DiscoveredFiles: 2, AnalyzedFiles: 2, ExcludedFiles: 0, UnknownFiles: 0}
	sem.Calls = append(sem.Calls, factsproto.Call{
		Site: factsproto.Location{Path: "src/a.ts", Line: 1, Column: 1}, CalleeName: "foo",
		Target: factsproto.CallTarget{Status: "resolved", SymbolID: "foo"},
	})
	sem.UnknownEdges = append(sem.UnknownEdges, factsproto.UnknownEdge{
		Kind: "dynamic_dispatch", Site: factsproto.Location{Path: "src/a.ts", Line: 2, Column: 1}, Detail: "cb",
	})
	sem.Symbols = append(sem.Symbols, factsproto.Symbol{ID: "foo", Name: "foo", Kind: "function"})
	merged := overlaySemanticFacts(base, sem)
	if merged == nil {
		t.Fatal("叠加结果为空")
	}
	if merged.Capabilities.ResolvedCalls != "complete" || merged.Capabilities.TypeInformation != "complete" || merged.Capabilities.CallGraph != "partial" {
		t.Fatalf("语义能力未正确叠加: %+v", merged.Capabilities)
	}
	if merged.Context.NodeVersion != "v22.1.0" || merged.Context.ConfigDigest == "" {
		t.Fatalf("上下文未叠加: %+v", merged.Context)
	}
	if len(merged.Calls) != 1 || len(merged.UnknownEdges) != 1 || len(merged.Symbols) != 1 {
		t.Fatalf("事实未合并: calls=%d unknown=%d symbols=%d", len(merged.Calls), len(merged.UnknownEdges), len(merged.Symbols))
	}
	if issues := merged.Validate(); len(issues) > 0 {
		t.Fatalf("叠加后事实无效: %v", issues)
	}
	_ = report.Execution{Adapter: "ts-compiler-api"}
}
