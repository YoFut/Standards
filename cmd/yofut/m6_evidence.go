// 本文件实现 M6.3 只读证据命令：evidence list/status/verify，不执行采集器、不写锁或批准状态。
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/facts"
	"github.com/YoFut/Standards/internal/plan"
	"github.com/YoFut/Standards/internal/trust"
)

// evidenceRequest 表示一条 evidence.bound 请求（list/status/verify 共用）。
type evidenceRequest struct {
	Rule         string   `json:"rule"`
	RuleDigest   string   `json:"ruleDigest"`
	SourceDigest string   `json:"sourceDigest"`
	Project      string   `json:"project"`
	Target       string   `json:"target"`
	PlanDigest   string   `json:"planDigest"`
	Scenarios    []string `json:"scenarios"`
	// 以下字段仅用于 status/verify 内部使用，不序列化到 list 输出。
	rule *catalogRuleView `json:"-"`
	spec *facts.Spec      `json:"-"`
	root string           `json:"-"`
	plan *plan.Plan       `json:"-"`
}

// catalogRuleView 避免在证据命令中暴露目录内部实现细节。
type catalogRuleView struct {
	ID            string
	ContentDigest string
	Params        map[string]any
	RuleDigest    string
}

// cmdEvidence 处理 evidence list|status|verify。
func cmdEvidence(opt *cliOptions, rest []string, stdout, stderr io.Writer) int {
	if len(rest) == 0 {
		return writeCommandError(opt.format, stdout, stderr, "用法: yofut evidence list|status|verify [--format json] [--root <目录>]", 2)
	}
	sub := rest[0]
	if sub != "list" && sub != "status" && sub != "verify" {
		return writeCommandError(opt.format, stdout, stderr, "用法: yofut evidence list|status|verify", 2)
	}
	if len(rest) > 1 {
		return writeCommandError(opt.format, stdout, stderr, "evidence 命令不接受位置参数: "+strings.Join(rest[1:], " "), 2)
	}
	// 证据命令仅做声明式发现，不探测或执行外部工具。
	optCopy := *opt
	optCopy.analysisMode = "basic"
	mp, err := prepareM6Plan(opt.root, &optCopy, "")
	if err != nil {
		return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
	}
	stage := stageFromOpt(opt)
	requests, err := buildEvidenceRequests(mp)
	if err != nil {
		return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
	}
	switch sub {
	case "list":
		return outputEvidenceList(opt, stage, requests, stdout, stderr)
	case "status":
		return outputEvidenceStatus(opt, stage, requests, stdout, stderr)
	default:
		return outputEvidenceVerify(opt, stage, requests, stdout, stderr)
	}
}

