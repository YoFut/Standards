// 本文件验证事实协议严格解析、能力/覆盖语义、合并冲突与合成适配器。
package factsproto

import (
	"encoding/json"
	"strings"
	"testing"
)

const testDigest = "sha256:0000000000000000000000000000000000000000000000000000000000000000"

func sampleFactsJSON(extra string) string {
	return `{
	  "schemaVersion": 1,
	  "language": "go",
	  "adapter": {"name": "synthetic", "version": "1.0.0", "protocol": "yofut.facts/v1"},
	  "toolchain": {"name": "go", "version": "1.26.10", "digest": "` + testDigest + `"},
	  "context": {"root": ".", "goos": "linux", "goarch": "amd64"},
	  "capabilities": {"syntax": "complete", "resolvedCalls": "complete"},
	  "coverage": {"discoveredFiles": 2, "analyzedFiles": 2, "excludedFiles": 0, "unknownFiles": 0},
	  "diagnostics": [],
	  "symbols": [],
	  "types": [],
	  "calls": [],
	  "callTargets": [],
	  "constants": [],
	  "dataflow": [],
	  "unknownEdges": [],
	  "issues": []
	  ` + extra + `
	}`
}

func TestParseValidAndDeterministicDigest(t *testing.T) {
	f, issues := ParseFactsStrict([]byte(sampleFactsJSON("")))
	if len(issues) > 0 {
		t.Fatalf("合法事实不应有问题: %v", issues)
	}
	if f == nil || f.Language != "go" {
		t.Fatalf("解析结果异常: %+v", f)
	}
	d1 := f.Digest()
	f2, issues := ParseFactsStrict([]byte(sampleFactsJSON("")))
	if len(issues) > 0 {
		t.Fatalf("二次解析失败: %v", issues)
	}
	if d1 != f2.Digest() || !strings.HasPrefix(d1, "sha256:") {
		t.Fatalf("摘要不确定: %s vs %s", d1, f2.Digest())
	}
}

func TestParseRejectsStrictViolations(t *testing.T) {
	cases := []struct {
		name string
		data string
		want string
	}{
		{"unknown field", sampleFactsJSON(`, "unexpected": 1`), "unknown field"},
		{"duplicate key", strings.Replace(sampleFactsJSON(""), `"language": "go"`, `"language": "go", "language": "rust"`, 1), "重复键"},
		{"bad schema", strings.Replace(sampleFactsJSON(""), `"schemaVersion": 1`, `"schemaVersion": 2`, 1), "schemaVersion"},
		{"float", strings.Replace(sampleFactsJSON(""), `"discoveredFiles": 2, "analyzedFiles": 2`, `"discoveredFiles": 2.5, "analyzedFiles": 2`, 1), "浮点数"},
		{"trailing", sampleFactsJSON("") + ` {}`, "尾随"},
		{"unbalanced", sampleFactsJSON("") + `{`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, issues := ParseFactsStrict([]byte(tc.data))
			if len(issues) == 0 {
				t.Fatalf("应拒绝非法输入")
			}
			if tc.want != "" && !strings.Contains(strings.Join(issues, "；"), tc.want) {
				t.Fatalf("问题未包含 %q: %v", tc.want, issues)
			}
		})
	}
}

func TestParseRejectsBadCoverageAndEnums(t *testing.T) {
	bad := strings.Replace(sampleFactsJSON(""), `"analyzedFiles": 2`, `"analyzedFiles": 1`, 1)
	if _, issues := ParseFactsStrict([]byte(bad)); len(issues) == 0 || !strings.Contains(strings.Join(issues, "；"), "不守恒") {
		t.Fatalf("覆盖不守恒应被拒绝: %v", issues)
	}
	bad = strings.Replace(sampleFactsJSON(""), `"discoveredFiles": 2, "analyzedFiles": 2, "excludedFiles": 0, "unknownFiles": 0`, `"discoveredFiles": 3, "analyzedFiles": 2, "excludedFiles": 0, "unknownFiles": 1`, 1)
	if _, issues := ParseFactsStrict([]byte(bad)); len(issues) == 0 || !strings.Contains(strings.Join(issues, "；"), "unknownReasons") {
		t.Fatalf("未知文件缺少原因应被拒绝: %v", issues)
	}
	bad = strings.Replace(sampleFactsJSON(""), `"resolvedCalls": "complete"`, `"resolvedCalls": "maybe"`, 1)
	if _, issues := ParseFactsStrict([]byte(bad)); len(issues) == 0 || !strings.Contains(strings.Join(issues, "；"), "capabilities.resolvedCalls") {
		t.Fatalf("非法能力状态应被拒绝: %v", issues)
	}
}

