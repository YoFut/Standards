// 本文件实现规则最低证据判定：把引擎执行能力映射到 requires/requires_any，
// 计算规则判定状态与分析执行状态，并在缺失时执行 fallback/on_missing 策略。
package runner

import (
	"fmt"
	"sort"
	"strings"

	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/factsproto"
	"github.com/YoFut/Standards/internal/plan"
	"github.com/YoFut/Standards/internal/report"
)

const (
	capTypeInformation = factsproto.CapReceiverType
	capResolvedSymbols = factsproto.CapResolvedSymbols
	capResolvedCalls   = factsproto.CapCallResolved
	capDataflow        = factsproto.CapDataflowProvenance
)

// engineEvidence 表示一次引擎执行可提供的能力状态与语言范围。
type engineEvidence struct {
	Languages     []string
	Caps          map[string]string
	HasEvidence   bool
	AnalysisState string // 可选覆盖：toolchain_mismatch / untrusted / failed
	Reason        string
	Coverage      *report.EvidenceCoverage
}

// ruleGate 表示单条规则的证据判定结果；Verdict 为空表示证据满足，由命中情况决定。
type ruleGate struct {
	Required       []string
	Missing        []string
	Status         string
	AnalysisStatus string
	Action         string
	Verdict        string
	Block          bool
	Reason         string
	ReasonCode     string
	EvidenceLevel  string
	Coverage       *report.EvidenceCoverage
}

// engineLanguages 返回引擎覆盖的语言标识。
func engineLanguages(engine string) []string {
	switch engine {
	case "go.types":
		return []string{"go"}
	case "rust.diag":
		return []string{"rust"}
	case "c.ast":
		return []string{"c", "cpp"}
	case "js.ast":
		return []string{"typescript", "javascript"}
	case "base.policy":
		return []string{"any", "go", "rust", "c", "cpp", "typescript", "javascript"}
	case "contract":
		return []string{"any"}
	default:
		return []string{"any"}
	}
}

// nativeExecState 汇总引擎原生执行记录的成败状态。
func nativeExecState(out engineResult, op string) (ran bool, ok bool, failed bool, failureCode string) {
	for _, ex := range out.Executions {
		if ex.ActualMode != "native" {
			continue
		}
		if op != "" && ex.Operation != op {
			continue
		}
		ran = true
		switch ex.ParseStatus {
		case "ok", "ok_json", "diagnostics", "passed", "findings":
			if ex.ExitCode == 0 || ex.ParseStatus == "diagnostics" || ex.ParseStatus == "findings" {
				ok = true
			}
		case "skipped", "deferred":
			// 未实际执行原生工具。
		default:
			failed = true
			if failureCode == "" {
				failureCode = ex.FailureCode
			}
		}
	}
	return ran, ok, failed, failureCode
}

