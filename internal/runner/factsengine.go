// 本文件实现 facts-v1 与 M6.2 分析计划执行：共享源码摘要/解析缓存、生产证据绑定与覆盖分类。
package runner

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/facts"
	"github.com/YoFut/Standards/internal/plan"
	"github.com/YoFut/Standards/internal/report"
	"github.com/YoFut/Standards/internal/trust"
)

// factsOutcome 表示单条 facts/plan 规则的执行结果。
type factsOutcome struct {
	Diags      []rawEngineDiag
	Failures   []report.Failure
	Coverage   report.Coverage
	Evidence   report.Evidence
	Executions []report.Execution
}

// factsShared 是单次目标执行内 facts/plan 规则共享的只读缓存。
type factsShared struct {
	wsRoot            string
	sourceDigest      string
	cache             *plan.AnalysisCache
	inputs            map[string]*plan.ApprovedInputs
	specCache         map[string]*facts.Spec
	stats             plan.Stats
	sourceDigestCount int
}

func newFactsShared(opt Options, matched []config.File, wsRoot string) *factsShared {
	sh := &factsShared{
		wsRoot: wsRoot, cache: plan.NewAnalysisCache(opt.Root),
		inputs: map[string]*plan.ApprovedInputs{}, specCache: map[string]*facts.Spec{},
	}
	relPaths := make([]string, 0, len(matched))
	for _, f := range matched {
		relPaths = append(relPaths, filepath.ToSlash(f.Rel))
	}
	sort.Strings(relPaths)
	if d, err := facts.SourceDigest(opt.Root, relPaths); err == nil {
		sh.sourceDigest = d
	}
	sh.sourceDigestCount = 1
	if sh.cache == nil {
		sh.cache = plan.NewAnalysisCache(opt.Root)
	}
	return sh
}

func (sh *factsShared) approvedInputs(rule *catalog.Rule) *plan.ApprovedInputs {
	if rule == nil || rule.SourceKind != "local" || rule.SourceRoot == "" {
		return &plan.ApprovedInputs{ByName: map[string]plan.ApprovedInput{}}
	}
	if existing, ok := sh.inputs[rule.SourceRoot]; ok {
		return existing
	}
	policyRoot := filepath.Join(sh.wsRoot, filepath.FromSlash(rule.SourceRoot))
	loaded := plan.LoadApprovedInputs(policyRoot, sh.wsRoot)
	sh.inputs[rule.SourceRoot] = loaded
	return loaded
}

// runFactsRule 为旧调用方保留；内部委托共享执行。
func runFactsRule(opt Options, pr planRule, matched []config.File, workspaceRoot string) factsOutcome {
	sh := newFactsShared(opt, matched, workspaceRoot)
	return runFactsRulePrepared(opt, pr, matched, sh)
}

