// 本文件实现 M6 命令：三模式 check/lint、discover、doctor --deep、verify、lock 策略与兼容矩阵。
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/compat"
	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/console"
	"github.com/YoFut/Standards/internal/facts"
	"github.com/YoFut/Standards/internal/progress"
	"github.com/YoFut/Standards/internal/report"
	"github.com/YoFut/Standards/internal/runner"
	"github.com/YoFut/Standards/internal/workspace"
)

// runCheckM6 执行 M6 分析模式下的 lint/check。
func runCheckM6(opt *cliOptions, modeType string, rest []string, stdout, stderr io.Writer) int {
	mode := opt.analysisMode
	if mode == "" {
		if modeType == "lint" {
			mode = "basic"
		} else {
			mode = "auto"
		}
	}
	if mode != "basic" && mode != "auto" && mode != "native" {
		return writeCommandError(opt.format, stdout, stderr, "参数 --mode 仅支持 basic、auto 或 native，收到 "+mode, 2)
	}
	stage := stageFromOpt(opt)
	rep := report.New(modeType)
	rep.Stage = stage
	rep.AnalysisMode = mode
	finishEarly := func() int {
		rep.Finalize(false)
		return outputReport(opt, rep, stdout, stderr)
	}
	if opt.release && modeType == "lint" {
		rep.AddFailure("config", "", "", "lint 为快速静态检查，不能用于发布报告（请使用 check --release）")
		return finishEarly()
	}
	if len(rest) > 1 {
		return writeCommandError(opt.format, stdout, stderr, "check 最多接受一个位置路径参数", 2)
	}
	root := opt.root
	singleFile := ""
	if len(rest) == 1 {
		if opt.rootSet {
			return writeCommandError(opt.format, stdout, stderr, "位置参数与 --root 不能同时出现", 2)
		}
		abs, err := filepath.Abs(rest[0])
		if err != nil {
			rep.AddFailure("config", "", "", "解析位置路径失败: "+err.Error())
			return finishEarly()
		}
		st, err := os.Stat(abs)
		if err != nil {
			rep.AddFailure("config", "", "", "路径不存在或不可访问: "+rest[0])
			return finishEarly()
		}
		if st.IsDir() {
			root = filepath.Clean(abs)
		} else {
			root = filepath.Dir(abs)
			singleFile = filepath.Base(abs)
		}
	}
	if opt.release && opt.project != "" {
		rep.AddFailure("config", "", "", "release 模式不允许 --project 子集检查")
		return finishEarly()
	}
	var live *console.Renderer
	var rawObserver progress.Observer
	if opt.format == "text" {
		live = console.New(stdout, stderr, console.Options{
			Color: opt.colorMode, Progress: opt.progressMode, GroupBy: opt.groupBy, Width: opt.widthMode,
			MaxIssues: opt.maxIssues, Verbose: opt.verbose, Quiet: opt.quiet,
		})
		defer live.Close()
		rawObserver = live
	}
	prepareEmit := func(ev progress.Event) {
		if rawObserver != nil {
			rawObserver.OnEvent(ev)
		}
	}
	prepareEmit(progress.Event{Kind: progress.KindProgress, Phase: "prepare", Message: "读取配置并发现工程目标"})
	plan, err := prepareM6Plan(root, opt, singleFile, rawObserver)
	if err != nil {
		rep.AddFailure("config", "", "", err.Error())
		return finishEarly()
	}
	observer := rawObserver
	sched := buildProgressSchedule(plan)
	if observer != nil {
		observer = newProgressTracker(observer, sched)
	}
	emit := func(ev progress.Event) {
		if observer != nil {
			observer.OnEvent(ev)
		}
	}
	emit(progress.Event{Kind: progress.KindPlan, Message: fmt.Sprintf("%s · %s · %d targets", modeType, mode, len(plan.Targets))})
	// 锁校验与冻结语义。
	var lock *config.Lock
	lockPath := filepath.Join(plan.Root, config.LockFileName)
	if plan.Cfg == nil {
		if opt.frozen {
			rep.AddFailure("lock", "", "", "无配置模式没有可校验的锁文件，--frozen 返回失败")
			return finishEarly()
		}
	} else {
		lockData, readErr := os.ReadFile(lockPath)
		if readErr != nil {
			if os.IsNotExist(readErr) {
				if opt.frozen || opt.release {
					rep.AddFailure("lock", "", "", "未找到锁文件 "+config.LockFileName+"，冻结/发布检查失败；请先显式运行 yofut lock --update")
					return finishEarly()
				}
				rep.Notice = "未找到锁文件：非冻结检查仅生成本次报告"
			} else {
				rep.AddFailure("lock", "", "", "读取锁文件失败: "+readErr.Error())
				return finishEarly()
			}
		} else {
			rep.LockDigest = config.LockFileDigest(lockData)
			parsed, perr := config.UnmarshalLock(lockData)
			if perr != nil {
				rep.AddFailure("lock", "", "", perr.Error())
				return finishEarly()
			}
			lock = parsed
			strategy := ""
			if lock.Schema == config.LockSchemaVersionM6 {
				strategy = lock.Strategy
			}
			expected, eerr := buildExpectedLockM6(plan, lock, strategy, mode, stageFromOpt(opt))
			if eerr != nil {
				rep.AddFailure("lock", "", "", eerr.Error())
				return finishEarly()
			}
			if diffs := config.CompareLock(lock, expected); len(diffs) > 0 {
				planOnly := true
				migration := false
				for _, d := range diffs {
					if strings.HasPrefix(d, "[计划待迁移]") || strings.HasPrefix(d, "[计划漂移]") ||
						strings.HasPrefix(d, "[阶段待迁移]") || strings.HasPrefix(d, "[阶段漂移]") {
						if strings.HasPrefix(d, "[计划待迁移]") || strings.HasPrefix(d, "[阶段待迁移]") {
							migration = true
						}
						continue
					}
					planOnly = false
				}
				if planOnly && !opt.frozen && !opt.release {
					if migration {
						rep.Notice = joinNotice(rep.Notice, "本地分析计划或阶段表尚未写入锁文件（待迁移）：普通检查保留诊断但报告不可发布，请显式运行 yofut lock --update")
					} else {
						rep.Notice = joinNotice(rep.Notice, "本地分析计划或阶段表与锁不一致：普通检查保留诊断但报告不可发布，请显式运行 yofut lock --update")
					}
				} else {
					for _, d := range diffs {
						rep.AddFailure("lock", "", "", d)
					}
					rep.AddFailure("lock", "", "", "锁文件与当前配置、规则或本地来源不一致，请显式运行 yofut lock --update 更新锁文件")
					return finishEarly()
				}
			}
			if opt.release && lock.Schema == config.LockSchemaVersionM6 && lock.Strategy != "exact" {
				rep.AddFailure("lock", "", "", "发布需要精确锁（exact）或事先批准的独立精确工具清单；当前为范围锁，拒绝生成发布报告")
				return finishEarly()
			}
		}
	}
	if opt.release {
		for _, tp := range plan.Targets {
			if !tp.Sel.ReleaseAllowed {
				rep.AddFailure("config", "", "", "工程 "+tp.Target.Name+" 所选预设包含 release=false 的预设，拒绝生成发布报告")
			}
			for _, sr := range tp.Sel.Rules {
				if sr.Rule.Status != "implemented" {
					rep.AddFailure("coverage", sr.Rule.ID, "", "发布报告要求全部选中规则已实现，工程 "+tp.Target.Name+" 规则状态为 "+sr.Rule.Status)
				}
			}
		}
		if mode == "basic" {
			rep.AddFailure("coverage", "", "", "基础模式（basic）不能放行发布，请使用 --mode native 或完整证据")
		}
		for _, tp := range plan.Targets {
			for _, re := range tp.Resolution {
				if re.Tool == "node" || re.Status == "declarative" || re.Status == "selected" {
					continue
				}
				rep.AddFailure("coverage", "", "", "发布缺少强制原生证据: 工具 "+re.Tool+" 状态 "+re.Status+"（"+re.Reason+"）")
			}
		}
		if len(rep.Failures) > 0 {
			return finishEarly()
		}
	}

	// 汇总工程与目标元数据。
	projMap := map[string]*report.ProjectSummary{}
	var allTools []report.Tool
	seenTool := map[string]bool{}
	hasStarter := false
	hasLocal := false
	for _, tp := range plan.Targets {
		ps, ok := projMap[tp.Target.Project]
		if !ok {
			ps = &report.ProjectSummary{Name: tp.Target.Project, Root: ".", Kind: plan.WorkspaceKindHint()}
			projMap[tp.Target.Project] = ps
		}
		ps.Targets = append(ps.Targets, tp.Target.Name)
		for _, prName := range tp.Target.Presets {
			if !containsString(ps.Presets, prName) {
				ps.Presets = append(ps.Presets, prName)
			}
		}
		rep.Targets = append(rep.Targets, report.TargetSummary{
			Name: tp.Target.Name, Project: tp.Target.Project, Root: tp.Target.Root, Kind: tp.Target.Kind,
			Languages: tp.Target.Languages, Files: tp.Files, Presets: tp.Target.Presets,
			Toolchain: tp.Target.Toolchain, Ambiguous: tp.Target.Ambiguous, Ownership: tp.Target.Ownership,
		})
		for _, r := range tp.Resolution {
			r.Target = tp.Target.Name
			rep.Resolution = append(rep.Resolution, r)
		}
		for _, c := range tp.Capabilities {
			c.Target = tp.Target.Name
			rep.Capabilities = append(rep.Capabilities, c)
		}
		rep.Failures = append(rep.Failures, tp.PlanFailures...)
		rep.Observations = append(rep.Observations, tp.Observations...)
		rep.Warnings = append(rep.Warnings, tp.Warnings...)
		if hasPreset(tp.Sel, "starter-go") {
			hasStarter = true
		}
		if hasLocalRule(tp.Sel) {
			hasLocal = true
		}
		// 执行该目标。
		singleForTarget := ""
		if singleFile != "" {
			abs := filepath.Join(plan.Root, filepath.FromSlash(singleFile))
			if pathWithin(tp.Target.AbsRoot, abs) {
				if rel, err := filepath.Rel(tp.Target.AbsRoot, abs); err == nil {
					singleForTarget = filepath.ToSlash(rel)
				}
			} else {
				continue
			}
		}
		runCtx := context.Background()
		var cancel context.CancelFunc
		if opt.timeoutSec > 0 {
			runCtx, cancel = context.WithTimeout(runCtx, time.Duration(opt.timeoutSec)*time.Second)
		}
		for _, f := range tp.PlanFailures {
			emit(progress.Event{Kind: progress.KindFailure, Project: tp.Target.Project, Target: tp.Target.Name, RuleID: f.Rule, Path: f.Path, ReasonCode: f.ReasonCode, Message: f.Message, Severity: "error"})
		}
		targetStart := time.Now()
		emit(progress.Event{Kind: progress.KindTargetStart, Project: tp.Target.Project, Target: tp.Target.Name, KindName: tp.Target.Kind, Files: tp.Files, Rules: len(tp.Sel.Rules)})
		res := runner.Run(runCtx, runner.Options{
			Root: tp.Target.AbsRoot, Config: tp.RunnerCfg, Selection: tp.Sel,
			Mode: modeType, AnalysisMode: mode, Project: tp.Target.Project, Target: tp.Target.Name,
			Kind: tp.Target.Kind, SingleFile: singleForTarget, ToolSelections: tp.ToolSelections,
			WorkspaceRoot: plan.Root, PIO: tp.PIO, Rust: tp.Rust, Observer: observer, Stage: stage,
		})
		if cancel != nil {
			cancel()
		}
		tf, te, tw := 0, 0, 0
		for _, d := range res.Diagnostics {
			switch d.Severity {
			case "forbid":
				tf++
			case "error":
				te++
			case "warn":
				tw++
			}
		}
		emit(progress.Event{Kind: progress.KindTargetEnd, Project: tp.Target.Project, Target: tp.Target.Name, KindName: tp.Target.Kind, Files: tp.Files, Rules: len(tp.Sel.Rules), Forbids: tf, Errors: te, Warns: tw, Failures: len(res.Failures), Duration: time.Since(targetStart)})
		rep.Diagnostics = append(rep.Diagnostics, res.Diagnostics...)
		rep.Warnings = append(rep.Warnings, res.Warnings...)
		rep.Coverage = append(rep.Coverage, res.Coverage...)
		rep.Failures = append(rep.Failures, res.Failures...)
		rep.Skipped = append(rep.Skipped, res.Skipped...)
		for _, c := range res.Capabilities {
			c.Target = tp.Target.Name
			rep.Capabilities = append(rep.Capabilities, c)
		}
		for _, r := range res.Resolution {
			r.Target = tp.Target.Name
			rep.Resolution = append(rep.Resolution, r)
		}
		for _, t := range res.Tools {
			if !seenTool[t.Name] {
				seenTool[t.Name] = true
				allTools = append(allTools, t)
			}
		}
		for _, ex := range res.Executions {
			ex.Project = tp.Target.Project
			ex.Target = tp.Target.Name
			rep.Executions = append(rep.Executions, ex)
		}
		if mode == "auto" {
			for _, re := range tp.Resolution {
				if re.Tool == "node" || re.Status == "declarative" || re.Status == "not_probed" || re.Status == "selected" {
					continue
				}
				rep.Degraded = append(rep.Degraded, report.Degraded{
					Project: tp.Target.Project, Target: tp.Target.Name, Tool: re.Tool, Reason: re.Reason,
				})
			}
		}
		nativeEngines := map[string]bool{}
		for _, ev := range res.Evidence {
			if ev.Native && ev.Engine != "" {
				nativeEngines[ev.Engine] = true
			}
		}
		for _, ev := range res.Evidence {
			ev.Target = tp.Target.Name
			rep.Evidence = append(rep.Evidence, ev)
		}
		for _, a := range res.Analysis {
			if a.Target == "" {
				a.Target = tp.Target.Name
			}
			if a.Project == "" {
				a.Project = tp.Target.Project
			}
			rep.AnalysisStatus = append(rep.AnalysisStatus, a)
		}
		// 为每条规则记录独立证据来源。
		for _, c := range res.Coverage {
			ruleEngine := ""
			for _, sr := range tp.Sel.Rules {
				if sr.Rule.ID == c.ID {
					ruleEngine = sr.Rule.Engine
					break
				}
			}
			rep.Evidence = append(rep.Evidence, report.Evidence{
				Target: tp.Target.Name, Rule: c.ID, Engine: ruleEngine, Kind: "builtin", Level: "syntax",
				Source: "内置分析", Detail: "基础语法级证据",
			})
			if nativeEngines[ruleEngine] {
				rep.Evidence = append(rep.Evidence, report.Evidence{
					Target: tp.Target.Name, Rule: c.ID, Engine: ruleEngine, Kind: "native", Level: "compiler-diagnostics",
					Source: "原生批准工具", Native: true, Detail: "原生增强证据",
				})
			}
		}
	}
	rep.Projects = make([]report.ProjectSummary, 0, len(projMap))
	for _, ps := range projMap {
		sort.Strings(ps.Targets)
		sort.Strings(ps.Presets)
		rep.Projects = append(rep.Projects, *ps)
	}
	rep.Tools = append(rep.Tools, allTools...)
	// 跨目标去重同一诊断，避免嵌套归属重复计数。
	{
		seen := map[string]bool{}
		deduped := make([]report.Diagnostic, 0, len(rep.Diagnostics))
		for _, d := range rep.Diagnostics {
			key := d.ID + "|" + d.Project + "|" + d.Target + "|" + d.Path + "|" + fmt.Sprint(d.Line, "|", d.Column, "|", strings.ReplaceAll(d.Symbol, "::", "."))
			if seen[key] {
				continue
			}
			seen[key] = true
			deduped = append(deduped, d)
		}
		rep.Diagnostics = deduped
	}
	// 证据（基线/例外）沿工作区根应用。
	kept, exHits, baseHits, evidenceFailures := config.ApplyEvidence(plan.Root, plan.Cat, rep.Diagnostics)
	rep.Diagnostics = kept
	rep.Exceptions.Hits += exHits
	rep.Baseline.Hits += baseHits
	rep.Failures = append(rep.Failures, evidenceFailures...)

	if modeType == "lint" {
		rep.Notice = joinNotice(rep.Notice, "快速静态检查报告，不具发布资格")
	} else if !opt.release {
		if hasStarter {
			rep.Notice = joinNotice(rep.Notice, "非发布用途：starter-go 仅为最小可运行示例，未覆盖完整 backend-go 规则")
		} else {
			rep.Notice = joinNotice(rep.Notice, "非发布用途：普通 check 报告不具发布资格")
		}
		if hasLocal {
			rep.Notice = joinNotice(rep.Notice, "包含本地规则（仅本项目可见）")
		}
	}
	if plan.NoConfig {
		rep.Notice = joinNotice(rep.Notice, "无配置模式：使用内置推荐基础子集，未选择的能力不代表通过")
	}
	if mode == "basic" {
		rep.Notice = joinNotice(rep.Notice, "基础模式（basic）：纯内置分析，未运行原生增强")
	}
	if mode == "auto" {
		rep.Notice = joinNotice(rep.Notice, "自动模式（auto）：基础分析 + 已批准原生增强；可选增强缺失已单列")
	}
	normalizeCapabilitiesReport(rep)
	releaseEligible := false
	if opt.release && modeType == "check" && stage == "release" {
		eligible := mode != "basic" && opt.project == "" && len(rep.Failures) == 0 && rep.Baseline.Hits == 0
		if plan.Cfg != nil && lock == nil {
			eligible = false
		}
		for _, tp := range plan.Targets {
			if !tp.Sel.ReleaseAllowed {
				eligible = false
			}
			for _, sr := range tp.Sel.Rules {
				if sr.Rule.Status != "implemented" {
					eligible = false
				}
			}
		}
		for _, c := range rep.Coverage {
			if c.State == "deferred" {
				eligible = false
			}
			if len(c.RequiredEvidence) > 0 && c.AnalysisStatus != "complete" {
				eligible = false
			}
			if c.Verdict == "unknown" || c.Verdict == "candidate" {
				eligible = false
			}
			if c.EvidenceCoverage != nil && c.EvidenceCoverage.UnknownFiles > 0 {
				eligible = false
			}
		}
		if lock != nil && lock.Schema == config.LockSchemaVersionM6 && lock.Strategy != "exact" {
			eligible = false
		}
		for _, d := range rep.Diagnostics {
			if d.Severity == "forbid" || d.Severity == "error" {
				eligible = false
			}
		}
		if rep.Baseline.Hits > 0 {
			rep.AddFailure("coverage", "", "", "发布拒绝：命中基线条目（基线命中不可用于发布资格）")
			eligible = false
		}
		if !eligible && len(rep.Failures) == 0 {
			hasViolation := false
			for _, d := range rep.Diagnostics {
				if d.Severity == "forbid" || d.Severity == "error" {
					hasViolation = true
				}
			}
			if !hasViolation {
				rep.AddFailure("coverage", "", "", "发布未满足全部强制证据与覆盖门禁")
			}
		}
		releaseEligible = eligible
		if !releaseEligible && rep.Notice == "" {
			rep.Notice = "发布报告未满足全部强制证据要求"
		}
	}
	// 阶段计数：规则与步骤分别统计活动/延期数量。
	counts := &report.StageCounts{Stage: stage}
	for _, c := range rep.Coverage {
		if c.State == "deferred" {
			counts.RulesDeferred++
		} else {
			counts.RulesActive++
		}
		counts.StepsActive += c.ActiveSteps
		counts.StepsDeferred += c.DeferredSteps
	}
	rep.StageCounts = counts
	rep.Finalize(releaseEligible)
	return outputReport(opt, rep, stdout, stderr)
}

