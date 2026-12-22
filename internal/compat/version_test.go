// 本文件覆盖 W04、W05、W19 的版本策略、工具选择与矩阵生成边界。
package compat

import (
	"os"
	"strings"
	"testing"
)

func TestPolicyRangeSyntax(t *testing.T) {
	cases := []struct {
		raw       string
		canonical string
		accept    []string
		reject    []string
	}{
		{raw: "1.27", canonical: "1.27.x", accept: []string{"1.27.0", "1.27.5", "1.27.99"}, reject: []string{"1.26.99", "1.28.0"}},
		{raw: "1.27.x", canonical: "1.27.x", accept: []string{"1.27.0", "1.27.10"}, reject: []string{"1.26.9", "1.28.0"}},
		{raw: "7.x", canonical: "7.x", accept: []string{"7.0.2", "7.1.0", "7.99.1"}, reject: []string{"6.9.9", "8.0.0"}},
		{raw: "7.1", canonical: "7.1.x", accept: []string{"7.1.0", "7.1.9"}, reject: []string{"7.0.2", "7.2.0"}},
		{raw: "1.26.9", canonical: "1.26.9", accept: []string{"1.26.9"}, reject: []string{"1.26.8", "1.26.10", "1.27.0"}},
		{raw: "auto", canonical: "auto", accept: []string{"1.0.0", "7.9.9"}, reject: nil},
	}
	for _, tc := range cases {
		p, err := ParsePolicy(tc.raw)
		if err != nil {
			t.Fatalf("%q 应可解析: %v", tc.raw, err)
		}
		if p.Canonical() != tc.canonical {
			t.Fatalf("%q 规范化应为 %q，实际 %q", tc.raw, tc.canonical, p.Canonical())
		}
		for _, a := range tc.accept {
			v, err := ParseVersion(a)
			if err != nil {
				t.Fatal(err)
			}
			if !p.Match(v) {
				t.Fatalf("%q 应接受 %s", tc.raw, a)
			}
		}
		for _, r := range tc.reject {
			v, err := ParseVersion(r)
			if err != nil {
				t.Fatal(err)
			}
			if p.Match(v) {
				t.Fatalf("%q 应拒绝 %s", tc.raw, r)
			}
		}
	}
	for _, bad := range []string{"7", "", ">=1.27", "1.27.0-beta", "1.27rc1", "1.27.x.1", "1.27.*", "1.27.0+meta", "v1.27"} {
		if _, err := ParsePolicy(bad); err == nil {
			t.Fatalf("应拒绝畸形策略 %q", bad)
		}
	}
	// 预览/非稳定版本不得参与稳定选择。
	for _, bad := range []string{"7.2.0-beta", "1.27rc1"} {
		if _, err := ParseVersion(bad); err == nil {
			t.Fatalf("应拒绝预览版本 %q", bad)
		}
	}
}

func TestVersionNumericCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.100.0", "1.99.0", 1},
		{"1.27.10", "1.27.9", 1},
		{"1.27.0", "1.27.0", 0},
		{"1.26.9", "1.27.0", -1},
	}
	for _, tc := range cases {
		a, _ := ParseVersion(tc.a)
		b, _ := ParseVersion(tc.b)
		if got := a.Compare(b); got != tc.want {
			t.Fatalf("%s vs %s 期望 %d，实际 %d", tc.a, tc.b, tc.want, got)
		}
	}
	for _, raw := range []string{"", "1", "1.2.3.4", "1.027", "1.2.3-rc1", "v1.2.3"} {
		if _, err := ParseVersion(raw); err == nil {
			t.Fatalf("应拒绝版本 %q", raw)
		}
	}
}

func TestPolicyDigestNormalization(t *testing.T) {
	a, _ := ParsePolicy("1.27")
	b, _ := ParsePolicy("1.27.x")
	c, _ := ParsePolicy("1.27.0")
	if a.Digest() != b.Digest() {
		t.Fatal("1.27 与 1.27.x 应产生相同策略摘要")
	}
	if a.Digest() == c.Digest() {
		t.Fatal("范围策略与精确策略摘要应不同")
	}
}