// N02：空 calls 必须结合能力解释，不能混淆“确认无调用”和“无提取能力”。
func TestEmptyCallsDependsOnCapability(t *testing.T) {
	complete, _ := ParseFactsStrict([]byte(sampleFactsJSON("")))
	status, _ := CapabilityStatusFor("go.call.resolved", complete, false)
	if !Complete(status) {
		t.Fatalf("complete 下 calls=[] 应为完整能力: %s", status)
	}
	unavailJSON := strings.Replace(sampleFactsJSON(""), `"resolvedCalls": "complete"`, `"resolvedCalls": "unavailable"`, 1)
	unavail, issues := ParseFactsStrict([]byte(unavailJSON))
	if len(issues) > 0 {
		t.Fatalf("解析失败: %v", issues)
	}
	status, _ = CapabilityStatusFor("go.call.resolved", unavail, false)
	if Complete(status) {
		t.Fatalf("unavailable 下 calls=[] 不得视为确认无调用: %s", status)
	}
}

func TestCapabilityParsingAndLookup(t *testing.T) {
	for _, id := range []string{
		"rust.call.resolved", "go.receiver.type", "cpp.array.bound_kind",
		"cpp.constant_evaluation", "cpp.target_context", "source.production_scope",
		"call.graph", "dataflow.provenance", "evidence.bound", "go.symbols.resolved", "cp.target.context",
	} {
		err := ValidateCapabilityID(id)
		if id == "cp.target.context" {
			if err == nil {
				t.Fatalf("非法前缀 %q 应被拒绝", id)
			}
			continue
		}
		if err != nil {
			t.Fatalf("合法能力 %q 被拒绝: %v", id, err)
		}
	}
	f := New("cpp")
	f.Adapter = Adapter{Name: "clang", Version: "1", Protocol: ProtocolName}
	f.Toolchain = Toolchain{Name: "clang", Digest: testDigest}
	f.Context = Context{Root: ".", Target: "xtensa-esp32s3", Compiler: "clang"}
	f.Capabilities = Capabilities{Syntax: "complete", TypeInformation: "partial", ConstantEvaluation: "complete"}
	f.Coverage = Coverage{DiscoveredFiles: 1, AnalyzedFiles: 1}
	status, _ := CapabilityStatusFor("cpp.array.bound_kind", f, false)
	if status != "partial" {
		t.Fatalf("array.bound_kind 应取最弱部分: %s", status)
	}
	status, _ = CapabilityStatusFor("cpp.target_context", f, false)
	if !Complete(status) {
		t.Fatalf("target_context 应完整: %s", status)
	}
	status, _ = CapabilityStatusFor("go.call.resolved", f, false)
	if Complete(status) {
		t.Fatalf("语言不匹配不应完整: %s", status)
	}
	// 适配器显式声明数组边界子域能力时优先于聚合推导。
	f.Capabilities.ArrayBoundKind = "complete"
	status, _ = CapabilityStatusFor("cpp.array.bound_kind", f, false)
	if !Complete(status) {
		t.Fatalf("显式 array.bound_kind 声明应生效: %s", status)
	}
	// 符号解析能力可声明且映射到事实能力字段。
	goFacts := New("go")
	goFacts.Adapter = Adapter{Name: "go", Version: "1", Protocol: ProtocolName}
	goFacts.Toolchain = Toolchain{Name: "go", Digest: testDigest}
	goFacts.Context = Context{Root: ".", GOOS: "linux", GOARCH: "amd64"}
	goFacts.Capabilities = Capabilities{ResolvedSymbols: "complete"}
	goFacts.Coverage = Coverage{DiscoveredFiles: 1, AnalyzedFiles: 1}
	status, _ = CapabilityStatusFor("go.symbols.resolved", goFacts, false)
	if !Complete(status) {
		t.Fatalf("go.symbols.resolved 应完整: %s", status)
	}
}