// evidenceFromEngine 根据引擎类型、模式与执行记录推导能力状态。
//
// 原生工具不可用或未批准时只保留 L1 能力，绝不把“没运行”当成完整语义。
func evidenceFromEngine(engine string, opt Options, out engineResult) engineEvidence {
	mode := opt.analysisMode()
	ev := engineEvidence{
		Languages: engineLanguages(engine),
		Caps:      map[string]string{},
	}
	set := func(capID, status string) { ev.Caps[capID] = status }
	fillUnavailable := func() {
		for _, id := range []string{
			factsproto.CapNativeCompileDiagnostics, capTypeInformation,
			capResolvedSymbols, capResolvedCalls,
			factsproto.CapCallGraph, factsproto.CapConstantEvaluation, factsproto.CapArrayBoundKind, capDataflow,
		} {
			if _, ok := ev.Caps[id]; !ok {
				set(id, string(factsproto.StatusUnavailable))
			}
		}
	}
	switch engine {
	case "go.types":
		set(factsproto.CapSyntaxAST, string(factsproto.StatusComplete))
		if mode != "basic" {
			_, ok, failed, code := nativeExecState(out, "typecheck")
			switch {
			case ok:
				set(factsproto.CapNativeCompileDiagnostics, string(factsproto.StatusComplete))
				set(capTypeInformation, string(factsproto.StatusComplete))
				set(capResolvedSymbols, string(factsproto.StatusComplete))
				set(capResolvedCalls, string(factsproto.StatusComplete))
				set(factsproto.CapConstantEvaluation, string(factsproto.StatusComplete))
				set(factsproto.CapCallGraph, string(factsproto.StatusPartial))
				set(capDataflow, string(factsproto.StatusUnavailable))
			case failed:
				set(factsproto.CapNativeCompileDiagnostics, string(factsproto.StatusComplete))
				set(capTypeInformation, string(factsproto.StatusPartial))
				set(capResolvedSymbols, string(factsproto.StatusPartial))
				set(capResolvedCalls, string(factsproto.StatusPartial))
				set(factsproto.CapConstantEvaluation, string(factsproto.StatusPartial))
				ev.AnalysisState = analysisFromFailureCode(code)
				ev.Reason = "Go 类型加载存在失败，语义能力按部分覆盖处理"
			default:
				if mode == "native" {
					ev.AnalysisState = string(factsproto.StatusFailed)
					ev.Reason = "原生 Go 工具未执行"
				}
			}
		}
	case "rust.diag":
		set(factsproto.CapSyntaxAST, string(factsproto.StatusPartial))
		if mode != "basic" {
			_, ok, failed, code := nativeExecState(out, "clippy")
			switch {
			case ok:
				set(factsproto.CapSyntaxAST, string(factsproto.StatusComplete))
				set(factsproto.CapNativeCompileDiagnostics, string(factsproto.StatusComplete))
			case failed:
				set(factsproto.CapNativeCompileDiagnostics, string(factsproto.StatusFailed))
				ev.AnalysisState = analysisFromFailureCode(code)
				ev.Reason = "Rust 原生诊断执行失败"
			default:
				if mode == "native" {
					ev.AnalysisState = string(factsproto.StatusFailed)
					ev.Reason = "Rust 原生诊断未执行"
				}
			}
		}
	case "c.ast":
		set(factsproto.CapSyntaxAST, string(factsproto.StatusPartial))
		if mode != "basic" {
			_, ok, failed, code := nativeExecState(out, "syntax")
			targetKnown := false
			for _, ex := range out.Executions {
				if ex.ToolchainTarget != "" {
					targetKnown = true
				}
			}
			if targetKnown || (opt.PIO != nil && opt.PIO.Primary != nil) {
				set(factsproto.CapTargetContext, string(factsproto.StatusComplete))
			} else {
				set(factsproto.CapTargetContext, string(factsproto.StatusUnavailable))
			}
			switch {
			case ok:
				set(factsproto.CapSyntaxAST, string(factsproto.StatusComplete))
				set(factsproto.CapNativeCompileDiagnostics, string(factsproto.StatusComplete))
			case failed:
				set(factsproto.CapNativeCompileDiagnostics, string(factsproto.StatusFailed))
				ev.AnalysisState = analysisFromFailureCode(code)
				ev.Reason = "C/C++ 目标编译诊断执行失败"
			default:
				if mode == "native" {
					ev.AnalysisState = string(factsproto.StatusFailed)
					ev.Reason = "C/C++ 目标编译工具未执行"
				}
			}
		}
	case "js.ast":
		set(factsproto.CapSyntaxAST, string(factsproto.StatusPartial))
		if mode != "basic" {
			_, ok, failed, code := nativeExecState(out, "typecheck")
			switch {
			case ok:
				set(factsproto.CapNativeCompileDiagnostics, string(factsproto.StatusComplete))
				set(factsproto.CapSyntaxAST, string(factsproto.StatusComplete))
			case failed:
				set(factsproto.CapNativeCompileDiagnostics, string(factsproto.StatusFailed))
				ev.AnalysisState = analysisFromFailureCode(code)
				ev.Reason = "TypeScript 原生诊断执行失败"
			default:
				if mode == "native" {
					ev.AnalysisState = string(factsproto.StatusFailed)
					ev.Reason = "TypeScript 原生诊断未执行"
				}
			}
		}
	case "base.policy":
		set(factsproto.CapSyntaxAST, string(factsproto.StatusPartial))
	case "contract":
		set(factsproto.CapSyntaxAST, string(factsproto.StatusUnavailable))
	default:
		set(factsproto.CapSyntaxAST, string(factsproto.StatusUnavailable))
	}
	// 引擎未记录目标上下文时，按 unknown 处理而不是猜测。
	if engine == "go.types" {
		set(factsproto.CapTargetContext, string(factsproto.StatusPartial))
	}
	if f := out.Facts; f != nil {
		cs := func(v string) string { return factsproto.NormalizeStatus(v) }
		set(factsproto.CapSyntaxAST, cs(f.Capabilities.Syntax))
		set(factsproto.CapNativeCompileDiagnostics, cs(f.Capabilities.NativeDiagnostics))
		set(capTypeInformation, cs(f.Capabilities.TypeInformation))
		set(capResolvedSymbols, cs(f.Capabilities.ResolvedSymbols))
		set(capResolvedCalls, cs(f.Capabilities.ResolvedCalls))
		set(factsproto.CapConstantEvaluation, cs(f.Capabilities.ConstantEvaluation))
		set(factsproto.CapCallGraph, cs(f.Capabilities.CallGraph))
		if f.Capabilities.ArrayBoundKind != "" {
			set(factsproto.CapArrayBoundKind, cs(f.Capabilities.ArrayBoundKind))
		}
		set(capDataflow, cs(f.Capabilities.Dataflow))
		if f.Context.Target != "" || (f.Context.GOOS != "" && f.Context.GOARCH != "") {
			set(factsproto.CapTargetContext, string(factsproto.StatusComplete))
		} else {
			set(factsproto.CapTargetContext, string(factsproto.StatusUnavailable))
		}
		ev.Coverage = &report.EvidenceCoverage{
			DiscoveredFiles: f.Coverage.DiscoveredFiles,
			AnalyzedFiles:   f.Coverage.AnalyzedFiles,
			UnknownFiles:    f.Coverage.UnknownFiles,
		}
		if f.Capabilities.TypeInformation == string(factsproto.StatusFailed) && ev.AnalysisState == "" {
			ev.AnalysisState = string(factsproto.StatusFailed)
			ev.Reason = "语义事实加载失败"
		}
		if f.Capabilities.NativeDiagnostics == string(factsproto.StatusFailed) && ev.AnalysisState == "" {
			ev.AnalysisState = string(factsproto.StatusFailed)
			ev.Reason = "原生诊断执行失败"
		}
	}
	fillUnavailable()
	return ev
}