// buildEvidenceRequests 构造全部 evidence.bound 请求；不读取生产证据。
func buildEvidenceRequests(mp *m6Plan) ([]evidenceRequest, error) {
	type targetInfo struct {
		project      string
		target       string
		root         string
		sourceDigest string
	}
	var targets []targetInfo
	for _, tp := range mp.Targets {
		excludes := append(append([]string{}, tp.RunnerCfg.Project.Exclude...), config.BusinessExcludePatterns(tp.RunnerCfg)...)
		files, err := config.MatchFiles(tp.Target.AbsRoot, tp.RunnerCfg.Project.Include, excludes)
		if err != nil {
			return nil, fmt.Errorf("匹配目标 %s 源码失败: %w", tp.Target.Name, err)
		}
		rels := make([]string, 0, len(files))
		for _, f := range files {
			rels = append(rels, filepath.ToSlash(f.Rel))
		}
		sort.Strings(rels)
		d, derr := facts.SourceDigest(tp.Target.AbsRoot, rels)
		if derr != nil {
			return nil, fmt.Errorf("计算目标 %s 源码摘要失败: %w", tp.Target.Name, derr)
		}
		targets = append(targets, targetInfo{project: tp.Target.Project, target: tp.Target.Name, root: tp.Target.AbsRoot, sourceDigest: d})
	}
	var out []evidenceRequest
	for _, tp := range mp.Targets {
		var ti targetInfo
		for _, t := range targets {
			if t.target == tp.Target.Name && t.project == tp.Target.Project {
				ti = t
				break
			}
		}
		for _, sr := range tp.Sel.Rules {
			r := sr.Rule
			if r.Plan == nil {
				continue
			}
			scenarios := plan.EvidenceScenarios(r.Plan)
			if len(scenarios) == 0 {
				continue
			}
			spec, serr := facts.EvaluateParams(r.ID, r.Params)
			if serr != nil {
				continue
			}
			out = append(out, evidenceRequest{
				Rule: r.ID, RuleDigest: r.ContentDigest, SourceDigest: ti.sourceDigest,
				Project: ti.project, Target: ti.target, PlanDigest: r.PlanDigest, Scenarios: scenarios,
				rule: &catalogRuleView{ID: r.ID, ContentDigest: r.ContentDigest, Params: r.Params, RuleDigest: r.ContentDigest},
				spec: spec, root: ti.root, plan: r.Plan,
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Target != out[j].Target {
			return out[i].Target < out[j].Target
		}
		return out[i].Rule < out[j].Rule
	})
	return out, nil
}

func outputEvidenceList(opt *cliOptions, stage string, reqs []evidenceRequest, stdout, stderr io.Writer) int {
	views := make([]map[string]any, 0, len(reqs))
	for _, r := range reqs {
		views = append(views, map[string]any{
			"rule": r.Rule, "ruleDigest": r.RuleDigest, "sourceDigest": r.SourceDigest,
			"project": r.Project, "target": r.Target, "planDigest": r.PlanDigest, "scenarios": r.Scenarios,
		})
	}
	if opt.format == "json" {
		return writeJSON(stdout, stderr, struct {
			Schema   int              `json:"schema"`
			Stage    string           `json:"stage"`
			Requests []map[string]any `json:"requests"`
		}{Schema: 1, Stage: stage, Requests: views})
	}
	fmt.Fprintf(stdout, "证据请求（阶段=%s，共 %d 条）\n", stage, len(views))
	for _, r := range reqs {
		fmt.Fprintf(stdout, "- %s/%s rule=%s scenarios=%s source=%s plan=%s\n", r.Project, r.Target, r.Rule, strings.Join(r.Scenarios, ","), r.SourceDigest, r.PlanDigest)
	}
	return 0
}

type evidenceStatusView struct {
	Rule         string   `json:"rule"`
	RuleDigest   string   `json:"ruleDigest"`
	SourceDigest string   `json:"sourceDigest"`
	Project      string   `json:"project"`
	Target       string   `json:"target"`
	PlanDigest   string   `json:"planDigest"`
	Scenarios    []string `json:"scenarios"`
	Status       string   `json:"status"`
	Reason       string   `json:"reason,omitempty"`
	ReasonCode   string   `json:"reasonCode,omitempty"`
}

func classifyEvidence(ev facts.EvidenceResult, deferred bool) (string, string, string) {
	if deferred {
		return "deferred", "证据步骤在当前阶段延期", "stage_deferred"
	}
	code := ""
	if len(ev.Issues) > 0 {
		// 按优先级挑选稳定原因码。
		has := map[string]bool{}
		for _, c := range ev.Codes {
			has[c] = true
		}
		for _, p := range []string{
			"evidence_missing", "artifact_missing", "collector_unapproved", "tool_unapproved",
			"evidence_expired", "evidence_unbound", "evidence_corrupt", "evidence_invalid",
		} {
			if has[p] {
				code = p
				break
			}
		}
		if code == "" {
			code = "evidence_invalid"
		}
		msg := strings.Join(ev.Issues, "；")
		switch code {
		case "evidence_missing":
			return "missing", msg, code
		case "artifact_missing":
			return "artifact_missing", msg, code
		case "collector_unapproved", "tool_unapproved":
			return "unapproved", msg, code
		case "evidence_expired":
			return "expired", msg, code
		case "evidence_unbound":
			return "unbound", msg, code
		default:
			return "invalid", msg, code
		}
	}
	if !ev.Complete {
		return "invalid", "证据不完整", "evidence_invalid"
	}
	if !ev.StrongBinding {
		return "unbound", "证据缺少可信原始记录 request 绑定", "evidence_unbound"
	}
	return "verifiable", "", ""
}

func loadRequestEvidence(req evidenceRequest, stage string, requireStrong bool) (facts.EvidenceResult, bool) {
	deferred := !plan.EvidenceStepActive(req.plan, stage)
	if deferred && !requireStrong {
		return facts.EvidenceResult{}, true
	}
	ev := facts.LoadProductionEvidence(req.root, req.spec, facts.Bindings{
		RuleID: req.Rule, RuleDigest: req.RuleDigest, Project: req.Project, Target: req.Target,
		SourceDigest: req.SourceDigest, PlanDigest: req.PlanDigest, RequiredScenarios: req.Scenarios,
		RequireStrong:     requireStrong,
		CollectorApproved: func(name, digest string) bool { return trust.VerifyCollector(req.root, name, digest) },
		ToolApproved:      func(name, digest string) bool { return trust.IsApprovedToolDigest(req.root, name, digest) },
	})
	return ev, deferred
}

func outputEvidenceStatus(opt *cliOptions, stage string, reqs []evidenceRequest, stdout, stderr io.Writer) int {
	views := make([]evidenceStatusView, 0, len(reqs))
	for _, r := range reqs {
		ev, deferred := loadRequestEvidence(r, stage, false)
		st, reason, code := classifyEvidence(ev, deferred)
		views = append(views, evidenceStatusView{
			Rule: r.Rule, RuleDigest: r.RuleDigest, SourceDigest: r.SourceDigest,
			Project: r.Project, Target: r.Target, PlanDigest: r.PlanDigest, Scenarios: r.Scenarios,
			Status: st, Reason: reason, ReasonCode: code,
		})
	}
	if opt.format == "json" {
		return writeJSON(stdout, stderr, struct {
			Schema   int                  `json:"schema"`
			Stage    string               `json:"stage"`
			Requests []evidenceStatusView `json:"requests"`
		}{Schema: 1, Stage: stage, Requests: views})
	}
	fmt.Fprintf(stdout, "证据状态（阶段=%s，共 %d 条）\n", stage, len(views))
	for _, v := range views {
		fmt.Fprintf(stdout, "- %s/%s rule=%s status=%s %s\n", v.Project, v.Target, v.Rule, v.Status, v.Reason)
	}
	return 0
}

func outputEvidenceVerify(opt *cliOptions, stage string, reqs []evidenceRequest, stdout, stderr io.Writer) int {
	type verifyView struct {
		Rule          string `json:"rule"`
		Project       string `json:"project"`
		Target        string `json:"target"`
		Status        string `json:"status"`
		Hits          int    `json:"hits"`
		Reason        string `json:"reason,omitempty"`
		ReasonCode    string `json:"reasonCode,omitempty"`
		StrongBinding bool   `json:"strongBinding"`
	}
	var views []verifyView
	hasIncomplete := false
	hasHits := false
	for _, r := range reqs {
		ev, _ := loadRequestEvidence(r, "release", true)
		st, reason, code := classifyEvidence(ev, false)
		v := verifyView{Rule: r.Rule, Project: r.Project, Target: r.Target, Status: st, Reason: reason, ReasonCode: code, StrongBinding: ev.StrongBinding}
		if st != "verifiable" {
			hasIncomplete = true
		} else {
			subset := r.spec.Subset(sliceToSet(r.Scenarios))
			eval := facts.Evaluate(subset, ev.Input, ev.InputIssues)
			v.Hits = len(eval.Hits)
			if len(eval.Issues) > 0 {
				v.Status = "invalid"
				v.Reason = strings.Join(eval.Issues, "；")
				v.ReasonCode = "evidence_invalid"
				hasIncomplete = true
			} else if len(eval.Hits) > 0 {
				v.Status = "findings"
				hasHits = true
			} else {
				v.Status = "passed"
			}
		}
		views = append(views, v)
	}
	exit := 0
	if hasIncomplete {
		exit = 2
	} else if hasHits {
		exit = 1
	}
	if opt.format == "json" {
		obj := struct {
			Schema   int          `json:"schema"`
			Stage    string       `json:"stage"`
			OK       bool         `json:"ok"`
			ExitCode int          `json:"exitCode"`
			Results  []verifyView `json:"results"`
		}{Schema: 1, Stage: stage, OK: exit == 0, ExitCode: exit, Results: views}
		if views == nil {
			obj.Results = []verifyView{}
		}
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "  ")
		_ = enc.Encode(obj)
		return exit
	}
	fmt.Fprintf(stdout, "证据验证（阶段=%s，共 %d 条，退出码=%d）\n", stage, len(views), exit)
	for _, v := range views {
		fmt.Fprintf(stdout, "- %s/%s rule=%s status=%s hits=%d strongBinding=%t %s\n", v.Project, v.Target, v.Rule, v.Status, v.Hits, v.StrongBinding, v.Reason)
	}
	return exit
}

func sliceToSet(items []string) map[string]bool {
	out := map[string]bool{}
	for _, s := range items {
		out[s] = true
	}
	return out
}

var _ = sha256.Sum256
var _ = hex.EncodeToString