func TestSelectRespectsProjectMinimumAndPolicy(t *testing.T) {
	mk := func(raw, source string, priority int) Candidate {
		v, err := ParseVersion(raw)
		if err != nil {
			t.Fatal(err)
		}
		return Candidate{Tool: "go", Source: source, Priority: priority, Path: "/" + source + "/go", Raw: raw, Version: v, Approved: true}
	}
	min, _ := ParseVersion("1.26.9")
	cands := []Candidate{
		mk("1.22.2", "system-default", 4),
		mk("1.26.8", "cache", 3),
		mk("1.26.9", "cache", 3),
		mk("1.27.4", "user", 2),
		mk("1.27.5", "user", 2),
	}
	auto, _ := ParsePolicy("auto")
	res := Select("go", auto, &min, cands)
	if res.Selected == nil || res.Selected.Version.String() != "1.27.5" {
		t.Fatalf("auto 应选择最高兼容版本 1.27.5: %+v", res)
	}
	pol127, _ := ParsePolicy("1.27")
	res = Select("go", pol127, &min, cands)
	if res.Selected == nil || res.Selected.Version.String() != "1.27.5" {
		t.Fatalf("策略 1.27 应选择最新 1.27.x: %+v", res)
	}
	// 1.26.8 在任何策略下都不可选。
	pol126, _ := ParsePolicy("1.26")
	res = Select("go", pol126, &min, cands)
	if res.Selected == nil || res.Selected.Version.String() != "1.26.9" {
		t.Fatalf("策略 1.26 只能选择满足最低版本 1.26.9 的版本: %+v", res)
	}
	// 移除兼容 1.27 工具后不选择任何候选且列出原因。
	var no127 []Candidate
	for _, c := range cands {
		if !strings.HasPrefix(c.Raw, "1.27") {
			no127 = append(no127, c)
		}
	}
	res = Select("go", pol127, &min, no127)
	if res.Selected != nil {
		t.Fatalf("无兼容工具时不得选择低版本: %+v", res.Selected)
	}
	if !strings.Contains(res.Reason, "1.27") || !strings.Contains(res.Reason, "1.26.9") {
		t.Fatalf("淘汰原因应包含策略与项目最低要求: %s", res.Reason)
	}
	for _, rj := range res.Rejections {
		if !strings.Contains(rj, "1.26.8") && !strings.Contains(rj, "1.22.2") && !strings.Contains(rj, "1.26.9") {
			t.Fatalf("淘汰列表缺少候选说明: %v", res.Rejections)
		}
	}
}

func TestMatrixGenerationAndAdapterDigest(t *testing.T) {
	fsys := os.DirFS("../..")
	targets, err := LoadTargets(fsys)
	if err != nil {
		t.Fatal(err)
	}
	digest := AdapterDigest(targets)
	// 仅改变补丁样本不得改变适配器摘要。
	modified := *targets
	toolsCopy := map[string]ToolTarget{}
	for k, v := range targets.Tools {
		toolsCopy[k] = v
	}
	goTT := toolsCopy["go"]
	goTT.Samples = append([]string{}, goTT.Samples...)
	for i := range goTT.Samples {
		if goTT.Samples[i] == "1.27.4" {
			goTT.Samples[i] = "1.27.5"
		}
	}
	toolsCopy["go"] = goTT
	modified.Tools = toolsCopy
	if AdapterDigest(&modified) != digest {
		t.Fatal("仅补丁样本变化不应改变适配器协议摘要")
	}
	obs := []Observation{
		{Platform: "windows/amd64", Tool: "go", Version: "1.22.2", Status: "verified"},
		{Platform: "windows/amd64", Tool: "go", Version: "1.26.9", Status: "failed"},
		{Platform: "windows/amd64", Tool: "typescript", Version: "7.0.2", Status: "detected"},
	}
	md := RenderMatrix(targets, obs)
	for _, want := range []string{"已实测", "真实失败", "未实测（仅探测）", "未实测", "windows/amd64 1.22.2 通过", "windows/amd64 1.26.9 失败"} {
		if !strings.Contains(md, want) {
			t.Fatalf("矩阵缺少状态 %q:\n%s", want, md)
		}
	}
	// 修改系列或能力必须改变摘要。
	bad := *targets
	badCopy := map[string]ToolTarget{}
	for k, v := range targets.Tools {
		badCopy[k] = v
	}
	tt := badCopy["typescript"]
	tt.Series = []string{"5.x", "6.x"}
	badCopy["typescript"] = tt
	bad.Tools = badCopy
	if AdapterDigest(&bad) == digest {
		t.Fatal("改变系列目标后摘要应变化")
	}
	// 非法矩阵拒绝。
	invalid := *targets
	invCopy := map[string]ToolTarget{}
	for k, v := range targets.Tools {
		invCopy[k] = v
	}
	it := invCopy["go"]
	it.Samples = []string{"9.9.9"}
	invCopy["go"] = it
	invalid.Tools = invCopy
	if err := ValidateTargets(&invalid); err == nil {
		t.Fatal("样本不属于任何系列应被拒绝")
	}
}