func analysisFromFailureCode(code string) string {
	switch strings.ToLower(code) {
	case "":
		return string(factsproto.StatusFailed)
	case "tool_timeout", "tool_crashed", "tool_failed", "parse_error", "invalid_json":
		return string(factsproto.StatusFailed)
	case "tool_unapproved", "untrusted", "approval_missing":
		return "untrusted"
	case "toolchain_mismatch", "target_mismatch", "unsupported_toolchain":
		return "toolchain_mismatch"
	case "tool_not_installed", "tool_missing", "unsupported":
		return string(factsproto.StatusUnsupported)
	default:
		return string(factsproto.StatusPartial)
	}
}

// ruleRequiresSemanticEvidence 判断规则是否声明了需要类型/调用/常量等语义事实的最低证据。
func ruleRequiresSemanticEvidence(r *catalog.Rule) bool {
	if r == nil {
		return false
	}
	for _, id := range r.RequiredCapabilities() {
		_, base, ok := factsproto.ParseCapabilityID(id)
		if !ok {
			continue
		}
		switch base {
		case factsproto.CapCallResolved, factsproto.CapReceiverType, factsproto.CapResolvedSymbols,
			factsproto.CapConstantEvaluation, factsproto.CapArrayBoundKind,
			factsproto.CapCallGraph, factsproto.CapDataflowProvenance:
			return true
		}
	}
	return false
}

// capabilityStatusFromEvidence 解析规则能力在引擎证据下的状态。
func capabilityStatusFromEvidence(capID string, ev engineEvidence) (string, string) {
	lang, base, ok := factsproto.ParseCapabilityID(capID)
	if !ok {
		return string(factsproto.StatusFailed), "能力标识非法: " + capID
	}
	if base == factsproto.CapEvidenceBound {
		if ev.HasEvidence {
			return string(factsproto.StatusComplete), "已绑定生产证据"
		}
		return string(factsproto.StatusUnavailable), "缺少已绑定生产证据"
	}
	if base == factsproto.CapFileExists || base == factsproto.CapSourceProductionScope {
		return string(factsproto.StatusComplete), "内置文件与范围事实"
	}
	if lang != "" && !languageMatches(ev.Languages, lang) {
		return string(factsproto.StatusUnavailable), "引擎不覆盖语言 " + lang
	}
	if base == factsproto.CapArrayBoundKind {
		if st, ok := ev.Caps[factsproto.CapArrayBoundKind]; ok && strings.TrimSpace(st) != "" {
			return factsproto.NormalizeStatus(st), "引擎数组边界事实能力状态"
		}
		typeStatus := factsproto.NormalizeStatus(ev.Caps[factsproto.CapReceiverType])
		constStatus := factsproto.NormalizeStatus(ev.Caps[factsproto.CapConstantEvaluation])
		return factsproto.WeakestStatus(typeStatus, constStatus), "引擎能力状态 array.bound_kind"
	}
	st := factsproto.NormalizeStatus(ev.Caps[base])
	return st, "引擎能力状态 " + base
}

