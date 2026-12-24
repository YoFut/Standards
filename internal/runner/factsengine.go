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
	"github.com/YoFut/Standards/internal/factsproto"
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
	Warnings   []report.ToolWarning
}

// factsShared 是单次目标执行内 facts/plan 规则共享的只读缓存。
type factsShared struct {
	wsRoot            string
	sourceDigest      string
	sourceDigestErr   error
	sourceDigestOnce  sync.Once
	root              string
	relPaths          []string
	cache             *plan.AnalysisCache
	inputs            map[string]*plan.ApprovedInputs
	specCache         map[string]*facts.Spec
	stats             plan.Stats
	sourceDigestCount int
}

func newFactsShared(opt Options, matched []config.File, wsRoot string) *factsShared {
	sh := &factsShared{
		wsRoot: wsRoot, root: opt.Root, cache: plan.NewAnalysisCache(opt.Root),
		inputs: map[string]*plan.ApprovedInputs{}, specCache: map[string]*facts.Spec{},
	}
	for _, f := range matched {
		sh.relPaths = append(sh.relPaths, filepath.ToSlash(f.Rel))
	}
	sort.Strings(sh.relPaths)
	return sh
}

// ensureSourceDigest 惰性计算目标源码摘要；纯延期规则不触发。
func (sh *factsShared) ensureSourceDigest(root string) (string, error) {
	sh.sourceDigestOnce.Do(func() {
		if sh.root != "" {
			root = sh.root
		}
		sh.sourceDigest, sh.sourceDigestErr = facts.SourceDigest(root, sh.relPaths)
		sh.sourceDigestCount = 1
	})
	return sh.sourceDigest, sh.sourceDigestErr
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
		Rule: r.ID, Tool: "facts.v1", Operation: "evaluate", RequestedMode: opt.analysisMode(), ActualMode: "evidence",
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
	stage := normalizeStageOpt(opt.Stage)
	if plan.StageRank(stage) < plan.StageRank(plan.StageRelease) {
		coverage.State = "deferred"
		coverage.Stage = stage
		coverage.DeferredSteps = 1
		coverage.Reason = "外部证据步骤阶段 release 在当前 " + stage + " 阶段延期"
		coverage.ReasonCode = "stage_deferred"
		coverage.Category = "deferred"
		exec.ParseStatus = "deferred"
		exec.Reason = coverage.Reason
		return finish(factsOutcome{})
	}
	sourceDigest, derr := sh.ensureSourceDigest(opt.Root)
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
	ev := facts.LoadProductionEvidence(sh.wsRoot, spec, facts.Bindings{
		RuleID:        r.ID,
		RuleDigest:    r.ContentDigest,
		Project:       opt.Project,
		Target:        opt.Target,
		SourceDigest:  sourceDigest,
		RequireStrong: plan.StageRank(stage) >= plan.StageRank(plan.StageRelease),
		CollectorApproved: func(name, digest string) bool {
			return trust.IsApprovedCollector(sh.wsRoot, name, digest)
		},
		ToolApproved: func(name, digest string) bool {
			return trust.IsApprovedToolDigest(sh.wsRoot, name, digest)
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
	if r.HasRequirement() {
		syntaxStatus := string(factsproto.StatusPartial)
		if complete {
			syntaxStatus = string(factsproto.StatusComplete)
		}
		caps := map[string]string{factsproto.CapSyntaxAST: syntaxStatus}
		gate := gateForFactsOutcome(r, caps, ev.Complete && complete, opt, stage, len(eval.Hits) > 0)
		if gate.Verdict != "" {
			if gate.Verdict == "candidate" && len(out.Diags) > 0 {
				for i := range out.Diags {
					out.Diags[i].Verdict = "candidate"
				}
				c := coverage
				applyGateToCoverage(&c, gate)
				coverage = c
				exec.ValidDiagnostics = len(out.Diags)
				exec.ParseStatus = "findings"
				exec.FailureCode = "capability_missing"
				exec.Reason = truncateText(gate.Reason, 240)
				return finish(out)
			}
			out.Diags = nil
			exec.ValidDiagnostics = 0
			c := coverage
			block := applyGateToCoverage(&c, gate)
			coverage = c
			if block {
				out.Failures = append(out.Failures, report.Failure{Kind: "coverage", Rule: r.ID, Message: gate.Reason, ReasonCode: "capability_missing"})
			}
			exec.ParseStatus = "incomplete"
			exec.FailureCode = "capability_missing"
			exec.Reason = truncateText(gate.Reason, 240)
			return finish(out)
		}
		coverage.RequiredEvidence = gate.Required
		coverage.EvidenceLevel = gate.EvidenceLevel
		coverage.AnalysisStatus = "complete"
	}
	if !complete {
		topCode := topIssueCode(ev.Codes, issues)
		reason := "facts 证据不完整或不可信: " + strings.Join(dedupeStrings(issues), "；")
		coverage.State = "partial"
		coverage.Reason = "[" + topCode + "] " + reason
		coverage.ReasonCode = "evidence_incomplete"
		if semanticBoundaryCode(topCode) {
			coverage.ReasonCode = topCode
		}
		coverage.Category = "partial"
		exec.ParseStatus = "incomplete"
		exec.FailureCode = topCode
		exec.Reason = truncateText(coverage.Reason, 240)
		semantic := semanticBoundaryCode(topCode)
		if catalogMandatory(pr.Severity) && (stage == plan.StageRelease || !semantic) {
			out.Failures = append(out.Failures, report.Failure{
				Kind: "coverage", Rule: r.ID, Message: coverage.Reason, ReasonCode: topCode,
			})
		}
		if semantic && stage != plan.StageRelease {
			out.Warnings = append(out.Warnings, report.ToolWarning{
				Project: opt.Project, Target: opt.Target, Engine: r.Engine, Tool: "facts.v1",
				Title:  "语义边界未完全证明（" + topCode + "）",
				Detail: truncateText(coverage.Reason, 200), Impact: "日常保留 partial 风险提示；发布要求补足", Count: 1,
			})
		}
		return finish(out)
	}
	if len(eval.Hits) > 0 {
		coverage.State = "findings"
		coverage.ReasonCode = "rule_violation"
		coverage.Category = "violation"
		if r.HasRequirement() {
			coverage.Verdict = "violation"
		}
		exec.ParseStatus = "findings"
	} else {
		coverage.State = "passed"
		coverage.ReasonCode = "verified"
		coverage.Category = "passed"
		if r.HasRequirement() {
			coverage.Verdict = "pass"
		}
		exec.ParseStatus = "passed"
	}
	return finish(out)
}

// runPlanRule 执行 M6.2/M6.3 本地分析计划，按阶段调度活动步骤并保留延期统计。
func runPlanRule(opt Options, pr planRule, matched []config.File, sh *factsShared, started time.Time) factsOutcome {
	r := pr.Rule
	pl := r.Plan
	stage := normalizeStageOpt(opt.Stage)
	coverage := report.Coverage{ID: r.ID, Files: len(matched), Engine: r.Engine, Stage: stage}
	exec := report.Execution{
		Rule: r.ID, Tool: "facts.v1", Operation: "plan", RequestedMode: opt.analysisMode(), ActualMode: "plan",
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
	activeCases, activeIdx, deferredIdx := plan.ActiveCases(pl, stage)
	activeSet := map[int]bool{}
	for _, i := range activeIdx {
		activeSet[i] = true
	}
	stepsStatus := make([]report.PlanStepStatus, len(pl.Steps))
	for i, st := range pl.Steps {
		ps := report.PlanStepStatus{Index: i, Op: st.Op, Cases: append([]string{}, st.Cases...), Stage: st.Stage}
		if activeSet[i] {
			ps.State = "executed"
		} else {
			ps.State = "deferred"
			ps.Reason = "步骤阶段 " + st.Stage + " 在当前 " + stage + " 阶段延期"
		}
		stepsStatus[i] = ps
	}
	coverage.ActiveSteps = len(activeIdx)
	coverage.DeferredSteps = len(deferredIdx)
	coverage.Steps = stepsStatus
	if len(activeIdx) == 0 {
		coverage.State = "deferred"
		coverage.Reason = "全部步骤延期：当前 " + stage + " 阶段无活动步骤"
		coverage.ReasonCode = "stage_deferred"
		coverage.Category = "deferred"
		exec.ParseStatus = "deferred"
		exec.Reason = coverage.Reason
		return finish(factsOutcome{})
	}
	rels := make([]string, 0, len(matched))
	for _, f := range matched {
		rels = append(rels, filepath.ToSlash(f.Rel))
	}
	sort.Strings(rels)
	var evOnce sync.Once
	var evidenceResult facts.EvidenceResult
	evLoaded := false
	loadEvidence := func() facts.EvidenceResult {
		evOnce.Do(func() {
			srcDigest, derr := sh.ensureSourceDigest(opt.Root)
			if derr != nil {
				evidenceResult = facts.EvidenceResult{Input: &facts.Input{}, Issues: []string{"计算目标源码摘要失败: " + derr.Error()}, Codes: []string{"evidence_invalid"}}
				sh.stats.EvidenceLoads++
				return
			}
			evScenarios := plan.ActiveEvidenceScenarios(pl, stage)
			if len(evScenarios) == 0 {
				evScenarios = plan.EvidenceScenarios(pl)
			}
			if len(evScenarios) == 0 {
				evScenarios = spec.Cases
			}
			evidenceResult = facts.LoadProductionEvidence(sh.wsRoot, spec, facts.Bindings{
				RuleID: r.ID, RuleDigest: r.ContentDigest, Project: opt.Project, Target: opt.Target,
				SourceDigest: srcDigest, PlanDigest: pl.Digest, RequiredScenarios: evScenarios,
				RequireStrong: plan.StageRank(stage) >= plan.StageRank(plan.StageRelease),
				CollectorApproved: func(name, digest string) bool {
					return trust.VerifyCollector(sh.wsRoot, name, digest)
				},
				ToolApproved: func(name, digest string) bool {
					return trust.IsApprovedToolDigest(sh.wsRoot, name, digest)
				},
			})
			sh.stats.EvidenceLoads++
			evLoaded = true
		})
		return evidenceResult
	}
	var inputsOnce sync.Once
	var loadedInputs *plan.ApprovedInputs
	inputsLoad := func() *plan.ApprovedInputs {
		inputsOnce.Do(func() { loadedInputs = sh.approvedInputs(r) })
		return loadedInputs
	}
	pctx := plan.Context{
		Root: opt.Root, WorkspaceRoot: sh.wsRoot,
		PolicyRoot: filepath.Join(sh.wsRoot, filepath.FromSlash(r.SourceRoot)),
		Project:    opt.Project, Target: opt.Target, RuleID: r.ID, RuleDigest: r.ContentDigest,
		Spec: spec, Matched: rels,
		Cache: sh.cache, InputsLoad: inputsLoad,
		Stats: &sh.stats, EvidenceLoad: loadEvidence,
	}
	outcome := plan.ExecuteStage(pl, pctx, stage)
	activeSubset := spec.Subset(activeCases)
	in := &facts.Input{Records: outcome.Records}
	var eval facts.Result
	if activeSubset != nil && len(activeSubset.Cases) > 0 {
		eval = facts.Evaluate(activeSubset, in, nil)
	} else {
		eval = facts.Result{Complete: len(outcome.Issues) == 0}
	}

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
		addIssue(iss.Message)
	}
	for _, iss := range eval.Issues {
		if strings.HasPrefix(iss, "缺少必需场景") && !outcome.Complete {
			continue
		}
		addIssue(iss)
	}
	if !outcome.Complete && len(issues) == 0 {
		addIssue("scenario_unresolved: 计划未能完整解析活动场景")
	}
	complete := outcome.Complete && eval.Complete

	var out factsOutcome
	seenDiag := map[string]bool{}
	addDiag := func(path string, line, col int, symbol string) {
		key := fmt.Sprintf("%s|%d|%d|%s", path, line, col, strings.ReplaceAll(symbol, "::", "."))
		if seenDiag[key] {
			return
		}
		seenDiag[key] = true
		out.Diags = append(out.Diags, rawEngineDiag{RuleID: r.ID, Path: path, Line: line, Column: col, Symbol: symbol})
	}
	for _, h := range eval.Hits {
		path := h.Path
		sym := fmt.Sprintf("%s:%s#%d", h.Case, h.Field, h.RecordIndex)
		if path == "" {
			path = r.PlanPath
			if path == "" {
				path = facts.EvidenceDir + "/" + r.ID + ".json"
			}
			sym = "plan-level:" + sym
		}
		addDiag(path, h.Line, h.Column, sym)
	}
	for _, ed := range outcome.ExtraDiags {
		sym := ed.Symbol
		if sym == "" {
			sym = ed.Message
		}
		addDiag(ed.Path, ed.Line, ed.Column, sym)
	}
	exec.ValidDiagnostics = len(out.Diags)
	deferredNote := ""
	if len(deferredIdx) > 0 {
		deferredNote = fmt.Sprintf("；延期步骤=%d", len(deferredIdx))
	}
	out.Evidence = report.Evidence{
		Rule: r.ID, Engine: r.Engine, Kind: "plan", Level: "static+evidence",
		Source: "本地分析计划", Path: r.PlanPath,
		Detail: fmt.Sprintf("plan=%s；stage=%s；场景可信=%d/%d；命中=%d；额外违规=%d；完整=%t%s",
			pl.Digest, stage, len(outcome.Cases), len(activeCases), len(eval.Hits), len(outcome.ExtraDiags), complete, deferredNote),
	}
	if r.HasRequirement() {
		caps := map[string]string{
			factsproto.CapSyntaxAST:          string(factsproto.StatusPartial),
			factsproto.CapCallGraph:          string(factsproto.StatusUnavailable),
			factsproto.CapDataflowProvenance: string(factsproto.StatusUnavailable),
		}
		if outcome.Complete {
			caps[factsproto.CapSyntaxAST] = string(factsproto.StatusComplete)
		}
		hasGraph, hasFlow := planOpKinds(pl)
		if outcome.Complete && hasGraph {
			caps[factsproto.CapCallGraph] = string(factsproto.StatusPartial)
		}
		if outcome.Complete && hasFlow {
			caps[factsproto.CapDataflowProvenance] = string(factsproto.StatusPartial)
		}
		hasEvidence := evLoaded && evidenceResult.Complete && len(evidenceResult.Issues) == 0
		gate := gateForFactsOutcome(r, caps, hasEvidence, opt, stage, len(out.Diags) > 0)
		if gate.Verdict != "" {
			if gate.Verdict == "candidate" && len(out.Diags) > 0 {
				for i := range out.Diags {
					out.Diags[i].Verdict = "candidate"
				}
				c := coverage
				applyGateToCoverage(&c, gate)
				coverage = c
				exec.ValidDiagnostics = len(out.Diags)
				exec.ParseStatus = "findings"
				exec.FailureCode = "capability_missing"
				exec.Reason = truncateText(gate.Reason, 240)
				return finish(out)
			}
			out.Diags = nil
			exec.ValidDiagnostics = 0
			c := coverage
			block := applyGateToCoverage(&c, gate)
			coverage = c
			if block {
				out.Failures = append(out.Failures, report.Failure{Kind: "coverage", Rule: r.ID, Message: gate.Reason, ReasonCode: "capability_missing"})
			}
			exec.ParseStatus = "incomplete"
			exec.FailureCode = "capability_missing"
			exec.Reason = truncateText(gate.Reason, 240)
			return finish(out)
		}
		coverage.RequiredEvidence = gate.Required
		coverage.EvidenceLevel = gate.EvidenceLevel
		coverage.AnalysisStatus = "complete"
	}
	if !complete {
		topCode := topIssueCode(codes, issues)
		reason := strings.Join(issues, "；")
		coverage.State = "partial"
		coverage.Reason = "[" + topCode + "] " + reason
		coverage.ReasonCode = "evidence_incomplete"
		if semanticBoundaryCode(topCode) {
			coverage.ReasonCode = topCode
		}
		coverage.Category = "partial"
		exec.ParseStatus = "incomplete"
		exec.FailureCode = topCode
		exec.Reason = truncateText(coverage.Reason, 240)
		semantic := semanticBoundaryCode(topCode)
		if catalogMandatory(pr.Severity) && (stage == plan.StageRelease || !semantic) {
			out.Failures = append(out.Failures, report.Failure{
				Kind: "coverage", Rule: r.ID, Message: coverage.Reason, ReasonCode: topCode,
			})
		}
		if semantic && stage != plan.StageRelease {
			out.Warnings = append(out.Warnings, report.ToolWarning{
				Project: opt.Project, Target: opt.Target, Engine: r.Engine, Tool: "facts.v1",
				Title:  "语义边界未完全证明（" + topCode + "）",
				Detail: truncateText(coverage.Reason, 200), Impact: "日常保留 partial 风险提示；发布要求补足", Count: 1,
			})
		}
		return finish(out)
	}
	if len(out.Diags) > 0 {
		coverage.State = "findings"
		coverage.ReasonCode = "rule_violation"
		coverage.Category = "violation"
		if r.HasRequirement() {
			coverage.Verdict = "violation"
		}
		exec.ParseStatus = "findings"
	} else {
		coverage.State = "passed"
		coverage.ReasonCode = "verified"
		coverage.Category = "passed"
		if r.HasRequirement() {
			coverage.Verdict = "pass"
		}
		exec.ParseStatus = "passed"
	}
	return finish(out)
}

// topIssueCode 依优先级选择稳定原因码。
func topIssueCode(codes, issues []string) string {
	priority := []string{
		"evidence_missing", "evidence_corrupt", "collector_unapproved", "evidence_expired",
		"evidence_invalid", "evidence_unbound", "input_missing", "input_corrupt", "input_invalid", "baseline_missing",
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

// normalizeStageOpt 规范化执行阶段；默认 static。
func normalizeStageOpt(stage string) string {
	if _, ok := plan.NormalizeStage(stage); ok {
		return stage
	}
	return plan.StageStatic
}

// semanticBoundaryCode 判断是否为分析能力边界类原因码（非引擎异常/配置错误）。
func semanticBoundaryCode(code string) bool {
	switch code {
	case "unknown_edges", "unknown_edges_partial", "guard_unproven", "isr_unresolved", "isr_no_entry",
		"capability_missing", "coverage_gap":
		return true
	}
	return false
}
