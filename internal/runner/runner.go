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
	"path/filepath"
	"sort"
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
	"go.fatal-exit":            true,
	"go.direct-print":          true,
	"go.errcheck":              true,
	"go.context":               true,
	"go.http-client":           true,
	"go.unbounded-input":       true,
	"go.sync-copy":             true,
	"go.domain-entity-types":   true,
	"go.unsafe-shell":          true,
	"db.sql-injection":         true,
	"db.global-options":        true,
	"db.tx-external-write":     true,
	"db.tx-network-wait":       true,
	"db.rows-affected":         true,
	"db.unbounded-query":       true,
	"db.gin-bind-entity":       true,
	"local.go.deny-call":       true,
	"base.tool-lock":           true,
	"base.suppression":         true,
	"base.required-checks":     true,
	"base.test-reachable":      true,
	"base.sensitive-output":    true,
	"base.tls-verification":    true,
	"ts.config":                true,
	"ts.explicit-any":          true,
	"ts.nonnull-index":         true,
	"ts.exact-optional":        true,
	"ts.untrusted-json":        true,
	"ts.promise-handling":      true,
	"js.dynamic-code":          true,
	"js.loose-equality":        true,
	"js.console":               true,
	"web.html-injection":       true,
	"web.secret-exposure":      true,
	"web.resource-cleanup":     true,
	"react.hooks":              true,
	"react.html-and-mutation":  true,
	"react.keys-derived-state": true,
	"vue.template-safety":      true,
	"vue.computed-render":      true,
	"vue.watch-cleanup":        true,
	"node.shell-buffer":        true,
	"node.sync-api":            true,
	"node.lockfile-install":    true,
	"c.unsafe-stdlib":          true,
	"c.protocol-parse":         true,
	"c.dynamic-stack":          true,
	"c.format-return":          true,
	"c.conversion":             true,
	"c.frozen-protocol-wire":   true,
	"c.stack-usage":            true,
	"cpp.exceptions-rtti":      true,
	"cpp.unchecked-cast":       true,
	"cpp.nontrivial-memop":     true,
	"rust.unwrap":              true,
	"rust.panic-macros":        true,
	"rust.unsafe-module":       true,
	"rust.unsafe-doc":          true,
	"rust.ffi-types":           true,
	"rust.indexing":            true,
	"rust.arithmetic":          true,
	"rust.large-stack":         true,
	"rust.must-use-static-mut": true,
	"contract.golden":          true,
}

// CheckImplemented 判断检查器 ID 是否具备真实执行器。
func CheckImplemented(check string) bool {
	return implementedChecks[check]
}

// engineHandler 表示一个已登记语言引擎的执行入口。
type engineHandler func(ctx context.Context, root string, opt Options, matched []config.File, rules []planRule) engineResult

// analyzeGoEngine 探测 Go 工具并执行 Go 语义分析器。
func analyzeGoEngine(ctx context.Context, root string, opt Options, matched []config.File, rules []planRule) engineResult {
	var res engineResult
	tool, err := ProbeGo()
	if err != nil {
		res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: err.Error()})
		return res
	}
	res.Tools = append(res.Tools, report.Tool{Name: "go", Version: tool.Version, Digest: tool.Digest})
	var goFiles []config.File
	for _, f := range matched {
		if strings.HasSuffix(strings.ToLower(f.Rel), ".go") {
			goFiles = append(goFiles, f)
		}
	}
	diags, failures := analyzeGo(ctx, root, goFiles, rules)
	res.Diags = append(res.Diags, diags...)
	res.Failures = append(res.Failures, failures...)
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

	groups := map[string][]planRule{}
	ruleByID := map[string]planRule{}
	var base003 *planRule
	for _, sr := range opt.Selection.Rules {
		r := sr.Rule
		implemented := (r.Status == "implemented" || r.Status == "partial") && catalog.EngineImplemented(r.Engine) && CheckImplemented(r.Check)
		if !implemented {
			reason := unsupportedReason(r)
			if (r.Status == "implemented" || r.Status == "partial") && !CheckImplemented(r.Check) {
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
				addCoverage(report.Coverage{ID: pr.Rule.ID, State: "failed", Files: 0, Reason: "无匹配源码文件"})
			}
			continue
		}
		out := engineHandlers[engineName](ctx, opt.Root, opt, matched, group)
		res.Failures = append(res.Failures, out.Failures...)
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
		diagsByRule := map[string][]report.Diagnostic{}
		for _, rd := range out.Diags {
			pr, ok := ruleByID[rd.RuleID]
			if !ok {
				continue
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
			}
			diagsByRule[rd.RuleID] = append(diagsByRule[rd.RuleID], d)
			res.Diagnostics = append(res.Diagnostics, d)
		}
		for _, pr := range group {
			ds := diagsByRule[pr.Rule.ID]
			if out.NotApplicable != nil {
				if reason, ok := out.NotApplicable[pr.Rule.ID]; ok {
					addCoverage(report.Coverage{ID: pr.Rule.ID, State: "not_applicable", Files: 0, Reason: reason})
					continue
				}
			}
			switch {
			case len(ds) > 0:
				c := report.Coverage{ID: pr.Rule.ID, State: "findings", Files: filesCount}
				if pr.Rule.Status == "partial" {
					c.Reason = "部分实现: " + strings.Join(pr.Rule.Uncovered, "；")
				}
				addCoverage(c)
			case engineFailed:
				addCoverage(report.Coverage{ID: pr.Rule.ID, State: "failed", Files: filesCount, Reason: "检查引擎失败，未能完成规则验证"})
			default:
				c := report.Coverage{ID: pr.Rule.ID, State: "passed", Files: filesCount}
				if pr.Rule.Status == "partial" {
					c.Reason = "部分实现: " + strings.Join(pr.Rule.Uncovered, "；")
				}
				addCoverage(c)
			}
		}
	}

	// YF-BASE-003：必需检查未执行/无匹配/工具异常却声称通过的元规则。
	if base003 != nil {
		var problems []string
		if len(res.Failures) > 0 {
			problems = append(problems, "存在执行故障")
		}
		coverageState := map[string]string{}
		coverageFiles := map[string]int{}
		for _, c := range res.Coverage {
			coverageState[c.ID] = c.State
			coverageFiles[c.ID] = c.Files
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
			case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".vue":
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