func languageMatches(langs []string, want string) bool {
	for _, l := range langs {
		if l == "any" || l == want {
			return true
		}
	}
	return false
}

func statusToAnalysisStatus(capStatus string) string {
	switch factsproto.NormalizeStatus(capStatus) {
	case string(factsproto.StatusComplete):
		return "complete"
	case string(factsproto.StatusPartial):
		return "partial"
	case string(factsproto.StatusUnsupported):
		return "unsupported"
	case string(factsproto.StatusUnavailable):
		return "unsupported"
	default:
		return "failed"
	}
}

// evaluateRuleGate 计算规则证据要求；Verdict 为空表示证据满足。
func evaluateRuleGate(r *catalog.Rule, ev engineEvidence, mode, stage string, hasHits bool) ruleGate {
	if r == nil || !r.HasRequirement() {
		lvl := ""
		if r != nil {
			lvl = r.EvidenceLevel()
		}
		return ruleGate{EvidenceLevel: lvl, AnalysisStatus: "complete"}
	}
	g := ruleGate{
		Required:      append([]string{}, r.RequiredCapabilities()...),
		EvidenceLevel: "partial",
		Coverage:      ev.Coverage,
	}
	var missing []string
	weakest := string(factsproto.StatusComplete)
	for _, id := range r.Requires {
		st, _ := capabilityStatusFromEvidence(id, ev)
		if !factsproto.Complete(st) {
			missing = append(missing, id+"("+st+")")
			weakest = factsproto.WeakestStatus(weakest, st)
		}
	}
	if len(r.RequiresAny) > 0 {
		anyOK := false
		anyWeakest := string(factsproto.StatusComplete)
		for _, id := range r.RequiresAny {
			st, _ := capabilityStatusFromEvidence(id, ev)
			if factsproto.Complete(st) {
				anyOK = true
				break
			}
			anyWeakest = factsproto.WeakestStatus(anyWeakest, st)
		}
		if !anyOK {
			for _, id := range r.RequiresAny {
				st, _ := capabilityStatusFromEvidence(id, ev)
				missing = append(missing, id+"("+st+")")
			}
			weakest = factsproto.WeakestStatus(weakest, anyWeakest)
		}
	}
	g.Missing = missing
	g.Status = weakest
	coverageGap := len(missing) == 0 && ev.Coverage != nil && ev.Coverage.UnknownFiles > 0
	if coverageGap {
		g.Missing = append(g.Missing, fmt.Sprintf("coverage(unknownFiles=%d)", ev.Coverage.UnknownFiles))
		g.Status = string(factsproto.StatusPartial)
	}
	if len(missing) == 0 && !coverageGap {
		g.AnalysisStatus = "complete"
		g.EvidenceLevel = "complete"
		return g
	}
	g.AnalysisStatus = statusToAnalysisStatus(weakest)
	if coverageGap {
		g.AnalysisStatus = "partial"
	}
	if ev.AnalysisState != "" && ev.AnalysisState != "complete" {
		g.AnalysisStatus = ev.AnalysisState
	}
	g.Action = r.OnMissingFor(mode, stage)
	fallback := r.FallbackFor(mode, stage)
	g.ReasonCode = "capability_missing"
	g.Reason = "缺少必需能力: " + strings.Join(g.Missing, "、") + "（分析状态=" + g.AnalysisStatus + "）"
	if coverageGap {
		g.ReasonCode = "coverage_gap"
		g.Reason = fmt.Sprintf("必需覆盖范围内存在 %d 个未分析文件（分析状态=%s）", ev.Coverage.UnknownFiles, g.AnalysisStatus)
	}
	switch g.Action {
	case "block":
		g.Block = true
		g.Verdict = "unknown"
		g.EvidenceLevel = "insufficient"
	case "candidate":
		if hasHits {
			g.Verdict = "candidate"
			g.EvidenceLevel = "candidate"
		} else {
			g.Verdict = "unknown"
			g.EvidenceLevel = "insufficient"
		}
	case "skip":
		g.Verdict = "unknown"
		g.ReasonCode = "capability_missing"
		g.EvidenceLevel = "insufficient"
	case "not_applicable":
		g.Verdict = "not_applicable"
		g.EvidenceLevel = "insufficient"
	default:
		if hasHits && fallback == "candidate" {
			g.Verdict = "candidate"
			g.EvidenceLevel = "candidate"
		} else if fallback == "not_applicable" {
			g.Verdict = "not_applicable"
			g.EvidenceLevel = "insufficient"
		} else if fallback == "skip" {
			g.Verdict = "unknown"
			g.EvidenceLevel = "insufficient"
		} else {
			g.Verdict = "unknown"
			g.EvidenceLevel = "insufficient"
		}
	}
	if g.AnalysisStatus == "" || g.AnalysisStatus == "complete" {
		g.AnalysisStatus = "unsupported"
	}
	return g
}

