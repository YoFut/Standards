// Package runner 构建不可变执行计划、调用 Go 分析引擎并输出规则覆盖与故障。
//
// 文件类型：检查执行器
//
// 用法：
//
//	res := runner.Run(ctx, runner.Options{Root: root, Config: cfg, Selection: sel, Mode: "check"})
//
// 依赖方向：本包只依赖内部 catalog/config/report 与 golang.org/x/tools，不向业务源码写入。
package runner

import (
	"context"
	"strings"

	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/report"
)

// Options 表示一次检查执行所需的不可变输入。
type Options struct {
	Root      string
	Config    *config.Config
	Selection *catalog.Selection
	Mode      string
}

// Result 表示一次检查产生的全部结果。
type Result struct {
	Diagnostics []report.Diagnostic
	Coverage    []report.Coverage
	Failures    []report.Failure
	Skipped     []report.Skipped
	Tools       []report.Tool
}

// planRule 表示已实现且将交给引擎执行的规则。
type planRule struct {
	Rule     *catalog.Rule
	Severity string
}

// implementedChecks 是可信执行器注册表；声明 implemented 不等于具备执行能力。
var implementedChecks = map[string]bool{
	"go.fatal-exit":      true,
	"go.direct-print":    true,
	"local.go.deny-call": true,
}

// CheckImplemented 判断检查器 ID 是否具备真实执行器。
func CheckImplemented(check string) bool {
	return implementedChecks[check]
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
	covered := map[string]bool{}
	addCoverage := func(c report.Coverage) {
		if covered[c.ID] {
			return
		}
		covered[c.ID] = true
		res.Coverage = append(res.Coverage, c)
	}

	excludes := append(append([]string{}, opt.Config.Project.Exclude...), config.BusinessExcludePatterns(opt.Config)...)
	matched, err := config.MatchFiles(opt.Root, opt.Config.Project.Include, excludes)
	if err != nil {
		res.Failures = append(res.Failures, report.Failure{Kind: "config", Message: err.Error()})
		for _, sr := range opt.Selection.Rules {
			addCoverage(report.Coverage{ID: sr.Rule.ID, State: "failed", Files: 0, Reason: "路径扫描失败"})
		}
		return res
	}

	var matchedGo []config.File
	prodGoCount := 0
	for _, f := range matched {
		if strings.HasSuffix(strings.ToLower(f.Rel), ".go") {
			matchedGo = append(matchedGo, f)
			if !strings.HasSuffix(strings.ToLower(f.Rel), "_test.go") {
				prodGoCount++
			}
		}
	}

	var goRules []planRule
	ruleByID := map[string]planRule{}
	for _, sr := range opt.Selection.Rules {
		r := sr.Rule
		implemented := r.Status == "implemented" && catalog.EngineImplemented(r.Engine) && CheckImplemented(r.Check)
		if !implemented {
			reason := unsupportedReason(r)
			if r.Status == "implemented" && !CheckImplemented(r.Check) {
				reason = "检查器 " + r.Check + " 未登记可信执行器，声明 implemented 不构成实现证据"
			}
			if opt.Mode == "lint" {
				res.Skipped = append(res.Skipped, report.Skipped{ID: r.ID, Reason: "快速模式跳过未实现规则: " + reason})
				addCoverage(report.Coverage{ID: r.ID, State: "skipped", Files: 0, Reason: "快速模式跳过未实现规则"})
				continue
			}
			addCoverage(report.Coverage{ID: r.ID, State: "unsupported", Files: 0, Reason: reason})
			if catalog.IsMandatory(sr.Severity) {
				res.Failures = append(res.Failures, report.Failure{
					Kind:    "coverage",
					Rule:    r.ID,
					Message: "强制规则尚未实现，缺少证据: " + reason,
				})
			}
			continue
		}
		switch r.Engine {
		case "go.types":
			pr := planRule{Rule: r, Severity: sr.Severity}
			goRules = append(goRules, pr)
			ruleByID[r.ID] = pr
		default:
			addCoverage(report.Coverage{ID: r.ID, State: "failed", Files: 0, Reason: "引擎 " + r.Engine + " 未接入执行器"})
			res.Failures = append(res.Failures, report.Failure{
				Kind:    "tool",
				Rule:    r.ID,
				Message: "引擎 " + r.Engine + " 未接入执行器",
			})
		}
	}

	if len(goRules) > 0 {
		if prodGoCount == 0 {
			res.Failures = append(res.Failures, report.Failure{
				Kind:    "coverage",
				Message: "无匹配源码文件：未找到符合 include/exclude 的生产 Go 文件",
			})
			for _, pr := range goRules {
				addCoverage(report.Coverage{ID: pr.Rule.ID, State: "failed", Files: 0, Reason: "无匹配源码文件"})
			}
		} else {
			tool, toolErr := ProbeGo()
			if toolErr != nil {
				res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: toolErr.Error()})
				for _, pr := range goRules {
					addCoverage(report.Coverage{ID: pr.Rule.ID, State: "failed", Files: prodGoCount, Reason: "工具不可用: " + toolErr.Error()})
				}
			} else {
				res.Tools = append(res.Tools, report.Tool{Name: "go", Version: tool.Version, Digest: tool.Digest})
				rawDiags, engineFailures := analyzeGo(ctx, opt.Root, matchedGo, goRules)
				res.Failures = append(res.Failures, engineFailures...)
				engineFailed := len(engineFailures) > 0
				diagsByRule := map[string][]report.Diagnostic{}
				for _, rd := range rawDiags {
					pr, ok := ruleByID[rd.RuleID]
					if !ok {
						continue
					}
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
					}
					diagsByRule[rd.RuleID] = append(diagsByRule[rd.RuleID], d)
					res.Diagnostics = append(res.Diagnostics, d)
				}
				for _, pr := range goRules {
					ds := diagsByRule[pr.Rule.ID]
					switch {
					case len(ds) > 0:
						addCoverage(report.Coverage{ID: pr.Rule.ID, State: "findings", Files: prodGoCount})
					case engineFailed:
						addCoverage(report.Coverage{ID: pr.Rule.ID, State: "failed", Files: prodGoCount, Reason: "检查引擎失败，未能完成规则验证"})
					default:
						addCoverage(report.Coverage{ID: pr.Rule.ID, State: "passed", Files: prodGoCount})
					}
				}
			}
		}
	}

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
	return res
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
