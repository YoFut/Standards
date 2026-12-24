// 本文件验证规则最低证据门禁：缺失能力降级、候选不阻断、发布阻断与满足能力正常判定。
package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/factsproto"
	"github.com/YoFut/Standards/internal/report"
)

func writeGateFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nimport \"os\"\n\nfunc bad() { os.Exit(1) }\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func gateTestRule(requires []string, requiresAny []string) *catalog.Rule {
	return &catalog.Rule{
		Schema: 1, ID: "LOCAL-GO-GATE-1", Title: "测试致命退出",
		Languages: []string{"go"}, Severity: "error", Status: "implemented", Scope: "production",
		Engine: "go.types", Check: "go.fatal-exit", Reason: "测试", Remedy: "移除 os.Exit",
		Params:   map[string]any{"symbols": []any{"os.Exit"}},
		Requires: requires, RequiresAny: requiresAny,
		Fallback:  catalog.FallbackPolicy{Syntax: "candidate", Default: "candidate"},
		OnMissing: catalog.OnMissingPolicy{Basic: "unknown", Auto: "partial", Native: "partial"},
	}
}

func runGateFixture(t *testing.T, mode, stage string, rule *catalog.Rule) Result {
	t.Helper()
	dir := writeGateFixture(t)
	cfg := &config.Config{Schema: 1, Project: config.Project{Name: "p", Include: []string{"**/*.go"}}}
	sel := &catalog.Selection{Rules: []catalog.SelectedRule{{Rule: rule, Severity: "error"}}}
	return Run(context.Background(), Options{
		Root: dir, Config: cfg, Selection: sel, Mode: "check", AnalysisMode: mode,
		Project: "p", Target: "t", Stage: stage,
	})
}

// N02/N05：空/缺失能力时不得产生 pass；fallback 命中降级为 candidate。
func TestGateMissingCapabilityCandidateDoesNotBlock(t *testing.T) {
	rule := gateTestRule([]string{"go.call.resolved"}, nil)
	res := runGateFixture(t, "basic", "static", rule)
	if len(res.Diagnostics) != 1 || res.Diagnostics[0].Verdict != "candidate" {
		t.Fatalf("命中应降级为 candidate 诊断: %+v failures=%+v", res.Diagnostics, res.Failures)
	}
	if len(res.Coverage) != 1 {
		t.Fatalf("缺少覆盖项: %+v", res.Coverage)
	}
	c := res.Coverage[0]
	if c.Verdict != "candidate" || c.AnalysisStatus != "unsupported" || c.ReasonCode != "capability_missing" {
		t.Fatalf("覆盖项判定异常: %+v", c)
	}
	if len(c.MissingCapabilities) == 0 || len(c.RequiredEvidence) == 0 || c.EvidenceLevel != "candidate" {
		t.Fatalf("缺失能力/证据字段缺失: %+v", c)
	}
	if len(res.Failures) != 0 {
		t.Fatalf("非发布 candidate 不应阻断: %+v", res.Failures)
	}
}

// N04：零违规但必需能力缺失，发布阶段必须阻断（Failure -> 退出码 2）。
func TestGateReleaseBlocksWhenCapabilityMissing(t *testing.T) {
	rule := gateTestRule([]string{"go.call.resolved"}, nil)
	rule.Fallback = catalog.FallbackPolicy{}
	res := runGateFixture(t, "basic", "release", rule)
	if len(res.Diagnostics) != 0 {
		t.Fatalf("未知判定不得保留确认诊断: %+v", res.Diagnostics)
	}
	if len(res.Coverage) != 1 || res.Coverage[0].Verdict != "unknown" || res.Coverage[0].AnalysisStatus != "unsupported" {
		t.Fatalf("覆盖项应 unknown: %+v", res.Coverage)
	}
	found := false
	for _, f := range res.Failures {
		if f.ReasonCode == "capability_missing" && strings.Contains(f.Message, "go.call.resolved") {
			found = true
		}
	}
	if !found {
		t.Fatalf("发布缺失能力应产生 capability_missing 故障: %+v", res.Failures)
	}
}

