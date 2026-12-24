// Package runner 构建不可变执行计划、调度各语言引擎并输出规则覆盖与故障。
//
// 文件类型：检查执行器
//
// 用法：
//
//	res := runner.Run(ctx, runner.Options{Root: root, Config: cfg, Selection: sel, Mode: "check"})
//
// 依赖方向：本包只依赖内部 catalog/config/report 与标准库、golang.org/x/tools，不向业务源码写入。
package runner

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/facts"
	"github.com/YoFut/Standards/internal/progress"
	"github.com/YoFut/Standards/internal/report"
)

// Options 表示一次检查执行所需的不可变输入。
type Options struct {
	Root         string
	Config       *config.Config
	Selection    *catalog.Selection
	Mode         string
	AnalysisMode string
	Project      string
	Target       string
	Kind         string
	SingleFile   string
	// ToolSelections 保存由上层统一计划解析并批准的外部工具；键为工具名。
	ToolSelections map[string]ToolSelection
	// WorkspaceRoot 是信任审批文件所在的工作区根（绝对路径）。
	WorkspaceRoot string
	// PIO 是 PlatformIO 工程解析结果；非 PlatformIO 目标为 nil。
	PIO *PIOInfo
	// Rust 是隔离 Rust 工具链执行规格；未配置时为 nil。
	Rust *RustToolchainSpec
	// Observer 接收执行过程事件（可为 nil）；事件不改变结果语义。
	Observer progress.Observer
	// Stage 是 M6.3 当前检查阶段（static/ci/release）。
	Stage string
}

// Result 表示一次检查产生的全部结果。
type Result struct {
	Diagnostics  []report.Diagnostic
	Coverage     []report.Coverage
	Failures     []report.Failure
	Skipped      []report.Skipped
	Tools        []report.Tool
	Evidence     []report.Evidence
	Capabilities []report.Capability
	Resolution   []report.ResolutionEntry
	Executions   []report.Execution
	Warnings     []report.ToolWarning
	Analysis     []report.AnalysisStatusEntry
}

// planRule 表示已实现且将交给引擎执行的规则。
type planRule struct {
	Rule     *catalog.Rule
	Severity string
}

// implementedChecks 是可信执行器注册表；声明 implemented 不等于具备执行能力。
var implementedChecks = map[string]string{
	"base.required-checks":     "base.policy",
	"base.sensitive-output":    "base.policy",
	"base.suppression":         "base.policy",
	"base.test-reachable":      "base.policy",
	"base.tls-verification":    "base.policy",
	"base.tool-lock":           "base.policy",
	"c.conversion":             "c.ast",
	"c.dynamic-stack":          "c.ast",
	"c.format-return":          "c.ast",
	"c.frozen-protocol-wire":   "c.ast",
	"c.protocol-parse":         "c.ast",
	"c.stack-usage":            "c.ast",
	"c.unsafe-stdlib":          "c.ast",
	"contract.golden":          "contract",
	"cpp.exceptions-rtti":      "c.ast",
	"cpp.nontrivial-memop":     "c.ast",
	"cpp.unchecked-cast":       "c.ast",
	"db.gin-bind-entity":       "go.types",
	"db.global-options":        "go.types",
	"db.rows-affected":         "go.types",
	"db.sql-injection":         "go.types",
	"db.tx-external-write":     "go.types",
	"db.tx-network-wait":       "go.types",
	"db.unbounded-query":       "go.types",
	"go.context":               "go.types",
	"go.direct-print":          "go.types",
	"go.domain-entity-types":   "go.types",
	"go.errcheck":              "go.types",
	"go.fatal-exit":            "go.types",
	"go.http-client":           "go.types",
	"go.sync-copy":             "go.types",
	"go.unbounded-input":       "go.types",
	"go.unsafe-shell":          "go.types",
	"js.console":               "js.ast",
	"js.dynamic-code":          "js.ast",
	"js.loose-equality":        "js.ast",
	"local.go.deny-call":       "go.types",
	"local.js.deny-call":       "js.ast",
	"node.lockfile-install":    "js.ast",
	"node.shell-buffer":        "js.ast",
	"node.sync-api":            "js.ast",
	"react.hooks":              "js.ast",
	"react.html-and-mutation":  "js.ast",
	"react.keys-derived-state": "js.ast",
	"rust.arithmetic":          "rust.diag",
	"rust.ffi-types":           "rust.diag",
	"rust.indexing":            "rust.diag",
	"rust.large-stack":         "rust.diag",
	"rust.must-use-static-mut": "rust.diag",
	"rust.panic-macros":        "rust.diag",
	"rust.unsafe-doc":          "rust.diag",
	"rust.unsafe-module":       "rust.diag",
	"rust.unwrap":              "rust.diag",
	"ts.config":                "js.ast",
	"ts.exact-optional":        "js.ast",
	"ts.explicit-any":          "js.ast",
	"ts.nonnull-index":         "js.ast",
	"ts.promise-handling":      "js.ast",
	"ts.untrusted-json":        "js.ast",
	"vue.computed-render":      "js.ast",
	"vue.template-safety":      "js.ast",
	"vue.watch-cleanup":        "js.ast",
	"web.html-injection":       "js.ast",
	"web.resource-cleanup":     "js.ast",
	"web.secret-exposure":      "js.ast",
}

