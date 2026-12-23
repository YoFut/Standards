// 本文件验证规则最低证据声明的严格校验、默认行为与旧规则兼容推导。
package catalog

import "testing"

func TestValidateEvidencePolicy(t *testing.T) {
	valid := &Rule{
		Requires:  []string{"rust.call.resolved", "rust.receiver.type"},
		OnMissing: OnMissingPolicy{Basic: "unknown", Auto: "partial", Native: "partial", Release: "block"},
		Fallback:  FallbackPolicy{Default: "candidate", Syntax: "candidate"},
	}
	if err := validateEvidencePolicy(valid); err != nil {
		t.Fatalf("合法声明被拒绝: %v", err)
	}
	cases := []struct {
		name string
		rule *Rule
	}{
		{"unknown capability", &Rule{Requires: []string{"rust.magic"}}},
		{"empty capability", &Rule{Requires: []string{""}}},
		{"duplicate", &Rule{Requires: []string{"call.resolved"}, RequiresAny: []string{"call.resolved"}}},
		{"policy without requires", &Rule{OnMissing: OnMissingPolicy{Release: "block"}}},
		{"bad on_missing", &Rule{Requires: []string{"syntax.ast"}, OnMissing: OnMissingPolicy{Auto: "pass"}}},
		{"bad fallback", &Rule{Requires: []string{"syntax.ast"}, Fallback: FallbackPolicy{Default: "pass"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateEvidencePolicy(tc.rule); err == nil {
				t.Fatalf("非法声明应被拒绝")
			}
		})
	}
}

func TestEvidencePolicyDefaultsAndLegacy(t *testing.T) {
	legacy := &Rule{Engine: "go.types"}
	if legacy.HasRequirement() {
		t.Fatalf("旧规则不应有最低证据要求")
	}
	if got := legacy.EvidenceLevel(); got != "legacy-syntax" {
		t.Fatalf("旧规则证据级别异常: %s", got)
	}
	factsLegacy := &Rule{Engine: "facts.v1", Params: map[string]any{"evaluator": "facts-v1"}}
	if got := factsLegacy.EvidenceLevel(); got != "legacy-evidence" {
		t.Fatalf("facts 旧规则证据级别异常: %s", got)
	}
	r := &Rule{Requires: []string{"go.call.resolved"}, OnMissing: OnMissingPolicy{Basic: "unknown", Auto: "partial"}}
	if got := r.OnMissingFor("auto", "static"); got != "partial" {
		t.Fatalf("auto 缺失策略异常: %s", got)
	}
	if got := r.OnMissingFor("auto", "release"); got != "block" {
		t.Fatalf("release 默认应阻断: %s", got)
	}
	if got := r.FallbackFor("basic", "static"); got != "" {
		t.Fatalf("未声明降级不应返回动作: %s", got)
	}
	r.Fallback = FallbackPolicy{Default: "candidate"}
	if got := r.FallbackFor("native", "static"); got != "candidate" {
		t.Fatalf("默认降级异常: %s", got)
	}
	if got := r.EvidenceLevel(); got != "declared" {
		t.Fatalf("声明能力的规则证据级别异常: %s", got)
	}
}