// 本文件实现 M7 合成验收：规则最低证据声明、候选不误报、发布缺能力阻断与未知能力拒绝。
package tests

import (
	"encoding/json"
	"strings"
	"testing"
)

func m7GateRule(requires string) string {
	return `schema = 1
id = "EX-GATE-001"
title = "M7 最低证据门禁合成规则"
languages = ["go"]
severity = "error"
status = "implemented"
scope = "production"
engine = "go.types"
check = "local.go.deny-call"
reason = "合成验收：致命退出需语义解析确认"
remedy = "移除 os.Exit"
boundary = "仅合成验收"
positive = "fixtures/EX-GATE-001/hit"
negative = "fixtures/EX-GATE-001/pass"
requires = [` + requires + `]

[fallback]
default = "candidate"
syntax = "candidate"

[on_missing]
basic = "unknown"
auto = "partial"
native = "partial"
release = "block"

[params]
symbols = ["fmt.Println"]
`
}

func setupM7GateProject(t *testing.T, requires string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, ".yofut.toml", `schema = 1
extends = ["demo/gate"]

[project]
name = "gate-demo"
include = ["**/*.go"]
exclude = []

[policy]
directories = [".yofut"]
`)
	writeFile(t, dir, ".yofut/rules/demo/EX-GATE-001.toml", m7GateRule(requires))
	writeFile(t, dir, ".yofut/fixtures/EX-GATE-001/hit/note.txt", "hit")
	writeFile(t, dir, ".yofut/fixtures/EX-GATE-001/pass/note.txt", "pass")
	writeFile(t, dir, ".yofut/profiles/demo/gate.toml", "schema = 1\nname = \"demo/gate\"\nextends = []\nrules = [\"EX-GATE-001\"]\nrelease = false\n")
	writeFile(t, dir, "go.mod", "module example.com/gate\n\ngo "+currentGoSeries()+"\n")
	writeFile(t, dir, "main.go", "package main\n\nimport \"fmt\"\n\nfunc bad() { fmt.Println(\"x\") }\n\nfunc main() {}\n")
	return dir
}

type m7Report struct {
	ExitCode int `json:"exitCode"`
	Verdicts *struct {
		Pass          int `json:"pass"`
		Violation     int `json:"violation"`
		Candidate     int `json:"candidate"`
		Unknown       int `json:"unknown"`
		NotApplicable int `json:"notApplicable"`
		Waived        int `json:"waived"`
	} `json:"verdictCounts"`
	Execution *struct {
		Complete    int `json:"complete"`
		Partial     int `json:"partial"`
		Unsupported int `json:"unsupported"`
		Failed      int `json:"failed"`
	} `json:"executionStatusCounts"`
	Coverage []struct {
		ID                  string   `json:"id"`
		State               string   `json:"state"`
		Verdict             string   `json:"verdict"`
		AnalysisStatus      string   `json:"analysisStatus"`
		RequiredEvidence    []string `json:"requiredEvidence"`
		MissingCapabilities []string `json:"missingCapabilities"`
		EvidenceLevel       string   `json:"evidenceLevel"`
	} `json:"coverage"`
	Diagnostics []struct {
		ID      string `json:"id"`
		Verdict string `json:"verdict"`
	} `json:"diagnostics"`
	Summary struct {
		Candidate int `json:"candidate"`
		Unknown   int `json:"unknown"`
		Errors    int `json:"error"`
	} `json:"summary"`
	Failures []struct {
		ReasonCode string `json:"reasonCode"`
		Message    string `json:"message"`
	} `json:"failures"`
}

func parseM7Report(t *testing.T, stdout string) m7Report {
	t.Helper()
	var rep m7Report
	if err := json.Unmarshal([]byte(stdout), &rep); err != nil {
		t.Fatalf("解析报告失败: %v\n%s", err, stdout)
	}
	return rep
}

// N02/N05：基础模式缺少 call.resolved 能力时，命中降级为 candidate，不退出 1。
func TestM7N05CandidateFallbackDoesNotBlock(t *testing.T) {
	dir := setupM7GateProject(t, `"rust.call.resolved"`)
	res := runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("非发布 candidate 不应阻断: %d\n%s", res.Exit, res.Stdout)
	}
	rep := parseM7Report(t, res.Stdout)
	if len(rep.Coverage) != 1 {
		t.Fatalf("缺少覆盖项: %+v", rep.Coverage)
	}
	c := rep.Coverage[0]
	if c.Verdict != "candidate" || c.AnalysisStatus != "unsupported" || len(c.MissingCapabilities) == 0 || c.EvidenceLevel != "candidate" {
		t.Fatalf("覆盖判定异常: %+v\n%s", c, res.Stdout)
	}
	if len(rep.Diagnostics) != 1 || rep.Diagnostics[0].Verdict != "candidate" {
		t.Fatalf("诊断应降级为 candidate: %+v", rep.Diagnostics)
	}
	if rep.Summary.Candidate != 1 || rep.Summary.Errors != 0 || rep.Verdicts == nil || rep.Verdicts.Candidate != 1 {
		t.Fatalf("候选计数异常: summary=%+v verdicts=%+v", rep.Summary, rep.Verdicts)
	}
}

// N04：零确认违规但发布必需能力缺失必须退出 2 并给出 capability_missing。
func TestM7N04ReleaseBlocksOnMissingCapability(t *testing.T) {
	// 声明 rust.call.resolved 但由 go.types 引擎执行：任何模式都无法满足该能力。
	dir := setupM7GateProject(t, `"rust.call.resolved"`)
	writeFile(t, dir, ".yofut/profiles/demo/gate.toml", "schema = 1\nname = \"demo/gate\"\nextends = []\nrules = [\"EX-GATE-001\"]\nrelease = true\n")
	refreshLock(t, dir)
	res := runYofut(t, dir, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("发布缺必需能力应退出 2: %d\n%s", res.Exit, res.Stdout)
	}
	rep := parseM7Report(t, res.Stdout)
	if len(rep.Diagnostics) != 0 {
		t.Fatalf("未知判定不得保留确认违规: %+v", rep.Diagnostics)
	}
	if len(rep.Coverage) != 1 || rep.Coverage[0].Verdict != "unknown" {
		t.Fatalf("发布缺能力规则应未知: %+v", rep.Coverage)
	}
	found := false
	for _, f := range rep.Failures {
		if f.ReasonCode == "capability_missing" && strings.Contains(f.Message, "rust.call.resolved") {
			found = true
		}
	}
	if !found {
		t.Fatalf("缺少 capability_missing 故障: %+v", rep.Failures)
	}
	if rep.Verdicts == nil || rep.Verdicts.Unknown != 1 {
		t.Fatalf("unknown 判定计数缺失: %+v", rep.Verdicts)
	}
}

// N03：非法能力标识在规则加载阶段即被拒绝。
func TestM7N03UnknownCapabilityRejected(t *testing.T) {
	dir := setupM7GateProject(t, `"rust.magic"`)
	res := runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
	if res.Exit != 2 || !strings.Contains(res.Stdout, "未知能力标识") {
		t.Fatalf("非法能力应配置失败: %d\n%s", res.Exit, res.Stdout)
	}
}
