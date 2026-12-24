// 本文件验证 M8 P0 规则四态：证据缺失候选、证据完整确认/通过与近似负例。
package tests

import (
	"encoding/json"
	"testing"

	standards "github.com/YoFut/Standards"
	"github.com/YoFut/Standards/internal/catalog"
)

// m8P0Rules 是 M8 首批完成最低证据声明的公共规则。
var m8P0Rules = []string{"YF-RS-001", "YF-C-003", "YF-GO-004", "YF-GO-007"}

type m8Report struct {
	ExitCode    int `json:"exitCode"`
	Diagnostics []struct {
		ID      string `json:"id"`
		Verdict string `json:"verdict"`
	} `json:"diagnostics"`
	Coverage []struct {
		ID                  string   `json:"id"`
		State               string   `json:"state"`
		Verdict             string   `json:"verdict"`
		AnalysisStatus      string   `json:"analysisStatus"`
		ReasonCode          string   `json:"reasonCode"`
		MissingCapabilities []string `json:"missingCapabilities"`
	} `json:"coverage"`
	Summary struct {
		Forbid    int `json:"forbid"`
		Error     int `json:"error"`
		Candidate int `json:"candidate"`
		Unknown   int `json:"unknown"`
		Failures  int `json:"failures"`
	} `json:"summary"`
}

func prepareM8Fixture(t *testing.T, ruleID, kind string) string {
	t.Helper()
	dir := t.TempDir()
	prepareFixtureProject(t, ruleID, kind, dir)
	res := runYofut(t, dir, nil, "lock", "--update", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("夹具 %s/%s lock 失败: %d %s", ruleID, kind, res.Exit, res.Stderr)
	}
	return dir
}

func runM8Check(t *testing.T, dir, mode string) (runResult, m8Report) {
	t.Helper()
	res := runYofut(t, dir, nil, "check", "--mode", mode, "--ci", "--frozen", "--format", "json", "--root", dir)
	var rep m8Report
	if err := json.Unmarshal([]byte(res.Stdout), &rep); err != nil {
		t.Fatalf("解析报告失败: %v\n%s", err, res.Stdout)
	}
	return res, rep
}

func findM8Coverage(rep m8Report, ruleID string) (struct {
	ID                  string   `json:"id"`
	State               string   `json:"state"`
	Verdict             string   `json:"verdict"`
	AnalysisStatus      string   `json:"analysisStatus"`
	ReasonCode          string   `json:"reasonCode"`
	MissingCapabilities []string `json:"missingCapabilities"`
}, bool) {
	for _, c := range rep.Coverage {
		if c.ID == ruleID {
			return c, true
		}
	}
	return struct {
		ID                  string   `json:"id"`
		State               string   `json:"state"`
		Verdict             string   `json:"verdict"`
		AnalysisStatus      string   `json:"analysisStatus"`
		ReasonCode          string   `json:"reasonCode"`
		MissingCapabilities []string `json:"missingCapabilities"`
	}{}, false
}

func countM8Confirmed(rep m8Report, ruleID string) int {
	n := 0
	for _, d := range rep.Diagnostics {
		if d.ID == ruleID && d.Verdict != "candidate" {
			n++
		}
	}
	return n
}

func countM8Candidate(rep m8Report, ruleID string) int {
	n := 0
	for _, d := range rep.Diagnostics {
		if d.ID == ruleID && d.Verdict == "candidate" {
			n++
		}
	}
	return n
}

// E3：基础模式缺少语义能力时，形状命中必须降级为 candidate，不得确认违规或直接 pass。
func TestM8FourStateBasicMissingCapabilityIsCandidate(t *testing.T) {
	for _, ruleID := range m8P0Rules {
		t.Run(ruleID, func(t *testing.T) {
			dir := prepareM8Fixture(t, ruleID, "hit")
			res, rep := runM8Check(t, dir, "basic")
			if res.Exit != 0 {
				t.Fatalf("基础模式候选不应阻断: exit=%d\n%s", res.Exit, res.Stdout)
			}
			c, ok := findM8Coverage(rep, ruleID)
			if !ok {
				t.Fatalf("缺少规则覆盖项: %+v", rep.Coverage)
			}
			if c.Verdict != "candidate" || len(c.MissingCapabilities) == 0 || c.AnalysisStatus == "complete" {
				t.Fatalf("能力缺失命中应为 candidate 且记录缺失能力: %+v", c)
			}
			if countM8Candidate(rep, ruleID) == 0 || countM8Confirmed(rep, ruleID) != 0 {
				t.Fatalf("应只有候选诊断: %+v", rep.Diagnostics)
			}
		})
	}
}