func joinNotice(existing, add string) string {
	if existing == "" {
		return add
	}
	seen := map[string]bool{}
	var parts []string
	for _, part := range append(strings.Split(existing, "；"), add) {
		part = strings.TrimSpace(part)
		if part == "" || seen[part] {
			continue
		}
		seen[part] = true
		parts = append(parts, part)
	}
	return strings.Join(parts, "；")
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// WorkspaceKindHint 返回工作区报告中的项目类型提示。
func (p *m6Plan) WorkspaceKindHint() string {
	if p == nil || p.Cfg == nil {
		return "workspace"
	}
	if p.Cfg.IsSchema2() {
		return "workspace"
	}
	return "project"
}

// normalizeCapabilitiesReport 合并重复能力并保持确定顺序由 Report.Sort 完成。
func normalizeCapabilitiesReport(rep *report.Report) {
	seen := map[string]bool{}
	out := make([]report.Capability, 0, len(rep.Capabilities))
	for _, c := range rep.Capabilities {
		key := c.Target + "|" + c.Tool + "|" + c.Name
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c)
	}
	rep.Capabilities = out
}

// cmdDiscover 输出声明性发现结果，不执行发现到的程序。
func cmdDiscover(opt *cliOptions, rest []string, stdout, stderr io.Writer) int {
	root := opt.root
	if len(rest) == 1 {
		if opt.rootSet {
			return writeCommandError(opt.format, stdout, stderr, "位置参数与 --root 不能同时出现", 2)
		}
		root = rest[0]
	} else if len(rest) > 1 {
		return writeCommandError(opt.format, stdout, stderr, "discover 最多接受一个位置路径参数", 2)
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
	}
	var cfg *config.Config
	cfgPath := filepath.Join(abs, config.ConfigFileName)
	if _, statErr := os.Stat(cfgPath); statErr == nil {
		var raw []byte
		cfg, raw, err = config.Load(abs)
		_ = raw
		if err != nil {
			return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
		}
	}
	disc, err := workspace.Discover(abs, cfg)
	if err != nil {
		return writeCommandError(opt.format, stdout, stderr, err.Error(), 2)
	}
	type targetView struct {
		Name      string            `json:"name"`
		Project   string            `json:"project"`
		Root      string            `json:"root"`
		Kind      string            `json:"kind"`
		Presets   []string          `json:"presets"`
		Languages []string          `json:"languages"`
		Ownership string            `json:"ownership"`
		Criteria  string            `json:"criteria"`
		Ambiguous bool              `json:"ambiguous,omitempty"`
		Toolchain map[string]string `json:"toolchain,omitempty"`
	}
	views := make([]targetView, 0, len(disc.Targets))
	for _, t := range disc.Targets {
		views = append(views, targetView{
			Name: t.Name, Project: t.Project, Root: t.Root, Kind: t.Kind, Presets: t.Presets,
			Languages: t.Languages, Ownership: t.Ownership, Criteria: t.Criteria, Ambiguous: t.Ambiguous, Toolchain: t.Toolchain,
		})
	}
	type graphView struct {
		Key       string   `json:"key"`
		Root      string   `json:"root"`
		Ecosystem string   `json:"ecosystem"`
		Configs   []string `json:"configs"`
		Target    string   `json:"target,omitempty"`
		Edges     []string `json:"edges,omitempty"`
	}
	graphs := make([]graphView, 0, len(disc.Graph))
	for _, g := range disc.Graph {
		graphs = append(graphs, graphView{Key: g.Key, Root: g.Root, Ecosystem: g.Ecosystem, Configs: g.Configs, Target: g.Target, Edges: g.Edges})
	}
	if opt.format == "json" {
		obj := struct {
			Schema    int                  `json:"schema"`
			Workspace string               `json:"workspace"`
			Explicit  bool                 `json:"explicit"`
			Targets   []targetView         `json:"targets"`
			Conflicts []workspace.Conflict `json:"conflicts"`
			Graph     []graphView          `json:"graph"`
		}{Schema: 1, Workspace: disc.WorkspaceName, Explicit: disc.Explicit, Targets: views, Conflicts: disc.Conflicts, Graph: graphs}
		if obj.Conflicts == nil {
			obj.Conflicts = []workspace.Conflict{}
		}
		return writeJSON(stdout, stderr, obj)
	}
	pal := console.NewPalette(console.ResolveColor(opt.colorMode, stdout))
	fmt.Fprintf(stdout, "%s %s（显式=%t）\n", pal.Bold("工作区:"), pal.Cyan(disc.WorkspaceName), disc.Explicit)
	for _, t := range disc.Targets {
		warn := ""
		if t.Ambiguous {
			warn = pal.Yellow(" (归属歧义)")
		}
		fmt.Fprintf(stdout, "%s %s: project=%s root=%s kind=%s 归属=%s 依据=%s 预设=%s 语言=%s%s\n",
			pal.Cyan("- 目标"), pal.Bold(t.Name), t.Project, t.Root, t.Kind, t.Ownership, t.Criteria, strings.Join(t.Presets, ","), strings.Join(t.Languages, ","), warn)
	}
	for _, c := range disc.Conflicts {
		fmt.Fprintf(stdout, "  %s %s: 目标 %s，%s\n", pal.Yellow("! 冲突"), c.Path, strings.Join(c.Targets, ","), c.Reason)
	}
	return 0
}