// CheckImplemented 判断检查器 ID 是否具备真实执行器。
func CheckImplemented(check string) bool {
	return implementedChecks[check] != ""
}

// engineHandler 表示一个已登记语言引擎的执行入口。
type engineHandler func(ctx context.Context, root string, opt Options, matched []config.File, rules []planRule) engineResult

// analyzeGoEngine 在 basic 模式执行内置语法分析，在 auto/native 按批准工具执行类型分析。
func analyzeGoEngine(ctx context.Context, root string, opt Options, matched []config.File, rules []planRule) engineResult {
	var goFiles []config.File
	for _, f := range matched {
		if strings.HasSuffix(strings.ToLower(f.Rel), ".go") {
			goFiles = append(goFiles, f)
		}
	}
	mode := opt.analysisMode()
	started := time.Now()
	basicOpt := opt
	if mode != "basic" {
		// auto/native 的语义路径会提供细粒度进度，基础语法分析不单独推进同一引擎进度。
		basicOpt.Observer = nil
	}
	res := analyzeGoBasic(ctx, root, goFiles, rules, basicOpt)
	res.Evidence = append(res.Evidence, report.Evidence{
		Rule: "", Engine: "go.types", Kind: "builtin", Level: "syntax", Source: "go/parser+go/ast",
	})
	baseExec := report.Execution{
		Tool: "go", Operation: "syntax", RequestedMode: mode, ActualMode: "basic",
		Files: len(goFiles), StartedAt: started.UTC().Format(time.RFC3339Nano), FinishedAt: time.Now().UTC().Format(time.RFC3339Nano),
		DurationMs: time.Since(started).Milliseconds(), ExitCode: 0, ParseStatus: "ok", ValidDiagnostics: len(res.Diags),
	}
	if mode == "basic" {
		res.Executions = append(res.Executions, baseExec)
		return res
	}
	var goPath, version, digest, source string
	if ts, ok := opt.toolSelection("go"); ok {
		if !ts.Available {
			res.Capabilities = append(res.Capabilities, report.Capability{
				Tool: "go", Name: "go/types", Installed: false, Available: false, Optional: mode != "native",
				Reason: ts.Reason,
			})
			if mode == "native" {
				res.Failures = append(res.Failures, report.Failure{
					Kind: "tool", Message: "原生 Go 工具不可用: " + ts.Reason, ReasonCode: "tool_not_installed",
				})
			} else {
				baseExec.ParseStatus = "skipped"
				baseExec.FailureCode = "tool_not_installed"
				baseExec.Reason = ts.Reason
				res.Executions = append(res.Executions, baseExec)
			}
			return res
		}
		goPath, version, digest, source = ts.Path, ts.Version, ts.Digest, ts.Source
	} else {
		tool, err := ProbeGo()
		if err != nil {
			res.Capabilities = append(res.Capabilities, report.Capability{
				Tool: "go", Name: "go/types", Installed: false, Available: false, Optional: mode != "native", Reason: err.Error(),
			})
			if mode == "native" {
				res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: "原生 Go 工具不可用: " + err.Error(), ReasonCode: "tool_not_installed"})
			} else {
				baseExec.ParseStatus = "skipped"
				baseExec.FailureCode = "tool_not_installed"
				baseExec.Reason = err.Error()
				res.Executions = append(res.Executions, baseExec)
			}
			return res
		}
		goPath, version, digest, source = tool.Path, tool.Version, tool.Digest, "system PATH"
	}
	res.Tools = append(res.Tools, report.Tool{Name: "go", Version: version, Digest: digest})
	res.Capabilities = append(res.Capabilities, report.Capability{
		Tool: "go", Name: "go/types", Installed: true, Available: true,
		Version: version, Digest: digest, Source: source,
	})
	nativeStart := time.Now()
	if mismatch, detail := checkGoToolchain(root, version); mismatch {
		res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: detail, ReasonCode: "toolchain_mismatch"})
		res.Executions = append(res.Executions, report.Execution{
			Tool: "go", Operation: "typecheck", RequestedMode: mode, ActualMode: "native",
			ToolVersion: version, ToolDigest: digest, Entry: goPath, Source: source,
			Files: len(goFiles), StartedAt: nativeStart.UTC().Format(time.RFC3339Nano), FinishedAt: time.Now().UTC().Format(time.RFC3339Nano),
			DurationMs: time.Since(nativeStart).Milliseconds(), ExitCode: 1, ParseStatus: "failed", FailureCode: "toolchain_mismatch", Reason: detail,
		})
		return res
	}
	toolIdentity := goToolIdentity{Path: goPath, Version: version, Digest: digest, Source: source}
	diags, failures, goFacts := analyzeGoAt(ctx, root, goFiles, rules, toolIdentity, opt)
	res.Facts = goFacts
	res.Diags = append(res.Diags, diags...)
	res.Failures = append(res.Failures, failures...)
	res.Evidence = append(res.Evidence, report.Evidence{
		Engine: "go.types", Kind: "native", Level: "types", Source: "go/packages+go/types",
		Path: filepath.Base(goPath), Native: true,
	})
	exec := report.Execution{
		Tool: "go", Operation: "typecheck", RequestedMode: mode, ActualMode: "native",
		ToolVersion: version, ToolDigest: digest, Entry: goPath, Source: source,
		Files: len(goFiles), StartedAt: nativeStart.UTC().Format(time.RFC3339Nano), FinishedAt: time.Now().UTC().Format(time.RFC3339Nano),
		DurationMs: time.Since(nativeStart).Milliseconds(), ExitCode: 0, ParseStatus: "ok", ValidDiagnostics: len(diags),
	}
	if goFacts != nil {
		exec.Adapter = "go-packages"
		exec.OutputDigest = goFacts.Digest()
		exec.ContextDigests = factsContextDigests(goFacts)
		exec.Capabilities = factsCapabilityMap(goFacts)
	}
	if len(failures) > 0 {
		exec.ExitCode = 1
		exec.ParseStatus = "failed"
		first := failures[0]
		for _, f := range failures {
			if f.Kind == "compile" {
				first = f
				break
			}
		}
		exec.FailureCode = failureReasonCode(first.Kind, first.Message)
		exec.Reason = truncateText(first.Message, 240)
	}
	res.Executions = append(res.Executions, exec)
	return res
}