// E4：基础模式缺少能力且源码干净时，规则不得显示为通过。
func TestM8FourStateBasicMissingCapabilityIsNotPass(t *testing.T) {
	for _, ruleID := range m8P0Rules {
		t.Run(ruleID, func(t *testing.T) {
			dir := prepareM8Fixture(t, ruleID, "pass")
			res, rep := runM8Check(t, dir, "basic")
			if res.Exit != 0 {
				t.Fatalf("基础模式未知/候选不应阻断: exit=%d\n%s", res.Exit, res.Stdout)
			}
			c, ok := findM8Coverage(rep, ruleID)
			if !ok {
				t.Fatalf("缺少规则覆盖项: %+v", rep.Coverage)
			}
			if c.Verdict == "pass" || c.AnalysisStatus == "complete" {
				t.Fatalf("缺少必需能力不得报告通过: %+v", c)
			}
			if countM8Confirmed(rep, ruleID) != 0 || countM8Candidate(rep, ruleID) != 0 {
				t.Fatalf("干净源码不应产生诊断: %+v", rep.Diagnostics)
			}
		})
	}
}

// E1/E2：完整证据下命中确认违规，近似负例必须通过；工具不可用的环境如实跳过。
func TestM8FourStateCompleteEvidence(t *testing.T) {
	for _, ruleID := range m8P0Rules {
		t.Run(ruleID, func(t *testing.T) {
			// 命中 E1。
			hitDir := prepareM8Fixture(t, ruleID, "hit")
			hitRes, hitRep := runM8Check(t, hitDir, "auto")
			hitCoverage, ok := findM8Coverage(hitRep, ruleID)
			if !ok {
				t.Fatalf("缺少命中覆盖项: %+v", hitRep.Coverage)
			}
			if hitCoverage.AnalysisStatus != "complete" {
				t.Skipf("当前环境未提供完整语义/原生工具（status=%s, missing=%v），跳过 E1 验证", hitCoverage.AnalysisStatus, hitCoverage.MissingCapabilities)
			}
			if hitRes.Exit != 1 || countM8Confirmed(hitRep, ruleID) == 0 {
				t.Fatalf("证据完整命中应确认违规: exit=%d coverage=%+v diags=%+v\n%s", hitRes.Exit, hitCoverage, hitRep.Diagnostics, hitRes.Stdout)
			}

			// 近似负例 E2。
			nearDir := prepareM8Fixture(t, ruleID, "near-miss")
			nearRes, nearRep := runM8Check(t, nearDir, "auto")
			nearCoverage, ok := findM8Coverage(nearRep, ruleID)
			if !ok {
				t.Fatalf("缺少近似负例覆盖项: %+v", nearRep.Coverage)
			}
			if nearCoverage.AnalysisStatus != "complete" {
				t.Skipf("当前环境未提供完整语义/原生工具（status=%s, missing=%v），跳过 E2 验证", nearCoverage.AnalysisStatus, nearCoverage.MissingCapabilities)
			}
			if nearRes.Exit != 0 || countM8Confirmed(nearRep, ruleID) != 0 || countM8Candidate(nearRep, ruleID) != 0 {
				t.Fatalf("近似负例不得产生诊断: exit=%d coverage=%+v diags=%+v\n%s", nearRes.Exit, nearCoverage, nearRep.Diagnostics, nearRes.Stdout)
			}
		})
	}
}

// 规则必须声明最低证据，且声明中不含非法能力标识。
func TestM8ReleaseBlocksOnMissingCapability(t *testing.T) {
	dir := prepareM8Fixture(t, "YF-GO-004", "pass")
	res := runYofut(t, dir, nil, "lock", "--update", "--strategy", "exact", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("精确锁更新失败: %d %s", res.Exit, res.Stderr)
	}
	empty := t.TempDir()
	env := envWithoutPath(empty)
	res = runYofut(t, dir, env, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("发布缺少必需能力应退出 2: exit=%d\n%s", res.Exit, res.Stdout)
	}
	var rep m8Report
	if err := json.Unmarshal([]byte(res.Stdout), &rep); err != nil {
		t.Fatalf("解析报告失败: %v\n%s", err, res.Stdout)
	}
	c, ok := findM8Coverage(rep, "YF-GO-004")
	if ok && (c.Verdict != "unknown" || c.ReasonCode == "") {
		t.Fatalf("缺少必需能力应判定 unknown: %+v\n%s", c, res.Stdout)
	}
	if !ok && rep.Summary.Failures == 0 {
		t.Fatalf("发布阶段缺少工具/能力必须产生阻断故障: %+v\n%s", rep.Summary, res.Stdout)
	}
}

func TestM8P0RulesDeclareRequirements(t *testing.T) {
	cat, err := catalog.Load(standards.Assets)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range m8P0Rules {
		r, ok := cat.Rules[id]
		if !ok {
			t.Fatalf("找不到规则 %s", id)
		}
		if !r.HasRequirement() {
			t.Fatalf("规则 %s 未声明最低证据", id)
		}
		if r.OnMissingFor("auto", "release") != "block" {
			t.Fatalf("规则 %s 发布阶段缺失能力必须 block，实际 %q", id, r.OnMissingFor("auto", "release"))
		}
		if r.FallbackFor("auto", "auto") != "candidate" {
			t.Fatalf("规则 %s auto 回退应为 candidate，实际 %q", id, r.FallbackFor("auto", "auto"))
		}
	}
}
