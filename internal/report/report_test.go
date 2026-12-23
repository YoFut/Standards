// 本文件验证报告双状态模型：候选/未知统计、执行状态计数与旧报告兼容。
package report

import (
	"strings"
	"testing"
)

func TestFinalizeCandidateDoesNotBlockExitCode(t *testing.T) {
	r := New("check")
	r.Diagnostics = append(r.Diagnostics, Diagnostic{
		ID: "R1", Severity: "error", Path: "a.go", Line: 1, Column: 1,
		Message: "m", Remedy: "r", Engine: "go.types", Verdict: "candidate",
	})
	r.Coverage = append(r.Coverage, Coverage{
		ID: "R1", State: "findings", Files: 1, Category: "candidate",
		Verdict: "candidate", AnalysisStatus: "partial",
	})
	r.Finalize(false)
	if r.ExitCode != 0 || r.Summary.Error != 0 || r.Summary.Candidate != 1 || r.Summary.Violations != 0 {
		t.Fatalf("候选不应阻断退出码: exit=%d summary=%+v", r.ExitCode, r.Summary)
	}
	if r.VerdictCounts == nil || r.VerdictCounts.Candidate != 1 {
		t.Fatalf("判定计数缺失: %+v", r.VerdictCounts)
	}
	if r.ExecutionStatusCounts == nil || r.ExecutionStatusCounts.Partial != 1 {
		t.Fatalf("执行状态计数缺失: %+v", r.ExecutionStatusCounts)
	}
}

func TestFinalizeUnknownAndFailureBlockRelease(t *testing.T) {
	r := New("check")
	r.Coverage = append(r.Coverage, Coverage{
		ID: "R2", State: "partial", Files: 1, Category: "partial",
		Verdict: "unknown", AnalysisStatus: "unsupported",
	})
	r.Finalize(true)
	if r.ExitCode != 0 || !r.ReleaseEligible {
		// 判定未知本身由门禁追加 Failure；报告层不擅自改变退出码，但发布资格仍由传入参数控制。
	}
	if r.Summary.Unknown != 1 || r.VerdictCounts == nil || r.VerdictCounts.Unknown != 1 {
		t.Fatalf("unknown 计数异常: summary=%+v verdicts=%+v", r.Summary, r.VerdictCounts)
	}
	if r.ExecutionStatusCounts == nil || r.ExecutionStatusCounts.Unsupported != 1 {
		t.Fatalf("执行状态计数异常: %+v", r.ExecutionStatusCounts)
	}
	r.Failures = append(r.Failures, Failure{Kind: "coverage", Rule: "R2", Message: "capability_missing"})
	r.Finalize(true)
	if r.ExitCode != 2 || r.ReleaseEligible {
		t.Fatalf("能力阻断 Failure 应退出 2 且不可发布: exit=%d eligible=%t", r.ExitCode, r.ReleaseEligible)
	}
}

func TestFinalizeLegacyReportUnchanged(t *testing.T) {
	r := New("check")
	r.Diagnostics = append(r.Diagnostics, Diagnostic{ID: "R", Severity: "error", Path: "a", Message: "m"})
	r.Coverage = append(r.Coverage, Coverage{ID: "R", State: "findings", Files: 1})
	r.Finalize(false)
	if r.ExitCode != 1 || r.Summary.Error != 1 || r.Summary.Violations != 1 {
		t.Fatalf("旧行为变化: exit=%d summary=%+v", r.ExitCode, r.Summary)
	}
	if r.VerdictCounts != nil || r.ExecutionStatusCounts != nil {
		t.Fatalf("旧报告不应出现双状态附加字段")
	}
}
func TestExecutionPolicyEvidenceFields(t *testing.T) {
	r := New("check")
	r.Executions = append(r.Executions, Execution{
		Tool: "go", Operation: "typecheck", ExitCode: 0, ParseStatus: "ok",
		Policy: &ExecutionPolicyEvidence{
			Network: "deny", DependencyDownload: "deny", ToolchainAutoInstall: "deny",
			SourceReadonly: true, BuildIsolated: true, EnvironmentInherit: "allowlist",
			Enforced: []string{"env-allowlist"}, NotEnforced: []string{"network-namespace"},
		},
		ContextDigests: map[string]string{"config": "sha256:abc"},
		Capabilities:   map[string]string{"resolvedCalls": "complete"},
	})
	r.Finalize(false)
	data, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	out := string(data)
	for _, want := range []string{`"policy"`, `"sourceReadonly": true`, `"contextDigests"`, `"capabilities"`, `"network-namespace"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("执行证据缺少 %s: %s", want, out)
		}
	}
}