// applyGateToCoverage 把判定结果写入覆盖项；返回是否应阻断。
func applyGateToCoverage(c *report.Coverage, g ruleGate) bool {
	c.RequiredEvidence = append([]string{}, g.Required...)
	c.MissingCapabilities = append([]string{}, g.Missing...)
	c.EvidenceLevel = g.EvidenceLevel
	if g.AnalysisStatus != "" {
		c.AnalysisStatus = g.AnalysisStatus
	}
	if g.Coverage != nil {
		c.EvidenceCoverage = g.Coverage
	}
	if g.Verdict == "" {
		return false
	}
	c.Verdict = g.Verdict
	switch g.Verdict {
	case "candidate":
		c.State = "findings"
		c.Category = "candidate"
		c.Reason = g.Reason
		c.ReasonCode = g.ReasonCode
	case "unknown":
		switch g.Action {
		case "skip":
			c.State = "skipped"
			c.Category = "not_executed"
		case "not_applicable":
			c.State = "not_applicable"
			c.Category = "not_executed"
		default:
			c.State = "partial"
			c.Category = "partial"
		}
		c.Reason = g.Reason
		c.ReasonCode = g.ReasonCode
	case "not_applicable":
		c.State = "not_applicable"
		c.Category = "not_executed"
		c.Reason = g.Reason
		c.ReasonCode = g.ReasonCode
	}
	return g.Block
}

// planOpKinds 判断计划是否包含调用图或数据流类步骤，用于保守声明部分 L4 能力。
func planOpKinds(pl *plan.Plan) (hasGraph bool, hasFlow bool) {
	if pl == nil {
		return false, false
	}
	for _, st := range pl.Steps {
		if strings.HasPrefix(st.Op, "graph.") || strings.HasPrefix(st.Op, "module.edges") || strings.HasPrefix(st.Op, "call.") || strings.HasPrefix(st.Op, "symbol.") {
			hasGraph = true
		}
		if strings.HasPrefix(st.Op, "flow.") || strings.HasPrefix(st.Op, "dataflow.") {
			hasFlow = true
		}
	}
	return hasGraph, hasFlow
}

// evidenceCapabilityEntries 把引擎能力映射为报告分析状态条目，保持确定顺序。
func evidenceCapabilityEntries(opt Options, engine string, ev engineEvidence) []report.AnalysisStatusEntry {
	keys := make([]string, 0, len(ev.Caps))
	for k := range ev.Caps {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lang := ""
	if len(ev.Languages) > 0 {
		lang = ev.Languages[0]
	}
	out := make([]report.AnalysisStatusEntry, 0, len(keys))
	for _, k := range keys {
		out = append(out, report.AnalysisStatusEntry{
			Project: opt.Project, Target: opt.Target, Language: lang,
			Capability: k, Status: ev.Caps[k], Reason: ev.Reason,
		})
	}
	return out
}

// gateForFactsOutcome 为 facts-v1/计划规则计算判定并应用门禁。
func gateForFactsOutcome(r *catalog.Rule, caps map[string]string, hasEvidence bool, opt Options, stage string, hasHits bool) ruleGate {
	ev := engineEvidence{
		Languages:   []string{"any"},
		Caps:        map[string]string{},
		HasEvidence: hasEvidence,
	}
	for k, v := range caps {
		ev.Caps[k] = v
	}
	for _, id := range []string{
		factsproto.CapNativeCompileDiagnostics, capTypeInformation,
		capResolvedSymbols, capResolvedCalls,
		factsproto.CapCallGraph, factsproto.CapConstantEvaluation, factsproto.CapArrayBoundKind,
		capDataflow, factsproto.CapTargetContext,
	} {
		if _, ok := ev.Caps[id]; !ok {
			ev.Caps[id] = string(factsproto.StatusUnavailable)
		}
	}
	if _, ok := ev.Caps[factsproto.CapSyntaxAST]; !ok {
		ev.Caps[factsproto.CapSyntaxAST] = string(factsproto.StatusUnavailable)
	}
	return evaluateRuleGate(r, ev, opt.analysisMode(), stage, hasHits)
}