var engineHandlers = map[string]engineHandler{
	"go.types":    analyzeGoEngine,
	"base.policy": analyzeBase,
	"js.ast":      analyzeJS,
	"c.ast":       analyzeC,
	"rust.diag":   analyzeRust,
	"contract":    analyzeContract,
}

// Run 执行所选预设的全部已实现规则，未实现强制项按覆盖故障处理。
//
// 参数：
//   - ctx：执行上下文
//   - opt：项目根、配置、规则选择与模式（check 或 lint）
//
// 返回：诊断、覆盖、故障、跳过项与工具信息；不修改业务源码。
func Run(ctx context.Context, opt Options) Result {
	var res Result
	emit := func(ev progress.Event) {
		if opt.Observer != nil {
			opt.Observer.OnEvent(ev)
		}
	}
	covered := map[string]bool{}
	addCoverage := func(c report.Coverage) {
		if c.Project == "" {
			c.Project = opt.Project
		}
		if c.Target == "" {
			c.Target = opt.Target
		}
		if c.ReasonCode == "" {
			switch c.State {
			case "unsupported":
				c.ReasonCode = "unsupported_rule"
			case "skipped":
				c.ReasonCode = "skipped"
			case "findings":
				c.ReasonCode = "rule_violation"
			case "passed":
				c.ReasonCode = "verified"
			case "failed":
				switch {
				case strings.Contains(c.Reason, "无匹配"):
					c.ReasonCode = "no_matching_files"
				case strings.Contains(c.Reason, "配置") || strings.Contains(c.Reason, "路径"):
					c.ReasonCode = "config_error"
				default:
					c.ReasonCode = "tool_failed"
				}
			}
		}
		key := c.Project + "|" + c.Target + "|" + c.ID
		if covered[key] {
			return
		}
		covered[key] = true
		res.Coverage = append(res.Coverage, c)
	}
	var matched []config.File
	emitProgress(opt, progress.Event{Phase: "target-prep", Message: "匹配源码文件", LocalDone: 0, LocalTotal: 2, Unit: "steps"})
	if opt.SingleFile != "" {
		rel, relErr := config.SafeSingleFile(opt.Root, opt.SingleFile)
		if relErr != nil {
			res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: opt.SingleFile, Message: relErr.Error(), Project: opt.Project, Target: opt.Target, ReasonCode: "parse_error"})
			for _, sr := range opt.Selection.Rules {
				addCoverage(report.Coverage{ID: sr.Rule.ID, State: "failed", Files: 0, Reason: "单文件目标无效"})
			}
			return res
		}
		matched = []config.File{{Rel: rel, Abs: filepath.Join(opt.Root, filepath.FromSlash(rel))}}
	} else {
		excludes := append(append([]string{}, opt.Config.Project.Exclude...), config.BusinessExcludePatterns(opt.Config)...)
		var err error
		matched, err = config.MatchFiles(opt.Root, opt.Config.Project.Include, excludes)
		if err != nil {
			res.Failures = append(res.Failures, report.Failure{Kind: "config", Message: err.Error(), Project: opt.Project, Target: opt.Target, ReasonCode: "config_error"})
			for _, sr := range opt.Selection.Rules {
				addCoverage(report.Coverage{ID: sr.Rule.ID, State: "failed", Files: 0, Reason: "路径扫描失败", ReasonCode: "config_error"})
			}
			return res
		}
	}

	emitProgress(opt, progress.Event{Phase: "target-prep", Message: "计算源码摘要", LocalDone: 1, LocalTotal: 2, Unit: "steps"})
	var beforeDigests map[string]string
	if executionPolicyFor(opt).SourceFilesystem == "readonly" {
		beforeDigests = digestMatchedFiles(opt.Root, matched)
	}
	emitProgress(opt, progress.Event{Phase: "target-prep", Message: "准备分析引擎", LocalDone: 2, LocalTotal: 2, Unit: "steps"})
	groups := map[string][]planRule{}
	ruleByID := map[string]planRule{}
	var base003 *planRule
	var factsRules []planRule
	for _, sr := range opt.Selection.Rules {
		r := sr.Rule
		if r.Evaluator() == facts.EvaluatorName {
			pr := planRule{Rule: r, Severity: sr.Severity}
			ruleByID[r.ID] = pr
			factsRules = append(factsRules, pr)
			continue
		}
		if expected, ok := implementedChecks[r.Check]; ok && expected != r.Engine {
			reason := "检查器 " + r.Check + " 必须绑定引擎 " + expected
			addCoverage(report.Coverage{ID: r.ID, State: "failed", Reason: reason})
			res.Failures = append(res.Failures, report.Failure{Kind: "config", Rule: r.ID, Message: reason})
			continue
		}
		implemented := (r.Status == "implemented" || r.Status == "partial") && catalog.EngineImplemented(r.Engine) && CheckImplemented(r.Check)
		if !implemented {
			reason := unsupportedReason(r)
			if (r.Status == "implemented" || r.Status == "partial") && !CheckImplemented(r.Check) {
				reason = "检查器 " + r.Check + " 未登记可信执行器，声明 implemented 不构成实现证据"
			}
			if opt.Mode == "lint" {
				res.Skipped = append(res.Skipped, report.Skipped{ID: r.ID, Reason: "快速模式跳过未实现规则: " + reason})
				addCoverage(report.Coverage{ID: r.ID, State: "skipped", Files: 0, Reason: "快速模式跳过未实现规则", Category: "not_executed"})
				continue
			}
			category := "not_executed"
			if r.Status == "planned" {
				category = "planned"
			}
			addCoverage(report.Coverage{ID: r.ID, State: "unsupported", Files: 0, Reason: reason, Category: category})
			if catalog.IsMandatory(sr.Severity) {
				res.Failures = append(res.Failures, report.Failure{
					Kind:    "coverage",
					Rule:    r.ID,
					Message: "强制规则尚未实现，缺少证据: " + reason,
				})
			}
			continue
		}
		if _, ok := engineHandlers[r.Engine]; !ok {
			addCoverage(report.Coverage{ID: r.ID, State: "failed", Files: 0, Reason: "引擎 " + r.Engine + " 未接入执行器"})
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Rule: r.ID, Message: "引擎 " + r.Engine + " 未接入执行器"})
			continue
		}
		pr := planRule{Rule: r, Severity: sr.Severity}
		ruleByID[r.ID] = pr
		if r.Check == "base.required-checks" {
			prCopy := pr
			base003 = &prCopy
			continue
		}
		groups[r.Engine] = append(groups[r.Engine], pr)
	}

	engineNames := make([]string, 0, len(groups))
	for name := range groups {
		engineNames = append(engineNames, name)
	}
	sort.Strings(engineNames)
	seenDiag := map[string]bool{}
	for _, engineName := range engineNames {
		group := groups[engineName]
		filesCount, hasApplicable := engineApplicableCount(engineName, matched)
		if !hasApplicable {
			res.Failures = append(res.Failures, report.Failure{
				Kind:    "coverage",
				Message: "无匹配源码文件：引擎 " + engineName + " 未找到适用源码",
			})
			for _, pr := range group {
				addCoverage(report.Coverage{ID: pr.Rule.ID, State: "failed", Files: 0, Reason: "无匹配源码文件", Category: "not_executed"})
			}
			continue
		}
		emit(progress.Event{Kind: progress.KindEngineStart, Project: opt.Project, Target: opt.Target, Engine: engineName, Files: filesCount, Rules: len(group)})
		engineStart := time.Now()
		out, ok := callEngineSafe(engineName, engineHandlers[engineName], ctx, opt.Root, opt, matched, group)
		if ok {
			enrichNativeFacts(engineName, opt.Root, opt, matched, &out, group...)
		}
		if !ok {
			reason := "引擎 " + engineName + " 内部异常，已隔离"
			fail := report.Failure{Kind: "tool", Project: opt.Project, Target: opt.Target, Message: reason, ReasonCode: "engine_panic"}
			res.Failures = append(res.Failures, fail)
			emit(progress.Event{Kind: progress.KindEngineEnd, Project: opt.Project, Target: opt.Target, Engine: engineName, Files: filesCount, Rules: len(group), Failures: 1, Duration: time.Since(engineStart), Message: reason})
			emit(progress.Event{Kind: progress.KindFailure, Project: opt.Project, Target: opt.Target, ReasonCode: fail.ReasonCode, Message: fail.Message, Severity: "error"})
			for _, pr := range group {
				addCoverage(report.Coverage{ID: pr.Rule.ID, State: "failed", Reason: reason, Project: opt.Project, Target: opt.Target, Engine: pr.Rule.Engine, ReasonCode: "engine_panic", Category: "execution_failed"})
			}
			continue
		}
		taggedFailures := tagFailures(out.Failures, opt)
		res.Failures = append(res.Failures, taggedFailures...)
		for _, f := range taggedFailures {
			emit(progress.Event{Kind: progress.KindFailure, Project: opt.Project, Target: opt.Target, Path: f.Path, RuleID: f.Rule, ReasonCode: f.ReasonCode, Message: f.Message, Severity: "error"})
		}
		res.Evidence = append(res.Evidence, tagEvidence(out.Evidence, opt)...)
		res.Executions = append(res.Executions, out.Executions...)
		taggedCaps := tagCapabilities(out.Capabilities, opt)
		res.Capabilities = append(res.Capabilities, taggedCaps...)
		for _, c := range taggedCaps {
			emit(progress.Event{Kind: progress.KindCapability, Project: opt.Project, Target: opt.Target, Engine: c.Tool, Capability: c.Name, Tool: c.Tool, Optional: c.Optional, State: capabilityState(c), Message: c.Reason})
		}
		res.Resolution = append(res.Resolution, tagResolution(out.Resolution, opt)...)
		for _, t := range out.Tools {
			dup := false
			for _, existing := range res.Tools {
				if existing.Name == t.Name {
					dup = true
				}
			}
			if !dup {
				res.Tools = append(res.Tools, t)
			}
		}
		engineFailed := len(out.Failures) > 0
		engineEv := evidenceFromEngine(engineName, opt, out)
		res.Analysis = append(res.Analysis, evidenceCapabilityEntries(opt, engineName, engineEv)...)
		hitsByRule := map[string]int{}
		for _, rd := range out.Diags {
			hitsByRule[rd.RuleID]++
		}
		stageNow := normalizeStageOpt(opt.Stage)
		ruleGates := map[string]ruleGate{}
		for _, pr := range group {
			ruleGates[pr.Rule.ID] = evaluateRuleGate(pr.Rule, engineEv, opt.analysisMode(), stageNow, hitsByRule[pr.Rule.ID] > 0)
		}
		diagsByRule := map[string][]report.Diagnostic{}
		for _, rd := range out.Diags {
			pr, ok := ruleByID[rd.RuleID]
			if !ok {
				continue
			}
			gate := ruleGates[rd.RuleID]
			if gate.Verdict == "unknown" || gate.Verdict == "not_applicable" {
				continue
			}
			// 证据完整时，低层回退不得把同名/近似模式升级为确认违规：
			// 词法回退始终抑制；词法/语法级结果在规则要求类型/调用等语义能力时同样抑制。
			if pr.Rule.HasRequirement() && gate.Verdict == "" {
				lowLevel := rd.Origin == diagOriginLexicalFallback ||
					((rd.Origin == diagOriginSyntax || rd.Origin == diagOriginStructural) && ruleRequiresSemanticEvidence(pr.Rule))
				if lowLevel {
					continue
				}
			}
			key := rd.RuleID + "|" + rd.Path + "|" + itoa(rd.Line) + "|" + itoa(rd.Column) + "|" + rd.Symbol
			if seenDiag[key] {
				continue
			}
			seenDiag[key] = true
			d := report.Diagnostic{
				ID:       rd.RuleID,
				Severity: pr.Severity,
				Path:     rd.Path,
				Line:     rd.Line,
				Column:   rd.Column,
				Symbol:   rd.Symbol,
				Message:  pr.Rule.Title,
				Remedy:   pr.Rule.Remedy,
				Engine:   pr.Rule.Engine,
				Project:  opt.Project,
				Target:   opt.Target,
			}
			if gate.Verdict == "candidate" || rd.Verdict == "candidate" {
				d.Verdict = "candidate"
			}
			diagsByRule[rd.RuleID] = append(diagsByRule[rd.RuleID], d)
			res.Diagnostics = append(res.Diagnostics, d)
			emit(progress.Event{Kind: progress.KindDiagnostic, Project: opt.Project, Target: opt.Target, Engine: pr.Rule.Engine, RuleID: rd.RuleID, Severity: pr.Severity, Path: rd.Path, Line: rd.Line, Column: rd.Column, Symbol: rd.Symbol, Message: pr.Rule.Title})
		}
		diagCount, eCount, wCount, fCount := 0, 0, 0, 0
		for _, rd := range out.Diags {
			if pr, ok := ruleByID[rd.RuleID]; ok {
				diagCount++
				switch pr.Severity {
				case "forbid":
					fCount++
				case "error":
					eCount++
				case "warn":
					wCount++
				}
			}
		}
		emit(progress.Event{Kind: progress.KindEngineEnd, Project: opt.Project, Target: opt.Target, Engine: engineName, Files: filesCount, Rules: len(group), Diagnostics: diagCount, Forbids: fCount, Errors: eCount, Warns: wCount, Failures: len(out.Failures), Duration: time.Since(engineStart)})
		for _, pr := range group {
			ds := diagsByRule[pr.Rule.ID]
			gate := ruleGates[pr.Rule.ID]
			if gate.Verdict != "" {
				c := report.Coverage{ID: pr.Rule.ID, State: "partial", Files: filesCount, Engine: pr.Rule.Engine}
				block := applyGateToCoverage(&c, gate)
				addCoverage(c)
				if block {
					res.Failures = append(res.Failures, report.Failure{
						Kind: "coverage", Rule: pr.Rule.ID, Message: gate.Reason, ReasonCode: "capability_missing",
					})
				}
				continue
			}
			if out.NotApplicable != nil {
				if reason, ok := out.NotApplicable[pr.Rule.ID]; ok {
					c := report.Coverage{ID: pr.Rule.ID, State: "not_applicable", Files: 0, Reason: reason, Category: "not_executed"}
					if pr.Rule.HasRequirement() {
						c.Verdict = "not_applicable"
						c.RequiredEvidence = gate.Required
						c.EvidenceLevel = gate.EvidenceLevel
						c.AnalysisStatus = "complete"
						c.EvidenceCoverage = gate.Coverage
					}
					addCoverage(c)
					continue
				}
			}
			switch {
			case len(ds) > 0:
				c := report.Coverage{ID: pr.Rule.ID, State: "findings", Files: filesCount, Category: "violation"}
				if pr.Rule.HasRequirement() {
					c.Verdict = "violation"
					c.RequiredEvidence = gate.Required
					c.EvidenceLevel = gate.EvidenceLevel
					c.AnalysisStatus = "complete"
					c.EvidenceCoverage = gate.Coverage
				}
				if pr.Rule.Status == "partial" {
					c.Reason = "部分实现: " + strings.Join(pr.Rule.Uncovered, "；")
					c.Category = "partial"
				}
				addCoverage(c)
			case engineFailed:
				c := report.Coverage{ID: pr.Rule.ID, State: "failed", Files: filesCount, Reason: "检查引擎失败，未能完成规则验证", Category: "execution_failed"}
				if pr.Rule.HasRequirement() {
					c.Verdict = "unknown"
					c.RequiredEvidence = gate.Required
					c.EvidenceLevel = "insufficient"
					errStatus := "failed"
					if engineEv.AnalysisState != "" {
						errStatus = engineEv.AnalysisState
					}
					c.AnalysisStatus = errStatus
					c.ReasonCode = "capability_missing"
				}
				addCoverage(c)
			default:
				c := report.Coverage{ID: pr.Rule.ID, State: "passed", Files: filesCount, Category: "passed"}
				if pr.Rule.HasRequirement() {
					c.Verdict = "pass"
					c.RequiredEvidence = gate.Required
					c.EvidenceLevel = gate.EvidenceLevel
					c.AnalysisStatus = "complete"
					c.EvidenceCoverage = gate.Coverage
				}
				if pr.Rule.Status == "partial" {
					c.Reason = "部分实现: " + strings.Join(pr.Rule.Uncovered, "；")
					c.Category = "partial"
				}
				addCoverage(c)
			}
		}
	}

	// facts-v1/计划规则：每目标一次进度组与一次源码摘要，共享解析缓存与证据加载。
	if len(factsRules) > 0 {
		emit(progress.Event{Kind: progress.KindEngineStart, Project: opt.Project, Target: opt.Target, Engine: "facts.v1", Files: len(matched), Rules: len(factsRules)})
		start := time.Now()
		wsRoot := opt.WorkspaceRoot
		if wsRoot == "" {
			wsRoot = opt.Root
		}
		shared := newFactsShared(opt, matched, wsRoot)
		failGroups := map[string][]report.Failure{}
		var failOrder []string
		dCount, fCount := 0, 0
		for i, pr := range factsRules {
			emitProgress(opt, progress.Event{Phase: "engine", Engine: "facts.v1", Message: "执行分析计划", LocalDone: i, LocalTotal: len(factsRules), Unit: "rules"})
			out := runFactsRulePrepared(opt, pr, matched, shared)
			taggedFailures := tagFailures(out.Failures, opt)
			res.Failures = append(res.Failures, taggedFailures...)
			fCount += len(taggedFailures)
			for _, f := range taggedFailures {
				code := f.ReasonCode
				if code == "" {
					code = f.Kind
				}
				if _, ok := failGroups[code]; !ok {
					failOrder = append(failOrder, code)
				}
				failGroups[code] = append(failGroups[code], f)
			}
			for _, rd := range out.Diags {
				key := rd.RuleID + "|" + rd.Path + "|" + itoa(rd.Line) + "|" + itoa(rd.Column) + "|" + strings.ReplaceAll(rd.Symbol, "::", ".")
				if seenDiag[key] {
					continue
				}
				seenDiag[key] = true
				d := report.Diagnostic{
					ID: rd.RuleID, Severity: pr.Severity, Path: rd.Path, Line: rd.Line, Column: rd.Column, Symbol: rd.Symbol,
					Message: pr.Rule.Title, Remedy: pr.Rule.Remedy, Engine: pr.Rule.Engine, Project: opt.Project, Target: opt.Target,
				}
				res.Diagnostics = append(res.Diagnostics, d)
				dCount++
				emit(progress.Event{Kind: progress.KindDiagnostic, Project: opt.Project, Target: opt.Target, Engine: pr.Rule.Engine, RuleID: rd.RuleID, Severity: pr.Severity, Path: rd.Path, Line: rd.Line, Column: rd.Column, Symbol: rd.Symbol, Message: pr.Rule.Title})
			}
			addCoverage(out.Coverage)
			if out.Evidence.Kind != "" {
				res.Evidence = append(res.Evidence, tagEvidence([]report.Evidence{out.Evidence}, opt)...)
			}
			res.Executions = append(res.Executions, out.Executions...)
			res.Warnings = append(res.Warnings, out.Warnings...)
		}
		// 失败事件按原因码合并，避免逐规则进度风暴。
		for _, code := range failOrder {
			group := failGroups[code]
			firstMsg := strings.TrimPrefix(group[0].Message, "["+code+"] ")
			msg := firstMsg
			if len(group) > 1 {
				msg = fmt.Sprintf("%d 条规则失败: %s", len(group), firstMsg)
			}
			emit(progress.Event{Kind: progress.KindFailure, Project: opt.Project, Target: opt.Target, ReasonCode: code, Message: msg, Severity: "error", Failures: len(group)})
		}
		emit(progress.Event{Kind: progress.KindEngineEnd, Project: opt.Project, Target: opt.Target, Engine: "facts.v1", Files: len(matched), Rules: len(factsRules), Diagnostics: dCount, Failures: fCount, Duration: time.Since(start)})
	}

	// YF-BASE-003：必需检查未执行/无匹配/工具异常却声称通过的元规则。
	if base003 != nil {
		var problems []string
		if len(res.Failures) > 0 {
			problems = append(problems, "存在执行故障")
		}
		coverageState := map[string]string{}
		coverageFiles := map[string]int{}
		coverageCode := map[string]string{}
		for _, c := range res.Coverage {
			coverageState[c.ID] = c.State
			coverageFiles[c.ID] = c.Files
			coverageCode[c.ID] = c.ReasonCode
		}
		for _, sr := range opt.Selection.Rules {
			if sr.Rule.ID == base003.Rule.ID {
				continue
			}
			if !catalog.IsMandatory(sr.Severity) {
				continue
			}
			state, ok := coverageState[sr.Rule.ID]
			if !ok {
				problems = append(problems, sr.Rule.ID+" 未执行")
				continue
			}
			if state == "deferred" {
				continue
			}
			if state == "partial" && semanticBoundaryCode(coverageCode[sr.Rule.ID]) {
				continue
			}
			switch state {
			case "passed", "findings":
				if coverageFiles[sr.Rule.ID] == 0 {
					problems = append(problems, sr.Rule.ID+" 无匹配文件")
				}
			default:
				if opt.Mode != "lint" || state != "skipped" {
					problems = append(problems, sr.Rule.ID+" 状态为 "+state)
				}
			}
		}
		if len(problems) > 0 {
			d := report.Diagnostic{
				ID:       base003.Rule.ID,
				Severity: base003.Severity,
				Path:     config.ConfigFileName,
				Line:     1,
				Column:   1,
				Message:  base003.Rule.Title,
				Remedy:   base003.Rule.Remedy,
				Engine:   base003.Rule.Engine,
			}
			res.Diagnostics = append(res.Diagnostics, d)
			addCoverage(report.Coverage{ID: base003.Rule.ID, State: "findings", Files: len(matched), Reason: strings.Join(problems, "；")})
		} else {
			addCoverage(report.Coverage{ID: base003.Rule.ID, State: "passed", Files: len(matched)})
		}
	}

	sourceVerified := false
	sourceModified := false
	if beforeDigests != nil {
		after := digestMatchedFiles(opt.Root, matched)
		changed := diffFileDigests(beforeDigests, after)
		sourceVerified = true
		if len(changed) > 0 {
			sourceModified = true
			res.Failures = append(res.Failures, report.Failure{
				Kind: "tool", Project: opt.Project, Target: opt.Target,
				Message:    "执行过程修改了受检源码（违反 sourceFilesystem=readonly）: " + strings.Join(changed, ", "),
				ReasonCode: "source_modified",
			})
		}
	}
	res.Executions = attachExecutionPolicy(opt, res.Executions, sourceVerified, sourceModified)
	res.Failures = tagFailures(res.Failures, opt)
	if res.Diagnostics == nil {
		res.Diagnostics = []report.Diagnostic{}
	}
	if res.Coverage == nil {
		res.Coverage = []report.Coverage{}
	}
	if res.Failures == nil {
		res.Failures = []report.Failure{}
	}
	if res.Skipped == nil {
		res.Skipped = []report.Skipped{}
	}
	if res.Tools == nil {
		res.Tools = []report.Tool{}
	}
	if res.Evidence == nil {
		res.Evidence = []report.Evidence{}
	}
	if res.Capabilities == nil {
		res.Capabilities = []report.Capability{}
	}
	if res.Resolution == nil {
		res.Resolution = []report.ResolutionEntry{}
	}
	if res.Executions == nil {
		res.Executions = []report.Execution{}
	}
	return res
}