func TestGateSatisfiedCapabilityConfirmsViolation(t *testing.T) {
	rule := gateTestRule([]string{"go.syntax.ast"}, nil)
	rule.Fallback = catalog.FallbackPolicy{}
	res := runGateFixture(t, "basic", "release", rule)
	if len(res.Coverage) != 1 {
		t.Fatalf("缺少覆盖项: %+v", res.Coverage)
	}
	c := res.Coverage[0]
	if c.Verdict != "violation" || c.AnalysisStatus != "complete" || len(c.MissingCapabilities) != 0 {
		t.Fatalf("能力满足时应确认违规: %+v", c)
	}
	if len(res.Diagnostics) != 1 || res.Diagnostics[0].Verdict != "" {
		t.Fatalf("确认诊断不应标记 candidate: %+v", res.Diagnostics)
	}
	if len(res.Failures) != 0 {
		t.Fatalf("满足能力不应有故障: %+v", res.Failures)
	}
}

func TestGateRequiresAnyAndAutoPartial(t *testing.T) {
	ev := engineEvidence{
		Languages: []string{"go"},
		Caps: map[string]string{
			factsproto.CapSyntaxAST:    "complete",
			factsproto.CapCallResolved: "unavailable",
			factsproto.CapReceiverType: "partial",
		},
	}
	rule := &catalog.Rule{
		RequiresAny: []string{"go.call.resolved", "go.receiver.type"},
		OnMissing:   catalog.OnMissingPolicy{Auto: "partial"},
	}
	g := evaluateRuleGate(rule, ev, "auto", "static", false)
	// 必需能力均未完整时，诚实报告最弱能力对应的执行状态（unavailable -> unsupported）。
	if g.Verdict != "unknown" || g.AnalysisStatus != "unsupported" || g.Block {
		t.Fatalf("requires_any 均未完整时应 unknown/unsupported: %+v", g)
	}
	ev.Caps[factsproto.CapCallResolved] = "complete"
	g = evaluateRuleGate(rule, ev, "auto", "static", true)
	if g.Verdict != "" || g.AnalysisStatus != "complete" {
		t.Fatalf("requires_any 任一完整应满足: %+v", g)
	}
	// release 默认 block。
	g = evaluateRuleGate(rule, engineEvidence{Languages: []string{"go"}, Caps: map[string]string{}}, "auto", "release", false)
	if !g.Block || g.Verdict != "unknown" {
		t.Fatalf("release 默认应阻断: %+v", g)
	}
}

// 覆盖缺口与能力缺失同等阻止发布资格。
func TestGateCoverageGapBlocksRelease(t *testing.T) {
	rule := &catalog.Rule{
		Requires:  []string{"go.call.resolved"},
		OnMissing: catalog.OnMissingPolicy{Basic: "candidate", Auto: "partial", Release: "block"},
		Fallback:  catalog.FallbackPolicy{Default: "candidate"},
	}
	ev := engineEvidence{
		Languages: []string{"go"},
		Caps:      map[string]string{factsproto.CapCallResolved: "complete"},
		Coverage:  &report.EvidenceCoverage{DiscoveredFiles: 2, AnalyzedFiles: 1, UnknownFiles: 1},
	}
	g := evaluateRuleGate(rule, ev, "auto", "release", false)
	if !g.Block || g.Verdict != "unknown" || g.ReasonCode != "coverage_gap" {
		t.Fatalf("覆盖缺口应阻断发布: %+v", g)
	}
	if len(g.Missing) == 0 || g.AnalysisStatus != "partial" {
		t.Fatalf("覆盖缺口应记录缺失项与部分状态: %+v", g)
	}
	ev.Coverage = &report.EvidenceCoverage{DiscoveredFiles: 2, AnalyzedFiles: 2}
	g = evaluateRuleGate(rule, ev, "auto", "release", false)
	if g.Verdict != "" || g.AnalysisStatus != "complete" || g.Block {
		t.Fatalf("覆盖完整时能力应满足: %+v", g)
	}
}