// runDoctorDeep 按共享执行计划验证版本、清单、规则实现、最小加载与诊断协议。
func runDoctorDeepM6(opt *cliOptions, stdout, stderr io.Writer) int {
	mode := opt.analysisMode
	if mode == "" {
		mode = "auto"
	}
	opt.analysisMode = mode
	checks := []checkEntry{}
	plan, err := prepareM6Plan(opt.root, opt, "")
	if err != nil {
		checks = append(checks, checkEntry{Name: "项目与发现", OK: false, Detail: err.Error()})
		return outputCheckEntries(opt, checks, stdout, stderr)
	}
	checks = append(checks, checkEntry{Name: "项目与发现", OK: true, Detail: fmt.Sprintf("工作区 %s，目标 %d 个，分析模式 %s", plan.Discovery.WorkspaceName, len(plan.Targets), mode)})
	if mode == "basic" {
		checks = append(checks, checkEntry{Name: "原生工具", OK: true, Detail: "basic 模式不探测或启动外部工具"})
	}
	// 规则实现核对：仅为已登记可信执行器且引擎匹配的规则可执行。
	registered := 0
	for _, id := range plan.Cat.RuleOrder {
		r := plan.Cat.Rules[id]
		if r.Status == "implemented" || r.Status == "partial" {
			if !ruleExecutable(r) {
				checks = append(checks, checkEntry{Name: "规则实现 " + id, OK: false, Detail: "声明实现但未登记可信执行器"})
			} else {
				registered++
			}
		}
	}
	checks = append(checks, checkEntry{Name: "规则实现", OK: true, Detail: fmt.Sprintf("已登记可执行规则 %d 条", registered)})
	// 按目标验证工具约束与最小加载协议。
	for _, tp := range plan.Targets {
		var unsupportedIDs []string
		mandatoryMissing := 0
		for _, sr := range tp.Sel.Rules {
			r := sr.Rule
			implemented := (r.Status == "implemented" || r.Status == "partial") && ruleExecutable(r)
			if !implemented {
				unsupportedIDs = append(unsupportedIDs, r.ID)
				if catalog.IsMandatory(sr.Severity) {
					mandatoryMissing++
				}
			}
		}
		if len(unsupportedIDs) > 0 {
			detail := fmt.Sprintf("%s: 缺少实现 %d 条（强制 %d 条）: %s", tp.Target.Name, len(unsupportedIDs), mandatoryMissing, strings.Join(unsupportedIDs, ","))
			checks = append(checks, checkEntry{Name: "规则实现 " + tp.Target.Name, OK: mandatoryMissing == 0, Detail: detail})
		}
		for _, re := range tp.Resolution {
			if re.Status == "selected" || re.Status == "declarative" || re.Status == "not_probed" {
				ok := true
				detail := fmt.Sprintf("%s: %s %s（策略 %s）", tp.Target.Name, re.Tool, re.Selected, re.Policy)
				if re.Status == "not_probed" {
					detail = fmt.Sprintf("%s: %s 未探测（%s）", tp.Target.Name, re.Tool, re.Reason)
				}
				checks = append(checks, checkEntry{Name: "工具求解", OK: ok, Detail: detail})
			} else {
				checks = append(checks, checkEntry{Name: "工具求解", OK: false, Detail: fmt.Sprintf("%s: %s 不可用（%s）", tp.Target.Name, re.Tool, re.Reason)})
			}
		}
		for _, c := range tp.Capabilities {
			if c.Available || c.Optional || mode == "basic" || c.Tool == "node" {
				continue
			}
			checks = append(checks, checkEntry{Name: "能力 " + c.Tool, OK: false, Detail: c.Reason})
		}
		// 最小加载验证：Go 目标使用临时模块验证标准库类型读取。
		if mode != "basic" && hasEngine(tp.Sel, "go.types") {
			ts, ok := tp.ToolSelections["go"]
			if ok && ts.Available {
				if detail, lerr := verifyGoMinimalLoad(ts.Path); lerr != nil {
					checks = append(checks, checkEntry{Name: "Go 最小加载", OK: false, Detail: fmt.Sprintf("%s: %v", tp.Target.Name, lerr)})
				} else {
					checks = append(checks, checkEntry{Name: "Go 最小加载", OK: true, Detail: fmt.Sprintf("%s: %s", tp.Target.Name, detail)})
				}
			}
		}
		// 原生工具诊断协议探测（版本可识别且工具可执行）。
		if mode != "basic" {
			for name, ts := range tp.ToolSelections {
				if name == "node" || !ts.Available {
					continue
				}
				if _, verr := compat.ExtractVersion(ts.Version); verr != nil {
					checks = append(checks, checkEntry{Name: "诊断协议 " + name, OK: false, Detail: fmt.Sprintf("%s: %v", tp.Target.Name, verr)})
				} else {
					checks = append(checks, checkEntry{Name: "诊断协议 " + name, OK: true, Detail: fmt.Sprintf("%s: %s", tp.Target.Name, ts.Version)})
				}
			}
		}
	}
	return outputCheckEntries(opt, checks, stdout, stderr)
}

func hasEngine(sel *catalog.Selection, engine string) bool {
	for _, sr := range sel.Rules {
		if sr.Rule.Engine == engine {
			return true
		}
	}
	return false
}

// ruleExecutable 判断规则是否具备可信执行入口：facts-v1 由受限解释器执行，其余必须有登记检查器。
func ruleExecutable(r *catalog.Rule) bool {
	if r == nil {
		return false
	}
	if r.Evaluator() == facts.EvaluatorName {
		return true
	}
	return runner.CheckImplemented(r.Check)
}

// stageFromOpt 按 M6.3 顺序推导命令阶段：release 优先于 ci，--frozen 不提升阶段。
func stageFromOpt(opt *cliOptions) string {
	if opt.release {
		return "release"
	}
	if opt.ci {
		return "ci"
	}
	return "static"
}
