// 本文件实现 facts-v1 规则执行：生产证据绑定校验、场景求值与覆盖/故障分类。
package runner

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/facts"
	"github.com/YoFut/Standards/internal/report"
	"github.com/YoFut/Standards/internal/trust"
)

// factsOutcome 表示单条 facts-v1 规则的执行结果。
type factsOutcome struct {
	Diags      []rawEngineDiag
	Failures   []report.Failure
	Coverage   report.Coverage
	Evidence   report.Evidence
	Executions []report.Execution
}

// runFactsRule 在隔离解释器中求值 facts-v1 规则；夹具永不进入生产路径。
func runFactsRule(opt Options, pr planRule, matched []config.File, workspaceRoot string) factsOutcome {
	started := time.Now()
	r := pr.Rule
	coverage := report.Coverage{ID: r.ID, Files: len(matched), Engine: r.Engine}
	exec := report.Execution{
		Tool: "facts.v1", Operation: "evaluate", RequestedMode: opt.analysisMode(), ActualMode: "evidence",
		Files: len(matched), StartedAt: started.UTC().Format(time.RFC3339Nano),
	}
	finish := func(o factsOutcome) factsOutcome {
		exec.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		exec.DurationMs = time.Since(started).Milliseconds()
		o.Executions = append(o.Executions, exec)
		o.Coverage = coverage
		return o
	}
	spec, err := facts.EvaluateParams(r.ID, r.Params)
	if err != nil {
		coverage.State = "failed"
		coverage.Reason = "facts-v1 规则契约无效: " + err.Error()
		coverage.ReasonCode = "config_error"
		exec.ParseStatus = "config_error"
		exec.FailureCode = "config_error"
		exec.Reason = coverage.Reason
		return finish(factsOutcome{
			Failures: []report.Failure{{Kind: "config", Rule: r.ID, Message: coverage.Reason, ReasonCode: "config_error"}},
		})
	}
	relPaths := make([]string, 0, len(matched))
	for _, f := range matched {
		relPaths = append(relPaths, filepath.ToSlash(f.Rel))
	}
	sort.Strings(relPaths)
	sourceDigest, derr := facts.SourceDigest(opt.Root, relPaths)
	if derr != nil {
		coverage.State = "failed"
		coverage.Reason = "计算目标源码摘要失败: " + derr.Error()
		coverage.ReasonCode = "config_error"
		exec.ParseStatus = "error"
		exec.FailureCode = "config_error"
		return finish(factsOutcome{
			Failures: []report.Failure{{Kind: "config", Rule: r.ID, Message: coverage.Reason, ReasonCode: "config_error"}},
		})
	}
	evPath := facts.EvidenceDir + "/" + r.ID + ".json"
	ev := facts.LoadProductionEvidence(workspaceRoot, spec, facts.Bindings{
		RuleID:       r.ID,
		RuleDigest:   r.ContentDigest,
		Project:      opt.Project,
		Target:       opt.Target,
		SourceDigest: sourceDigest,
		CollectorApproved: func(name, digest string) bool {
			return trust.IsApprovedCollector(workspaceRoot, name, digest)
		},
	})
	eval := facts.Evaluate(spec, ev.Input, nil)
	issues := append([]string{}, ev.Issues...)
	issues = append(issues, eval.Issues...)
	complete := ev.Complete && eval.Complete

	var out factsOutcome
	for _, h := range eval.Hits {
		out.Diags = append(out.Diags, rawEngineDiag{
			RuleID: r.ID,
			Path:   evPath,
			Line:   0,
			Column: 0,
			Symbol: fmt.Sprintf("%s:%s#%d", h.Case, h.Field, h.RecordIndex),
		})
	}
	out.Evidence = report.Evidence{
		Rule: r.ID, Engine: r.Engine, Kind: "facts-v1", Level: "external-evidence",
		Source: "采集器 " + ev.Collector, Path: evPath,
		Detail: fmt.Sprintf("facts-v1 求值：命中 %d，证据完整=%t", len(eval.Hits), complete),
	}
	exec.ValidDiagnostics = len(out.Diags)
	if !complete {
		reason := "facts 证据不完整或不可信: " + strings.Join(dedupeStrings(issues), "；")
		coverage.State = "partial"
		coverage.Reason = reason
		coverage.ReasonCode = "evidence_incomplete"
		coverage.Category = "partial"
		exec.ParseStatus = "incomplete"
		exec.FailureCode = "evidence_incomplete"
		exec.Reason = truncateText(reason, 240)
		if catalogMandatory(pr.Severity) {
			out.Failures = append(out.Failures, report.Failure{
				Kind: "coverage", Rule: r.ID, Message: reason, ReasonCode: "evidence_incomplete",
			})
		}
		return finish(out)
	}
	if len(eval.Hits) > 0 {
		coverage.State = "findings"
		coverage.ReasonCode = "rule_violation"
		coverage.Category = "violation"
		exec.ParseStatus = "findings"
	} else {
		coverage.State = "passed"
		coverage.ReasonCode = "verified"
		coverage.Category = "passed"
		exec.ParseStatus = "passed"
	}
	return finish(out)
}

// catalogMandatory 判断级别是否为阻断级（error 或 forbid）。
func catalogMandatory(severity string) bool {
	return severity == "error" || severity == "forbid"
}

// dedupeStrings 保持首次出现顺序去重。
func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