func TestMergeConflictDegradesSemanticCapability(t *testing.T) {
	base := New("rust")
	base.Adapter = Adapter{Name: "a", Version: "1", Protocol: ProtocolName}
	base.Toolchain = Toolchain{Name: "rustc", Digest: testDigest}
	base.Context = Context{Root: ".", Target: "x86_64-unknown-linux-gnu"}
	base.Capabilities = Capabilities{Syntax: "complete", TypeInformation: "complete", ResolvedCalls: "complete"}
	base.Coverage = Coverage{DiscoveredFiles: 1, AnalyzedFiles: 1}
	extra := New("rust")
	extra.Adapter = Adapter{Name: "b", Version: "1", Protocol: ProtocolName}
	extra.Toolchain = Toolchain{Name: "rustc", Digest: testDigest}
	extra.Context = Context{Root: ".", Target: "xtensa-esp32s3-none-elf"}
	extra.Capabilities = Capabilities{Syntax: "complete", TypeInformation: "complete", ResolvedCalls: "complete"}
	extra.Coverage = Coverage{DiscoveredFiles: 2, AnalyzedFiles: 1, UnknownFiles: 1, UnknownReasons: []string{"macro"}}
	merged, issues := Merge(base, extra)
	if len(issues) == 0 {
		t.Fatalf("目标上下文冲突应产生 issue")
	}
	if merged.Capabilities.TypeInformation != "partial" || merged.Capabilities.ResolvedCalls != "partial" {
		t.Fatalf("冲突后语义能力应降级: %+v", merged.Capabilities)
	}
	if merged.Coverage.DiscoveredFiles != 3 || merged.Coverage.UnknownFiles != 1 {
		t.Fatalf("覆盖合并异常: %+v", merged.Coverage)
	}
}

func TestAdapterNegotiationAndSynthetic(t *testing.T) {
	m := AdapterManifest{
		Name: "synthetic", Version: "1", Protocol: ProtocolName,
		Languages: []string{"go"}, Capabilities: []string{"syntax.ast", "call.resolved"},
	}
	if issues := m.Validate(); len(issues) > 0 {
		t.Fatalf("合法清单被拒绝: %v", issues)
	}
	missing := Negotiate(m, []string{"go.call.resolved", "go.constant_evaluation"})
	if len(missing) != 1 || missing[0] != "go.constant_evaluation" {
		t.Fatalf("协商结果异常: %v", missing)
	}
	req := AdapterRequest{
		SchemaVersion: SchemaVersion, WorkspaceRoot: ".", Language: "go",
		Files: []string{"main.go"}, RequestedCapabilities: []string{"go.call.resolved"},
	}
	resp := RunSyntheticAdapter(req, SyntheticOptions{
		Capabilities: Capabilities{Syntax: "complete", ResolvedCalls: "complete"},
	})
	if issues, ok := resp.Validate(); !ok {
		t.Fatalf("合成响应无效: %v", issues)
	}
	data, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	parsed, issues := DecodeAdapterResponse(data)
	if len(issues) > 0 || parsed.Facts == nil || parsed.Facts.Coverage.AnalyzedFiles != 1 {
		t.Fatalf("响应回读失败: %v", issues)
	}
	failed := RunSyntheticAdapter(req, SyntheticOptions{FailWith: "tool_failed"})
	if _, ok := failed.Validate(); ok {
		t.Fatalf("失败响应不得通过校验")
	}
}
func TestMergeUnavailableDoesNotDowngradeComplete(t *testing.T) {
	base := New("typescript")
	base.Adapter = Adapter{Name: "a", Version: "1", Protocol: ProtocolName}
	base.Toolchain = Toolchain{Name: "tsc", Digest: testDigest}
	base.Context = Context{Root: "."}
	base.Capabilities = Capabilities{Syntax: "complete", ResolvedCalls: "unavailable", CallGraph: "partial"}
	base.Coverage = Coverage{DiscoveredFiles: 1, AnalyzedFiles: 1}
	extra := New("typescript")
	extra.Adapter = Adapter{Name: "b", Version: "1", Protocol: ProtocolName}
	extra.Toolchain = Toolchain{Name: "tsc", Digest: testDigest}
	extra.Context = Context{Root: "."}
	extra.Capabilities = Capabilities{Syntax: "complete", ResolvedCalls: "complete", CallGraph: "complete"}
	extra.Coverage = Coverage{DiscoveredFiles: 1, AnalyzedFiles: 1}
	merged, issues := Merge(base, extra)
	if len(issues) > 0 {
		t.Fatalf("无冲突合并不应产生问题: %v", issues)
	}
	if merged.Capabilities.ResolvedCalls != "complete" || merged.Capabilities.CallGraph != "partial" {
		t.Fatalf("合并能力状态异常: %+v", merged.Capabilities)
	}
}
