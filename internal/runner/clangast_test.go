// 本文件验证 Clang AST 数组边界事实解析（定长/运行时/未知）与适配器可用性边界。
package runner

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/factsproto"
)

func TestParseClangASTArrayBounds(t *testing.T) {
	root := t.TempDir()
	absMain := filepath.ToSlash(filepath.Join(root, "src", "main.cpp"))
	ast := `{
	  "kind": "TranslationUnitDecl",
	  "loc": {"file": "` + absMain + `"},
	  "inner": [
	    {"kind": "VarDecl", "name": "buf", "loc": {"file": "` + absMain + `", "line": 4, "col": 5},
	     "type": {"qualType": "unsigned char[256]"},
	     "inner": [{"kind": "ConstantArrayType", "value": "256"}]},
	    {"kind": "VarDecl", "name": "dyn", "loc": {"line": 5, "col": 5},
	     "type": {"qualType": "unsigned char[n]"},
	     "inner": [{"kind": "VariableArrayType"}]},
	    {"kind": "VarDecl", "name": "mystery", "loc": {"line": 6, "col": 5},
	     "type": {"qualType": "T[UNKNOWN]"}},
	    {"kind": "FunctionDecl", "name": "f", "loc": {"line": 8}, "inner": [
	      {"kind": "VarDecl", "name": "field", "loc": {"line": 9, "col": 3},
	       "type": {"qualType": "int[16]"},
	       "inner": [{"kind": "ConstantArrayType", "value": "16"}]}
	    ]},
	    {"kind": "VarDecl", "name": "outside", "loc": {"file": "/usr/include/outside.h", "line": 1},
	     "type": {"qualType": "int[4]"},
	     "inner": [{"kind": "ConstantArrayType", "value": "4"}]}
	  ]
	}`
	types, err := parseClangASTTypes([]byte(ast), root)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(types) != 4 {
		t.Fatalf("应提取 4 个数组事实（排除项目外文件）: %+v", types)
	}
	byName := map[string]factsproto.TypeFact{}
	for _, tf := range types {
		byName[tf.Expression] = tf
		if tf.Path != "src/main.cpp" {
			t.Fatalf("相对路径解析异常: %+v", tf)
		}
	}
	if b := byName["buf"]; b.BoundKind != "compile_time_constant" || b.Value == nil || *b.Value != 256 || b.Line != 4 {
		t.Fatalf("constexpr 定长数组事实异常: %+v", b)
	}
	if d := byName["dyn"]; d.BoundKind != "runtime_value" || d.Line != 5 {
		t.Fatalf("VLA 事实异常: %+v", d)
	}
	if m := byName["mystery"]; m.BoundKind != "unknown" {
		t.Fatalf("无法判定边界应为 unknown: %+v", m)
	}
	if f := byName["field"]; f.BoundKind != "compile_time_constant" || f.Value == nil || *f.Value != 16 {
		t.Fatalf("嵌套声明事实异常: %+v", f)
	}
	// 汇总与事实协议校验。
	facts := factsproto.New("cpp")
	facts.Types = types
	constant, runtime, unknown := clangTypesSummary(facts)
	if constant != 2 || runtime != 1 || unknown != 1 {
		t.Fatalf("边界统计异常: %d/%d/%d", constant, runtime, unknown)
	}
}

func TestParseClangASTRejectsCorruptJSON(t *testing.T) {
	if _, err := parseClangASTTypes([]byte("{not json"), t.TempDir()); err == nil {
		t.Fatal("损坏 AST JSON 应失败")
	}
}

func TestClangSemanticRequired(t *testing.T) {
	rule := func(caps ...string) planRule {
		return planRule{Rule: &catalog.Rule{Requires: caps}}
	}
	if !clangSemanticRequired([]planRule{rule("cpp.array.bound_kind")}) {
		t.Fatal("cpp.array.bound_kind 应触发 Clang AST")
	}
	if !clangSemanticRequired([]planRule{rule("cpp.constant_evaluation")}) {
		t.Fatal("cpp.constant_evaluation 应触发 Clang AST")
	}
	if clangSemanticRequired([]planRule{rule("go.receiver.type")}) {
		t.Fatal("Go 能力不应触发 Clang AST")
	}
	if clangSemanticRequired(nil) {
		t.Fatal("无规则不应触发")
	}
}

func TestClangAdapterUnavailableIsSkipped(t *testing.T) {
	root := t.TempDir()
	opt := Options{Root: root, ToolSelections: map[string]ToolSelection{
		"clang": {Name: "clang", Available: false, Reason: "Clang 未批准"},
	}}
	facts, ex := runClangASTAdapter(context.Background(), root, opt, []config.File{{Rel: "src/main.c"}})
	if facts != nil || ex.ParseStatus != "skipped" || ex.FailureCode != "tool_not_installed" || !strings.Contains(ex.Reason, "未批准") {
		t.Fatalf("未批准 Clang 应跳过并说明原因: facts=%v ex=%+v", facts, ex)
	}
}

func TestOverlayClangSemanticFactsKeepsFrontendPartial(t *testing.T) {
	root := t.TempDir()
	base := buildCFacts(root, Options{Config: &config.Config{}}, []config.File{{Rel: "src/main.cpp"}}, &engineResult{})
	sem := factsproto.New("cpp")
	sem.Adapter = factsproto.Adapter{Name: "clang-ast", Version: "1", Protocol: factsproto.ProtocolName}
	sem.Toolchain = factsproto.Toolchain{Name: "clang", Version: "18", Digest: "sha256:0000000000000000000000000000000000000000000000000000000000000000"}
	sem.Context = factsproto.Context{Root: ".", Compiler: "clang", Standard: "gnu++17", Ext: map[string]any{"ext.cpp.frontendEquivalence": "partial"}}
	sem.Capabilities = factsproto.Capabilities{Syntax: "complete", TypeInformation: "partial", ConstantEvaluation: "partial", NativeDiagnostics: "unavailable", ResolvedSymbols: "unavailable", ResolvedCalls: "unavailable", CallGraph: "unavailable", Dataflow: "unavailable"}
	sem.Coverage = factsproto.Coverage{DiscoveredFiles: 1, AnalyzedFiles: 1}
	merged := overlaySemanticFacts(base, sem)
	if merged.Capabilities.TypeInformation != "partial" || merged.Capabilities.ConstantEvaluation != "partial" {
		t.Fatalf("Clang 部分语义状态未叠加: %+v", merged.Capabilities)
	}
	if merged.Context.Compiler != "clang" || merged.Context.Standard != "gnu++17" {
		t.Fatalf("上下文未叠加: %+v", merged.Context)
	}
	if merged.Context.Ext["ext.cpp.frontendEquivalence"] != "partial" {
		t.Fatalf("前端等价性标记缺失: %+v", merged.Context.Ext)
	}
	// 规则要求 complete 时仍应因 partial 而无法确认发布。
	ev := evidenceFromEngine("c.ast", Options{Config: &config.Config{}}, engineResult{Facts: merged})
	gate := evaluateRuleGate(&catalog.Rule{Requires: []string{"cpp.constant_evaluation"}}, ev, "auto", "release", false)
	if !gate.Block {
		t.Fatalf("Clang partial 语义在发布阶段应阻断: %+v", gate)
	}
}