// itoa 避免在多个文件重复导入 strconv。
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// engineApplicableCount 返回引擎适用的文件数与是否存在匹配源码。
func engineApplicableCount(engine string, matched []config.File) (int, bool) {
	count := 0
	for _, f := range matched {
		ext := strings.ToLower(filepath.Ext(f.Rel))
		base := strings.ToLower(filepath.Base(f.Rel))
		switch engine {
		case "go.types":
			if ext == ".go" && !strings.HasSuffix(base, "_test.go") {
				count++
			}
		case "js.ast":
			switch ext {
			case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts", ".vue":
				count++
			}
		case "c.ast":
			switch ext {
			case ".c", ".cc", ".cpp", ".cxx", ".h", ".hpp", ".hh", ".su":
				count++
			}
		case "rust.diag":
			if ext == ".rs" {
				count++
			}
		default:
			count++
		}
	}
	return count, count > 0
}

// unsupportedReason 描述未实现规则的缺失证据或未覆盖条件。
func unsupportedReason(r *catalog.Rule) string {
	switch r.Status {
	case "planned":
		if len(r.MissingEvidence) > 0 {
			return "计划中（planned），缺失证据: " + strings.Join(r.MissingEvidence, "；")
		}
		return "计划中（planned），检查器尚未实现"
	case "partial":
		if len(r.Uncovered) > 0 {
			return "部分实现，未覆盖条件: " + strings.Join(r.Uncovered, "；")
		}
		return "部分实现，存在未覆盖条件"
	default:
		return "规则状态 " + r.Status + " 未实现"
	}
}

// capabilityState 返回能力状态的稳定文本，供进度渲染使用。
func capabilityState(c report.Capability) string {
	if c.Available {
		return "available"
	}
	if c.Optional {
		return "optional-missing"
	}
	return "missing"
}