// runFactsRulePrepared 在共享缓存下执行一条 facts-v1 或无计划本地规则。
func runFactsRulePrepared(opt Options, pr planRule, matched []config.File, sh *factsShared) factsOutcome {
	started := time.Now()
	r := pr.Rule
	if r.Plan != nil {
		return runPlanRule(opt, pr, matched, sh, started)
	}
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
	sourceDigest := sh.sourceDigest
	if sourceDigest == "" {
		relPaths := make([]string, 0, len(matched))
		for _, f := range matched {
			relPaths = append(relPaths, filepath.ToSlash(f.Rel))
		}
		sort.Strings(relPaths)
		d, derr := facts.SourceDigest(opt.Root, relPaths)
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
		sourceDigest = d
	}
	evPath := facts.EvidenceDir + "/" + r.ID + ".json"
	ev := facts.LoadProductionEvidence(sh.wsRoot, spec, facts.Bindings{
		RuleID:       r.ID,
		RuleDigest:   r.ContentDigest,
		Project:      opt.Project,
		Target:       opt.Target,
		SourceDigest: sourceDigest,
		CollectorApproved: func(name, digest string) bool {
			return trust.IsApprovedCollector(sh.wsRoot, name, digest)
		},
	})
	eval := facts.Evaluate(spec, ev.Input, nil)
	issues := append([]string{}, ev.Issues...)
	issues = append(issues, eval.Issues...)
	complete := ev.Complete && eval.Complete

	var out factsOutcome
	for _, h := range eval.Hits {
		path := h.Path
		line, col := h.Line, h.Column
		if path == "" {
			path = evPath
		}
		out.Diags = append(out.Diags, rawEngineDiag{
			RuleID: r.ID, Path: path, Line: line, Column: col,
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
		topCode := topIssueCode(ev.Codes, issues)
		reason := "facts 证据不完整或不可信: " + strings.Join(dedupeStrings(issues), "；")
		coverage.State = "partial"
		coverage.Reason = "[" + topCode + "] " + reason
		coverage.ReasonCode = "evidence_incomplete"
		coverage.Category = "partial"
		exec.ParseStatus = "incomplete"
		exec.FailureCode = topCode
		exec.Reason = truncateText(coverage.Reason, 240)
		if catalogMandatory(pr.Severity) {
			out.Failures = append(out.Failures, report.Failure{
				Kind: "coverage", Rule: r.ID, Message: coverage.Reason, ReasonCode: topCode,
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

// runPlanRule 执行 M6.2 本地分析计划，合并静态、产物与外部证据结果。
func runPlanRule(opt Options, pr planRule, matched []config.File, sh *factsShared, started time.Time) factsOutcome {
	r := pr.Rule
	pl := r.Plan
	coverage := report.Coverage{ID: r.ID, Files: len(matched), Engine: r.Engine}
	exec := report.Execution{
		Tool: "facts.v1", Operation: "plan", RequestedMode: opt.analysisMode(), ActualMode: "plan",
		Files: len(matched), StartedAt: started.UTC().Format(time.RFC3339Nano),
		Entry: r.PlanPath, ToolDigest: pl.Digest, Source: "local-plan",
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
		return finish(factsOutcome{Failures: []report.Failure{{Kind: "config", Rule: r.ID, Message: coverage.Reason, ReasonCode: "config_error"}}})
	}
	rels := make([]string, 0, len(matched))
	for _, f := range matched {
		rels = append(rels, filepath.ToSlash(f.Rel))
	}
	sort.Strings(rels)
	evidenceLoaded := false
	var evidenceResult facts.EvidenceResult
	var evOnce sync.Once
	loadEvidence := func() facts.EvidenceResult {
		evOnce.Do(func() {
			evidenceResult = facts.LoadProductionEvidence(sh.wsRoot, spec, facts.Bindings{
				RuleID: r.ID, RuleDigest: r.ContentDigest, Project: opt.Project, Target: opt.Target,
				SourceDigest: sh.sourceDigest,
				CollectorApproved: func(name, digest string) bool {
					return trust.IsApprovedCollector(sh.wsRoot, name, digest)
				},
			})
			evidenceLoaded = true
		})
		return evidenceResult
	}
	pctx := plan.Context{
		Root: opt.Root, WorkspaceRoot: sh.wsRoot,
		PolicyRoot: filepath.Join(sh.wsRoot, filepath.FromSlash(r.SourceRoot)),
		Project:    opt.Project, Target: opt.Target, RuleID: r.ID, RuleDigest: r.ContentDigest,
		Spec: spec, Matched: rels, SourceDigest: sh.sourceDigest, Cache: sh.cache,
		Inputs: sh.approvedInputs(r),
		Stats:  &sh.stats, EvidenceLoad: loadEvidence,
	}
	outcome := plan.Execute(pl, pctx)
	if evidenceLoaded {
		sh.stats.EvidenceLoads++
	}
	in := &facts.Input{Records: outcome.Records}
	eval := facts.Evaluate(spec, in, nil)

	// 合并执行问题与求值问题；跳过由未知场景派生出的重复“缺少必需场景”。
	var issues []string
	seenIssue := map[string]bool{}
	addIssue := func(s string) {
		if s == "" || seenIssue[s] {
			return
		}
		seenIssue[s] = true
		issues = append(issues, s)
	}
	var codes []string
	seenCode := map[string]bool{}
	addCode := func(c string) {
		if c != "" && !seenCode[c] {
			seenCode[c] = true
			codes = append(codes, c)
		}
	}
	for _, iss := range outcome.Issues {
		addCode(iss.Code)
		if iss.Case != "" && strings.Contains(iss.Message, "场景 "+iss.Case) {
			addIssue(iss.Code + ": " + iss.Message)
		} else {
			addIssue(iss.Code + ": " + iss.Message)
		}
	}
	for _, iss := range eval.Issues {
		if strings.HasPrefix(iss, "缺少必需场景") && !outcome.Complete {
			continue
		}
		addIssue(iss)
	}
	if !outcome.Complete && len(issues) == 0 {
		addIssue("scenario_unresolved: 计划未能完整解析所有场景")
	}
	complete := outcome.Complete && eval.Complete

	var out factsOutcome
	seenDiag := map[string]bool{}
	addDiag := func(path string, line, col int, symbol string) {
		key := fmt.Sprintf("%s|%d|%d|%s", path, line, col, symbol)
		if seenDiag[key] {
			return
		}
		seenDiag[key] = true
		out.Diags = append(out.Diags, rawEngineDiag{RuleID: r.ID, Path: path, Line: line, Column: col, Symbol: symbol})
	}
	for _, h := range eval.Hits {
		path := h.Path
		if path == "" {
			path = r.PlanPath
			if path == "" {
				path = facts.EvidenceDir + "/" + r.ID + ".json"
			}
		}
		addDiag(path, h.Line, h.Column, fmt.Sprintf("%s:%s#%d", h.Case, h.Field, h.RecordIndex))
	}
	for _, ed := range outcome.ExtraDiags {
		sym := ed.Symbol
		if sym == "" {
			sym = ed.Message
		}
		addDiag(ed.Path, ed.Line, ed.Column, sym)
	}
	exec.ValidDiagnostics = len(out.Diags)
	out.Evidence = report.Evidence{
		Rule: r.ID, Engine: r.Engine, Kind: "plan", Level: "static+evidence",
		Source: "本地分析计划", Path: r.PlanPath,
		Detail: fmt.Sprintf("plan=%s；场景可信=%d/%d；命中=%d；额外违规=%d；完整=%t",
			pl.Digest, len(outcome.Cases), len(spec.Cases), len(eval.Hits), len(outcome.ExtraDiags), complete),
	}
	if !complete {
		topCode := topIssueCode(codes, issues)
		reason := strings.Join(issues, "；")
		coverage.State = "partial"
		coverage.Reason = "[" + topCode + "] " + reason
		coverage.ReasonCode = "evidence_incomplete"
		coverage.Category = "partial"
		exec.ParseStatus = "incomplete"
		exec.FailureCode = topCode
		exec.Reason = truncateText(coverage.Reason, 240)
		if catalogMandatory(pr.Severity) {
			out.Failures = append(out.Failures, report.Failure{
				Kind: "coverage", Rule: r.ID, Message: coverage.Reason, ReasonCode: topCode,
			})
		}
		return finish(out)
	}
	if len(out.Diags) > 0 {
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

// topIssueCode 依优先级选择稳定原因码。
func topIssueCode(codes, issues []string) string {
	priority := []string{
		"evidence_missing", "evidence_corrupt", "collector_unapproved", "evidence_expired",
		"evidence_invalid", "input_missing", "input_corrupt", "input_invalid", "baseline_missing",
		"scope_empty", "root_missing", "unknown_edges", "guard_unproven", "field_missing",
		"scenario_unresolved", "metric_missing", "metric_unsupported",
	}
	has := map[string]bool{}
	for _, c := range codes {
		has[c] = true
	}
	for _, iss := range issues {
		// 从 "code: message" 形式也提取代码
		if idx := strings.Index(iss, ":"); idx > 0 {
			prefix := strings.TrimSpace(iss[:idx])
			if !strings.ContainsAny(prefix, " ，；") {
				has[prefix] = true
			}
		}
	}
	for _, p := range priority {
		if has[p] {
			return p
		}
	}
	if len(codes) > 0 {
		return codes[0]
	}
	if len(issues) > 0 {
		return "evidence_incomplete"
	}
	return "evidence_incomplete"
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
