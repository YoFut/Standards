// 本文件实现 M6 共享执行计划：配置加载、目标发现、规则选择、工具求解与锁构造。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"

	standards "github.com/YoFut/Standards"
	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/compat"
	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/progress"
	"github.com/YoFut/Standards/internal/report"
	"github.com/YoFut/Standards/internal/runner"
	"github.com/YoFut/Standards/internal/workspace"
)

// m6TargetPlan 表示单个检查目标的不可变计划。
type m6TargetPlan struct {
	Target         workspace.Target
	RunnerCfg      *config.Config
	Sel            *catalog.Selection
	ToolSelections map[string]runner.ToolSelection
	Resolution     []report.ResolutionEntry
	Capabilities   []report.Capability
	PlanFailures   []report.Failure
	Files          int
	PIO            *runner.PIOInfo
	Rust           *runner.RustToolchainSpec
	Observations   []report.ToolchainObservation
	Warnings       []report.ToolWarning
}

// m6Plan 表示一次工作区检查共享的完整计划。
type m6Plan struct {
	Root       string
	Cfg        *config.Config
	Raw        []byte
	Cat        *catalog.Catalog
	Local      []catalog.Source
	Discovery  *workspace.Result
	Targets    []*m6TargetPlan
	SingleFile string
	NoConfig   bool
	Project    string
}

var defaultM6Excludes = []string{
	"**/node_modules/**", "**/vendor/**", "**/target/**", "**/dist/**", "**/build/**",
	"**/.git/**", "**/.yofut/**", "**/.pio/**", "**/.next/**",
}

// prepareM6Plan 构建工作区级执行计划；不执行工具，不写业务文件。
func prepareM6Plan(root string, opt *cliOptions, singleFile string, observers ...progress.Observer) (*m6Plan, error) {
	var observer progress.Observer
	if len(observers) > 0 {
		observer = observers[0]
	}
	notify := func(message string) {
		if observer != nil {
			observer.OnEvent(progress.Event{Kind: progress.KindProgress, Phase: "prepare", Message: message})
		}
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("解析工作根失败: %w", err)
	}
	rootAbs = filepath.Clean(rootAbs)
	plan := &m6Plan{Root: rootAbs, SingleFile: singleFile, Project: opt.project}
	cfgPath := filepath.Join(rootAbs, config.ConfigFileName)
	var cfg *config.Config
	var raw []byte
	if _, statErr := os.Stat(cfgPath); statErr == nil {
		cfg, raw, err = config.Load(rootAbs)
		if err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(statErr) {
		return nil, fmt.Errorf("读取 %s 失败: %w", config.ConfigFileName, statErr)
	} else {
		plan.NoConfig = true
	}
	plan.Cfg, plan.Raw = cfg, raw
	var locals []catalog.Source
	if cfg != nil {
		locals, err = config.LocalSources(rootAbs, cfg)
		if err != nil {
			return nil, err
		}
	}
	plan.Local = locals
	sources := []catalog.Source{{Kind: "builtin", Root: "builtin", FS: standards.Assets}}
	sources = append(sources, locals...)
	cat, err := catalog.LoadSources(sources)
	if err != nil {
		return nil, err
	}
	plan.Cat = cat
	notify("加载规则与预设完成，发现工程目标")

	var disc *workspace.Result
	if cfg == nil && singleFile != "" {
		rel, err := config.SafeSingleFile(rootAbs, singleFile)
		if err != nil {
			return nil, err
		}
		kind, langs := singleFileKind(rel)
		name := filepath.Base(rootAbs)
		if name == "." || name == string(filepath.Separator) || name == "" {
			name = "file"
		}
		disc = &workspace.Result{
			Root:          rootAbs,
			WorkspaceName: name,
			Targets: []workspace.Target{{
				Name: name, Project: name, Root: ".", AbsRoot: rootAbs, Kind: kind,
				Include: []string{"**/*"}, Exclude: []string{}, Languages: langs,
				Ownership: "extension", Criteria: "无配置单文件目标", Recommended: true,
			}},
		}
	} else {
		disc, err = workspace.Discover(rootAbs, cfg)
		if err != nil {
			return nil, err
		}
	}
	plan.Discovery = disc
	if len(disc.Targets) > 0 {
		notify(fmt.Sprintf("发现 %d 个工程目标，解析规则与工具", len(disc.Targets)))
	}

	for _, t := range disc.Targets {
		if opt.project != "" && t.Name != opt.project {
			continue
		}
		if singleFile != "" && cfg != nil {
			// 配置存在时单文件必须位于某个目标根内。
			rel, err := config.SafeSingleFile(rootAbs, singleFile)
			if err != nil {
				return nil, err
			}
			abs := filepath.Join(rootAbs, filepath.FromSlash(rel))
			if !pathWithin(t.AbsRoot, abs) {
				continue
			}
		}
		rcfg, err := runnerConfigForTarget(cfg, t)
		if err != nil {
			return nil, err
		}
		var sel *catalog.Selection
		if cfg != nil && !t.Recommended {
			overrides := t.Rules
			if cfg.IsSchema2() {
				// workspace 目标已包含工程级覆盖，此处保持原样。
			}
			sel, err = cat.Resolve(t.Presets, overrides)
			if err != nil {
				return nil, fmt.Errorf("工程 %q 预设解析失败: %w", t.Name, err)
			}
		} else {
			sel, err = recommendedSelection(cat, t, rcfg, singleFile)
			if err != nil {
				return nil, fmt.Errorf("工程 %q 推荐基础规则选择失败: %w", t.Name, err)
			}
		}
		tp := &m6TargetPlan{Target: t, RunnerCfg: rcfg, Sel: sel}
		if _, pioErr := os.Stat(filepath.Join(t.AbsRoot, "platformio.ini")); pioErr == nil || t.Kind == "platformio" {
			if pio, perr := runner.ParsePlatformIO(t.AbsRoot); perr == nil {
				tp.PIO = pio
			} else if t.Kind == "platformio" {
				tp.PlanFailures = append(tp.PlanFailures, report.Failure{Kind: "config", Message: "PlatformIO 配置解析失败: " + perr.Error(), ReasonCode: "config_error"})
			}
		}
		if opt.analysisMode == "basic" {
			tp.ToolSelections = nil
			tp.Resolution, tp.Capabilities = basicToolNotices(t, sel)
			notify("准备目标 " + t.Name + " · 基础模式跳过工具探测")
		} else {
			notify("准备目标 " + t.Name + " · 探测工具")
			tp.ToolSelections, tp.Resolution, tp.Capabilities, tp.PlanFailures = planTargetTools(rootAbs, t, sel, opt.analysisMode, cfg, tp.PIO)
			if tp.PlanFailures == nil {
				tp.PlanFailures = nil
			}
		}
		tp.Files = targetFileCount(rootAbs, t, rcfg, singleFile)
		buildTargetEnvironmentViews(tp, rootAbs, rcfg, singleFile)
		buildRustEnvironmentView(tp, cfg)
		plan.Targets = append(plan.Targets, tp)
	}
	if len(plan.Targets) == 0 {
		if opt.project != "" {
			return nil, fmt.Errorf("未找到工程目标 %q", opt.project)
		}
		return nil, fmt.Errorf("未发现可检查的工程目标")
	}
	sort.SliceStable(plan.Targets, func(i, j int) bool { return plan.Targets[i].Target.Name < plan.Targets[j].Target.Name })
	// 无配置时从扩展名兜底的目标按实际文件语言细化规则选择。
	if cfg == nil {
		for _, tp := range plan.Targets {
			if tp.Target.Kind == "generic" {
				refined, err := recommendedSelection(cat, tp.Target, tp.RunnerCfg, singleFile)
				if err == nil && len(refined.Rules) > 0 {
					tp.Sel = refined
					if opt.analysisMode != "basic" {
						tp.ToolSelections, tp.Resolution, tp.Capabilities, tp.PlanFailures = planTargetTools(rootAbs, tp.Target, refined, opt.analysisMode, cfg, tp.PIO)
					}
				}
			}
		}
	}
	return plan, nil
}

// runnerConfigForTarget 将目标作用域转换为 runner 配置，默认排除依赖/产物/缓存。
func runnerConfigForTarget(cfg *config.Config, t workspace.Target) (*config.Config, error) {
	_ = cfg
	excludes := append([]string{}, t.Exclude...)
	policy := config.Policy{}
	execution := config.ExecutionConfig{}
	if cfg != nil {
		policy = cfg.Policy
		execution = cfg.Execution
		if cfg.IsSchema2() {
			excludes = append(excludes, defaultM6Excludes...)
		}
	} else {
		excludes = append(excludes, defaultM6Excludes...)
	}
	write := cfg == nil || cfg.IsSchema2()
	if write {
		// 已追加默认排除。
	}
	return &config.Config{
		Schema:    1,
		Extends:   append([]string{}, t.Presets...),
		Project:   config.Project{Name: t.Name, Include: append([]string{}, t.Include...), Exclude: excludes},
		Rules:     t.Rules,
		Policy:    policy,
		Execution: execution,
	}, nil
}

func targetFileCount(root string, t workspace.Target, rcfg *config.Config, singleFile string) int {
	if singleFile != "" && t.AbsRoot == root {
		if _, err := config.SafeSingleFile(t.AbsRoot, singleFile); err == nil {
			return 1
		}
	}
	excludes := append([]string{}, rcfg.Project.Exclude...)
	excludes = append(excludes, config.BusinessExcludePatterns(rcfg)...)
	files, err := config.MatchFiles(t.AbsRoot, rcfg.Project.Include, excludes)
	if err != nil {
		return 0
	}
	return len(files)
}

// pathWithin 判断 target 是否位于 root 内（均绝对路径）。
func pathWithin(root, target string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// singleFileKind 按扩展名推断单文件目标类型与语言。
func singleFileKind(rel string) (string, []string) {
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".go":
		return "go-module", []string{"go"}
	case ".ts":
		return "typescript", []string{"typescript"}
	case ".tsx", ".jsx":
		return "react", []string{"typescript", "javascript", "react"}
	case ".vue":
		return "vue", []string{"typescript", "javascript", "vue"}
	case ".js", ".mjs", ".cjs":
		return "node", []string{"javascript"}
	case ".c":
		return "c", []string{"c"}
	case ".cc", ".cpp", ".cxx", ".h", ".hpp":
		return "cpp", []string{"c", "cpp"}
	case ".rs":
		return "cargo", []string{"rust"}
	default:
		return "generic", []string{"any"}
	}
}

// recommendedSelection 在无配置时按文件扩展名选择内置推荐基础子集。
func recommendedSelection(cat *catalog.Catalog, t workspace.Target, rcfg *config.Config, singleFile string) (*catalog.Selection, error) {
	exts := map[string]bool{}
	if singleFile != "" && t.AbsRoot != "" {
		if rel, err := config.SafeSingleFile(t.AbsRoot, singleFile); err == nil {
			exts[strings.ToLower(filepath.Ext(rel))] = true
		}
	}
	if len(exts) == 0 {
		files, err := config.MatchFiles(t.AbsRoot, rcfg.Project.Include, append(append([]string{}, rcfg.Project.Exclude...), config.BusinessExcludePatterns(rcfg)...))
		if err == nil {
			for _, f := range files {
				exts[strings.ToLower(filepath.Ext(f.Rel))] = true
			}
		}
	}
	cats := map[string]bool{}
	nodeProject := t.Kind == "node"
	for ext := range exts {
		switch ext {
		case ".go":
			cats["go"] = true
		case ".c", ".h":
			cats["c"] = true
		case ".cc", ".cpp", ".cxx", ".hpp", ".hh":
			cats["c"] = true
			cats["cpp"] = true
		case ".rs":
			cats["rust"] = true
		case ".ts", ".tsx":
			cats["ts"] = true
			cats["js"] = true
			cats["web"] = true
			if ext == ".tsx" {
				cats["react"] = true
			}
		case ".js", ".jsx":
			cats["js"] = true
			cats["web"] = true
			if ext == ".jsx" {
				cats["react"] = true
			}
			if ext == ".js" {
				cats["node"] = true
			}
		case ".mjs", ".cjs":
			cats["js"] = true
			cats["web"] = true
			cats["node"] = true
		case ".vue":
			cats["vue"] = true
			cats["ts"] = true
			cats["js"] = true
			cats["web"] = true
		}
	}
	if nodeProject {
		cats["node"] = true
		cats["js"] = true
		cats["web"] = true
	}
	if len(cats) == 0 {
		cats["base"] = true
	}
	hasTSConfig := false
	if _, err := os.Stat(filepath.Join(t.AbsRoot, "tsconfig.json")); err == nil {
		hasTSConfig = true
	}
	sel := &catalog.Selection{Presets: []string{"recommended-basic"}, ReleaseAllowed: false}
	for _, id := range cat.RuleOrder {
		r := cat.Rules[id]
		if r.Status != "implemented" && r.Status != "partial" {
			continue
		}
		if !cats[r.Category] {
			continue
		}
		if !hasTSConfig && (r.Check == "ts.config" || r.Check == "ts.exact-optional") {
			continue
		}
		sel.Rules = append(sel.Rules, catalog.SelectedRule{Rule: r, Severity: r.Severity, Sources: []string{"recommended-basic"}})
	}
	if len(sel.Rules) == 0 {
		return nil, fmt.Errorf("未找到适用的推荐基础规则")
	}
	return sel, nil
}

// toolReq 表示目标需要的工具与策略约束。
type toolReq struct {
	Name          string
	Policy        string
	Min           *compat.Version
	Required      bool
	Capabilities  []string
	NotExecutable bool
}

var goDirectiveRe = regexp.MustCompile(`(?m)^\s*go\s+([0-9]+\.[0-9]+(?:\.[0-9]+)?)`)
var rustVersionRe = regexp.MustCompile(`(?m)^\s*rust-version\s*=\s*"([0-9]+\.[0-9]+(?:\.[0-9]+)?)"`)
var rustChannelRe = regexp.MustCompile(`(?m)^\s*channel\s*=\s*"([0-9]+\.[0-9]+(?:\.[0-9]+)?)`)

func parseMinVersion(raw string) *compat.Version {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ".")
	if len(parts) == 2 {
		raw += ".0"
	}
	v, err := compat.ParseVersion(raw)
	if err != nil {
		return nil
	}
	return &v
}

func parseGoModMin(dir string) *compat.Version {
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return nil
	}
	m := goDirectiveRe.FindStringSubmatch(string(data))
	if m == nil {
		return nil
	}
	return parseMinVersion(m[1])
}

func parseRustMin(dir string) *compat.Version {
	if data, err := os.ReadFile(filepath.Join(dir, "rust-toolchain.toml")); err == nil {
		if m := rustChannelRe.FindStringSubmatch(string(data)); m != nil {
			return parseMinVersion(m[1])
		}
	}
	if data, err := os.ReadFile(filepath.Join(dir, "rust-toolchain")); err == nil {
		line := strings.TrimSpace(string(data))
		if v, ok := compat.ExtractVersion(line); ok == nil {
			return &v
		}
	}
	if data, err := os.ReadFile(filepath.Join(dir, "Cargo.toml")); err == nil {
		if m := rustVersionRe.FindStringSubmatch(string(data)); m != nil {
			return parseMinVersion(m[1])
		}
	}
	return nil
}

// tsProjectConstraint 解析项目 package.json 的 TypeScript 版本约束（原生态语义简化）。
func tsProjectConstraint(dir string) (major, minor int, exact *compat.Version, ok bool) {
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return 0, 0, nil, false
	}
	var pkg struct {
		Dependencies    map[string]any `json:"dependencies"`
		DevDependencies map[string]any `json:"devDependencies"`
	}
	if json.Unmarshal(data, &pkg) != nil {
		return 0, 0, nil, false
	}
	raw := ""
	for _, deps := range []map[string]any{pkg.Dependencies, pkg.DevDependencies} {
		if v, ok := deps["typescript"].(string); ok {
			raw = strings.TrimSpace(v)
			break
		}
	}
	if raw == "" || strings.HasPrefix(raw, "workspace:") || strings.HasPrefix(raw, "file:") {
		return 0, 0, nil, false
	}
	raw = strings.TrimLeft(raw, "^~>=< ")
	raw = strings.TrimSpace(strings.SplitN(raw, " ", 2)[0])
	parts := strings.Split(raw, ".")
	if len(parts) < 1 {
		return 0, 0, nil, false
	}
	nums := make([]int, 0, 3)
	for _, p := range parts {
		if p == "x" || p == "X" || p == "*" {
			break
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return 0, 0, nil, false
		}
		nums = append(nums, n)
	}
	if len(nums) == 0 {
		return 0, 0, nil, false
	}
	if len(nums) >= 3 {
		v, err := compat.ParseVersion(fmt.Sprintf("%d.%d.%d", nums[0], nums[1], nums[2]))
		if err == nil {
			return nums[0], nums[1], &v, true
		}
	}
	if len(nums) >= 2 {
		return nums[0], nums[1], nil, true
	}
	return nums[0], 0, nil, true
}

func policyFromTarget(t workspace.Target, name string) (compat.Policy, bool, error) {
	raw := ""
	if t.Toolchain != nil {
		raw = t.Toolchain[name]
	}
	explicit := strings.TrimSpace(raw) != "" && strings.TrimSpace(raw) != "auto"
	if strings.TrimSpace(raw) == "" {
		raw = "auto"
	}
	pol, err := compat.ParsePolicy(raw)
	if err != nil {
		return compat.Policy{}, false, fmt.Errorf("工程 %q 的 toolchain.%s 无效: %w", t.Name, name, err)
	}
	return pol, explicit, nil
}

// collectToolRequirements 由所选规则引擎与目标语言推导工具需求。
func collectToolRequirements(t workspace.Target, sel *catalog.Selection) ([]toolReq, error) {
	engines := map[string]bool{}
	checks := map[string]bool{}
	for _, sr := range sel.Rules {
		r := sr.Rule
		if r.Status != "implemented" && r.Status != "partial" {
			continue
		}
		engines[r.Engine] = true
		checks[r.Check] = true
	}
	var reqs []toolReq
	if engines["go.types"] {
		pol, explicit, err := policyFromTarget(t, "go")
		if err != nil {
			return nil, err
		}
		min := parseGoModMin(t.AbsRoot)
		reqs = append(reqs, toolReq{Name: "go", Policy: pol.Canonical(), Min: min, Required: explicit, Capabilities: []string{"module-load", "stdlib-types", "alias-resolution"}})
	}
	if engines["c.ast"] {
		pol, explicit, err := policyFromTarget(t, "gcc")
		if err != nil {
			return nil, err
		}
		reqs = append(reqs, toolReq{Name: "gcc", Policy: pol.Canonical(), Required: explicit, Capabilities: []string{"syntax-only", "diagnostics", "target"}})
		if _, explicitClang, err2 := policyFromTarget(t, "clang"); err2 == nil && explicitClang {
			// 声明了 clang 约束时同样记录为独立需求。
			cp, _, _ := policyFromTarget(t, "clang")
			reqs = append(reqs, toolReq{Name: "clang", Policy: cp.Canonical(), Required: true, Capabilities: []string{"syntax-only", "diagnostics", "target"}})
		}
	}
	if engines["rust.diag"] {
		pol, explicit, err := policyFromTarget(t, "rust")
		if err != nil {
			return nil, err
		}
		min := parseRustMin(t.AbsRoot)
		required := explicit
		reqs = append(reqs,
			toolReq{Name: "rustc", Policy: pol.Canonical(), Min: min, Required: required, Capabilities: []string{"cargo-metadata", "clippy-json", "target"}},
			toolReq{Name: "cargo", Policy: pol.Canonical(), Min: min, Required: required, Capabilities: []string{"cargo-metadata", "clippy-json", "target"}},
			toolReq{Name: "clippy", Policy: "auto", Required: required, Capabilities: []string{"clippy-json"}},
		)
	}
	hasTS := false
	hasVue := false
	hasNode := false
	for check := range checks {
		if strings.HasPrefix(check, "ts.") {
			hasTS = true
		}
		if strings.HasPrefix(check, "vue.") {
			hasVue = true
		}
		if strings.HasPrefix(check, "node.") {
			hasNode = true
		}
	}
	if hasTS {
		pol, explicit, err := policyFromTarget(t, "typescript")
		if err != nil {
			return nil, err
		}
		reqs = append(reqs, toolReq{Name: "typescript", Policy: pol.Canonical(), Required: explicit, Capabilities: []string{"project-config", "no-emit", "diagnostics"}})
	}
	if hasVue {
		pol, explicit, err := policyFromTarget(t, "vue")
		if err != nil {
			return nil, err
		}
		reqs = append(reqs, toolReq{Name: "vue", Policy: pol.Canonical(), Required: explicit, Capabilities: []string{"sfc", "template", "script"}})
	}
	if hasNode || hasTS || hasVue {
		pol, explicit, err := policyFromTarget(t, "node")
		if err != nil {
			return nil, err
		}
		reqs = append(reqs, toolReq{Name: "node", Policy: pol.Canonical(), Required: explicit, Capabilities: []string{"version", "esm"}})
	}
	// 框架版本仅记录声明性能力，不执行项目内工具。
	for _, name := range []string{"react", "vue"} {
		if t.Toolchain != nil && strings.TrimSpace(t.Toolchain[name]) != "" {
			reqs = append(reqs, toolReq{Name: name, Policy: canonicalOrRaw(t.Toolchain[name]), NotExecutable: true, Capabilities: []string{name + ":framework"}})
		}
	}
	return reqs, nil
}

func canonicalOrRaw(raw string) string {
	if p, err := compat.ParsePolicy(raw); err == nil {
		return p.Canonical()
	}
	return raw
}

// planTargetTools 按能力与项目约束探测并选择工具；不下载、执行未批准项目内工具。
func planTargetTools(root string, t workspace.Target, sel *catalog.Selection, mode string, cfg *config.Config, pio *runner.PIOInfo) (map[string]runner.ToolSelection, []report.ResolutionEntry, []report.Capability, []report.Failure) {
	reqs, err := collectToolRequirements(t, sel)
	if err != nil {
		return nil, nil, nil, []report.Failure{{Kind: "config", Message: err.Error(), ReasonCode: "config_error"}}
	}
	selections := map[string]runner.ToolSelection{}
	var resolution []report.ResolutionEntry
	var caps []report.Capability
	var failures []report.Failure
	for _, req := range reqs {
		if req.NotExecutable {
			caps = append(caps, report.Capability{Tool: req.Name, Name: req.Capabilities[0], Installed: false, Available: false, Optional: true, Reason: "框架版本由项目清单声明，不作为可执行工具运行"})
			resolution = append(resolution, report.ResolutionEntry{Tool: req.Name, Policy: req.Policy, Status: "declarative", Reason: "仅版本声明，不执行"})
			continue
		}
		pol, perr := compat.ParsePolicy(req.Policy)
		if perr != nil {
			failures = append(failures, report.Failure{Kind: "config", Message: perr.Error(), ReasonCode: "config_error"})
			continue
		}
		entry := report.ResolutionEntry{Tool: req.Name, Policy: pol.Canonical(), Status: "unavailable"}
		if req.Min != nil {
			entry.Requirement = ">=" + req.Min.String()
		}
		var ts runner.ToolSelection
		switch req.Name {
		case "go":
			ts, entry = resolveGoTool(root, t, req, pol, entry)
		case "typescript":
			ts, entry = resolveTypeScriptTool(root, t, req, pol, entry)
		case "gcc":
			if pio != nil && pio.Primary != nil {
				ts, entry = resolvePIOGCC(root, t, req, pol, entry, cfg, pio)
			} else {
				ts = resolveGenericTool(req, pol)
				entry = applyGenericSelection(entry, req, pol, ts)
			}
		case "rustc", "cargo", "clippy":
			ts, entry = resolveRustTool(root, t, req, pol, entry, cfg)
		default:
			ts = resolveGenericTool(req, pol)
			entry = applyGenericSelection(entry, req, pol, ts)
		}
		if !ts.Available {
			entry.Reason = ts.Reason
			if entry.Status == "unavailable" && strings.Contains(ts.Reason, "版本") {
				entry.Status = "version_conflict"
			}
			if entry.Reason == "" {
				entry.Reason = "工具不可用"
			}
		}
		selections[req.Name] = ts
		resolution = append(resolution, entry)
		caps = append(caps, report.Capability{
			Tool: req.Name, Name: strings.Join(req.Capabilities, "/"), Installed: ts.Path != "" && ts.Available,
			Available: ts.Available, Optional: !req.Required || mode != "native",
			Version: ts.Version, Digest: ts.Digest, Source: ts.Source, Reason: ts.Reason,
		})
		if mode == "auto" && req.Required && !ts.Available {
			reasonCode := "tool_not_installed"
			if entry.Status == "version_conflict" || strings.Contains(ts.Reason, "策略") || strings.Contains(ts.Reason, "低于项目最低") {
				reasonCode = "version_conflict"
			}
			failures = append(failures, report.Failure{
				Kind: "tool", Message: "工具 " + req.Name + " 不满足项目约束: " + ts.Reason, ReasonCode: reasonCode,
				Project: t.Project, Target: t.Name,
			})
		}
	}
	return selections, resolution, caps, failures
}

// resolveGenericTool 通过系统 PATH 探测并选择通用外部工具。
func resolveGenericTool(req toolReq, pol compat.Policy) runner.ToolSelection {
	ts, found := runner.ProbeSystemTool(req.Name)
	if !found {
		return runner.ToolSelection{Name: req.Name, Available: false, Reason: "未找到 " + req.Name + " 工具", Policy: pol.Canonical(), Required: req.Required, Source: "PATH"}
	}
	if !ts.Available {
		ts.Reason = "工具输出损坏: " + ts.Reason
		ts.Policy = pol.Canonical()
		ts.Required = req.Required
		return ts
	}
	ver, verr := compat.ExtractVersion(ts.Version)
	if verr != nil {
		return runner.ToolSelection{Name: req.Name, Path: ts.Path, Digest: ts.Digest, Version: ts.Version, Available: false, Reason: "工具版本输出损坏: " + verr.Error(), Policy: pol.Canonical(), Required: req.Required, Source: "PATH"}
	}
	cands := []compat.Candidate{{
		Tool: req.Name, Source: "system PATH", Priority: 4, Path: ts.Path, Digest: ts.Digest,
		Raw: ts.Version, Version: ver, Verified: true, Approved: true,
	}}
	res := compat.Select(req.Name, pol, req.Min, cands)
	if res.Selected == nil {
		ts.Available = false
		ts.Reason = res.Reason
		ts.Approved = true
		ts.Policy = pol.Canonical()
		ts.Required = req.Required
		ts.Rejections = res.Rejections
		return ts
	}
	ts.Selected = ver.String()
	ts.Approved = true
	ts.Policy = pol.Canonical()
	ts.Required = req.Required
	ts.Capabilities = req.Capabilities
	ts.Platform = runtime.GOOS + "/" + runtime.GOARCH
	ts.Source = "PATH"
	ts.Rejections = res.Rejections
	return ts
}

// applyGenericSelection 将通用工具求解结果写入解析条目。
func applyGenericSelection(entry report.ResolutionEntry, req toolReq, pol compat.Policy, ts runner.ToolSelection) report.ResolutionEntry {
	entry.Rejections = ts.Rejections
	if !ts.Available {
		if ts.Reason != "" && strings.Contains(ts.Reason, "损坏") {
			entry.Status = "tool_error"
		}
		return entry
	}
	if ts.Selected == "" {
		entry.Status = "version_conflict"
	} else {
		entry.Status = "selected"
		entry.Selected = ts.Selected
		entry.Version = ts.Version
		entry.Digest = ts.Digest
		entry.Source = ts.Source
	}
	return entry
}

// resolveGoTool 枚举 Go 缓存与 PATH 候选，应用项目下限、toolchain 建议与同系列策略。
func resolveGoTool(root string, t workspace.Target, req toolReq, pol compat.Policy, entry report.ResolutionEntry) (runner.ToolSelection, report.ResolutionEntry) {
	disc := runner.DiscoverGoTool(root, t.AbsRoot)
	min := req.Min
	if min == nil && disc.Min != nil {
		min = disc.Min
	}
	cands := append([]compat.Candidate{}, disc.Candidates...)
	rej := append([]string{}, disc.Rejections...)
	var candNote []string
	for _, c := range disc.Candidates {
		candNote = append(candNote, fmt.Sprintf("%s %s %s", c.Source, c.Path, c.Version.String()))
	}
	// 自动策略：限定在项目 go 下限系列或 toolchain 建议系列内，拒绝跨系列隐式升级。
	if pol.Kind == compat.PolicyAuto {
		allowed := [2]int{-1, -1}
		hasSeries := false
		if min != nil {
			allowed = [2]int{min.Major, min.Minor}
			hasSeries = true
		}
		if disc.Suggestion != nil {
			allowed = [2]int{disc.Suggestion.Major, disc.Suggestion.Minor}
			hasSeries = true
		}
		if hasSeries {
			kept := make([]compat.Candidate, 0, len(cands))
			for _, c := range cands {
				if c.Version.Major == allowed[0] && c.Version.Minor == allowed[1] {
					kept = append(kept, c)
					continue
				}
				// 低于项目最低版本的候选交由 compat.Select 统一给出标准淘汰原因。
				if min != nil && c.Version.Compare(*min) < 0 {
					kept = append(kept, c)
					continue
				}
				rej = append(rej, fmt.Sprintf("%s %s 版本 %s 跨系列（项目系列 %d.%d.x 未启用跨系列升级）", c.Source, c.Path, c.Version.String(), allowed[0], allowed[1]))
			}
			cands = kept
		}
		if disc.Suggestion != nil {
			for i := range cands {
				if cands[i].Version.Compare(*disc.Suggestion) == 0 {
					cands[i].Priority = 0
					cands[i].Source = "project toolchain 建议"
				}
			}
		}
	}
	res := compat.Select("go", pol, min, cands)
	entry.Rejections = append([]string{}, rej...)
	entry.Rejections = append(entry.Rejections, res.Rejections...)
	entry.Candidates = candNote
	eligible := countEligibleCandidates(cands, min, pol)
	if res.Selected != nil {
		entry.BestCandidate = res.Selected.Version.String()
		entry.BestStatus = "selected"
	} else if best := pickBestCandidate(cands, min, pol); best != nil {
		entry.BestCandidate = best.Version.String()
		switch {
		case !best.Approved:
			entry.BestStatus = "unapproved"
		case min != nil && best.Version.Compare(*min) < 0:
			entry.BestStatus = "version_too_low"
		default:
			entry.BestStatus = "rejected"
		}
	}
	fillResolutionCounts(&entry, len(disc.Candidates)+len(disc.Rejections), eligible, res.Selected != nil, "go")
	ts := runner.ToolSelection{Name: "go", Policy: pol.Canonical(), Required: req.Required, Capabilities: req.Capabilities}
	if res.Selected == nil {
		reason := "go 工具不可用: " + firstReasonClause(res.Reason)
		if extra := conciseGoRejections(entry.Rejections); extra != "" {
			reason += "；" + extra
		}
		if entry.BestCandidate != "" {
			state := bestStatusLabel(entry.BestStatus)
			reason += fmt.Sprintf("；候选 %d 个，最佳候选 %s（%s）", entry.CandidateCount, entry.BestCandidate, state)
		}
		ts.Available = false
		ts.Reason = reason
		ts.Source = "候选枚举"
		ts.Rejections = entry.Rejections
		if len(disc.Candidates) > 0 || len(rej) > 0 || pol.Kind == compat.PolicyExact || pol.Kind == compat.PolicySeries {
			entry.Status = "version_conflict"
		}
		entry.Reason = reason
		return ts, entry
	}
	sel := res.Selected
	ts.Path = sel.Path
	ts.Version = sel.Raw
	ts.Digest = sel.Digest
	ts.Source = sel.Source
	ts.Selected = sel.Version.String()
	ts.Available = true
	ts.Approved = true
	ts.Platform = runtime.GOOS + "/" + runtime.GOARCH
	entry.Status = "selected"
	entry.Selected = sel.Version.String()
	entry.Version = sel.Raw
	entry.Digest = sel.Digest
	entry.Source = sel.Source
	return ts, entry
}

// pickBestCandidate 从候选中选择最佳版本（优先满足最低版本与策略，其次版本高者）。
func pickBestCandidate(cands []compat.Candidate, min *compat.Version, pol compat.Policy) *compat.Candidate {
	var best *compat.Candidate
	for i := range cands {
		c := &cands[i]
		if c.Version.Major == 0 && c.Version.Minor == 0 && c.Version.Patch == 0 {
			continue
		}
		if best == nil {
			best = c
			continue
		}
		bestOK := candidateMeetsConstraints(*best, min, pol)
		curOK := candidateMeetsConstraints(*c, min, pol)
		if curOK != bestOK {
			if curOK {
				best = c
			}
			continue
		}
		if cmp := c.Version.Compare(best.Version); cmp > 0 {
			best = c
		} else if cmp == 0 && c.Approved && !best.Approved {
			best = c
		}
	}
	return best
}

func candidateMeetsConstraints(c compat.Candidate, min *compat.Version, pol compat.Policy) bool {
	if c.PreRewind {
		return false
	}
	if min != nil && c.Version.Compare(*min) < 0 {
		return false
	}
	if pol.Kind != compat.PolicyAuto && !pol.Match(c.Version) {
		return false
	}
	return true
}

func bestStatusLabel(status string) string {
	switch status {
	case "selected":
		return "已选"
	case "unapproved":
		return "未批准"
	case "version_too_low":
		return "低于项目最低版本"
	case "version_rejected":
		return "不满足版本策略"
	case "runtime_missing":
		return "缺运行时"
	case "version_mismatch":
		return "版本不符"
	case "local_invalid":
		return "本地入口无效"
	default:
		return "不可用"
	}
}

// countEligibleCandidates 统计满足已批准、最低版本与策略约束的候选数。
func countEligibleCandidates(cands []compat.Candidate, min *compat.Version, pol compat.Policy) int {
	n := 0
	for _, c := range cands {
		if !c.Approved || c.PreRewind {
			continue
		}
		if c.Version.Major == 0 && c.Version.Minor == 0 && c.Version.Patch == 0 {
			continue
		}
		if min != nil && c.Version.Compare(*min) < 0 {
			continue
		}
		if pol.Kind != compat.PolicyAuto && !pol.Match(c.Version) {
			continue
		}
		n++
	}
	return n
}

// fillResolutionCounts 汇总候选数、符合数、拒绝数与下一步，拒绝明细不进入默认文本。
func fillResolutionCounts(entry *report.ResolutionEntry, total, eligible int, selected bool, tool string) {
	if total < eligible {
		total = eligible
	}
	entry.CandidateCount = total
	entry.EligibleCount = eligible
	entry.RejectedCount = total - eligible
	if selected {
		if entry.RejectedCount > 0 {
			entry.NextStep = "拒绝明细见 --verbose、doctor --deep 或 JSON"
		}
		return
	}
	hasUnapproved := entry.BestStatus == "unapproved"
	hasRuntime := entry.BestStatus == "runtime_missing"
	hasVersion := entry.BestStatus == "version_too_low" || entry.BestStatus == "version_rejected" || entry.BestStatus == "version_mismatch"
	for _, r := range entry.Rejections {
		if strings.Contains(r, "未批准") || strings.Contains(r, "未授权") {
			hasUnapproved = true
		}
		if strings.Contains(r, "运行时") || strings.Contains(r, "node") {
			hasRuntime = true
		}
		if strings.Contains(r, "低于项目最低") || strings.Contains(r, "不兼容") || strings.Contains(r, "不满足策略") {
			hasVersion = true
		}
	}
	switch {
	case hasUnapproved:
		entry.NextStep = "隔离环境运行 yofut trust approve-tool " + tool + " <最佳候选真实路径，--verbose 查看>"
	case hasRuntime:
		entry.NextStep = "安装或批准所需 node 运行时后重新运行"
	case hasVersion:
		entry.NextStep = "安装满足项目版本约束的工具或显式配置精确工具链"
	default:
		entry.NextStep = "检查工具安装位置或配置显式工具链路径"
	}
}

// resolveTypeScriptTool 组合本地项目 TypeScript 候选与系统 PATH 候选，严格校验项目约束。
func resolveTypeScriptTool(root string, t workspace.Target, req toolReq, pol compat.Policy, entry report.ResolutionEntry) (runner.ToolSelection, report.ResolutionEntry) {
	var cands []compat.Candidate
	var rej []string
	var candNote []string
	localByPath := map[string]runner.LocalTSCandidate{}
	local := runner.DiscoverLocalTypeScript(root, t.AbsRoot)
	localVersion := ""
	if local.Found {
		localVersion = local.PackageVersion
		if localVersion == "" && (local.Version.Major != 0 || local.Version.Minor != 0 || local.Version.Patch != 0) {
			localVersion = local.Version.String()
		}
		label := fmt.Sprintf("local %s %s", local.EntryPath, localVersion)
		if local.ProjectDir != "" {
			label = fmt.Sprintf("local subproject %s %s %s", local.ProjectDir, local.EntryPath, localVersion)
		}
		if !local.Usable {
			label += "（未批准/不可用: " + local.Reason + "）"
		}
		candNote = append(candNote, label)
		rej = append(rej, local.Rejections...)
		if local.Usable && local.Approved {
			c := compat.Candidate{
				Tool: "typescript", Source: "local project", Priority: 1, Path: local.EntryPath, Digest: local.Digest,
				Raw: local.Raw, Version: local.Version, Verified: true, Approved: true, Platform: runtime.GOOS + "/" + runtime.GOARCH,
			}
			cands = append(cands, c)
			localByPath[local.EntryPath] = local
		}
	}
	pathFound := false
	if pathCand, pathRej := runner.ProbePathTypeScript(root); pathRej != "" {
		rej = append(rej, pathRej)
	} else if pathCand != nil {
		pathFound = true
		cands = append(cands, *pathCand)
		candNote = append(candNote, fmt.Sprintf("system PATH %s %s", pathCand.Path, pathCand.Version.String()))
	}
	// 项目 package.json 约束不能被本地或全局版本悄悄替换。
	constraintDir := t.AbsRoot
	if local.Found && local.ProjectDir != "" {
		constraintDir = filepath.Join(t.AbsRoot, filepath.FromSlash(local.ProjectDir))
	}
	if maj, minor, exact, ok := runner.TSProjectConstraint(constraintDir); ok {
		kept := make([]compat.Candidate, 0, len(cands))
		for _, c := range cands {
			compatible := true
			if exact != nil {
				compatible = c.Version.Compare(*exact) == 0
			} else if minor > 0 {
				compatible = c.Version.Major == maj && c.Version.Minor == minor
			} else {
				compatible = c.Version.Major == maj
			}
			if compatible {
				kept = append(kept, c)
				continue
			}
			want := fmt.Sprintf("%d.%d.x", maj, minor)
			if exact != nil {
				want = exact.String()
			}
			reason := fmt.Sprintf("项目固定 TypeScript %s，候选 %s %s 不兼容", want, c.Source, c.Version.String())
			rej = append(rej, reason)
		}
		cands = kept
	}
	res := compat.Select("typescript", pol, req.Min, cands)
	entry.Rejections = append(append([]string{}, rej...), res.Rejections...)
	entry.Candidates = candNote
	total := 0
	if local.Found {
		total++
	}
	if pathFound {
		total++
	}
	eligible := countEligibleCandidates(cands, req.Min, pol)
	ts := runner.ToolSelection{Name: "typescript", Policy: pol.Canonical(), Required: req.Required, Capabilities: req.Capabilities}
	if res.Selected != nil {
		sel := res.Selected
		ts.Path = sel.Path
		ts.Version = sel.Raw
		ts.Digest = sel.Digest
		ts.Source = sel.Source
		ts.Selected = sel.Version.String()
		ts.Available = true
		ts.Approved = true
		ts.Platform = runtime.GOOS + "/" + runtime.GOARCH
		if lc, ok := localByPath[sel.Path]; ok {
			ts.Local = true
			ts.TrustedLocal = true
			ts.RuntimePath = lc.RuntimePath
			ts.RuntimeVersion = lc.RuntimeVersion
			ts.RuntimeDigest = lc.RuntimeDigest
			ts.EntryKind = lc.EntryKind
			ts.Format = lc.Format
			ts.Source = lc.Source
		} else {
			ts.Source = "system PATH"
		}
		entry.Status = "selected"
		entry.Selected = sel.Version.String()
		entry.Version = sel.Raw
		entry.Digest = sel.Digest
		entry.Source = ts.Source
		entry.BestCandidate = sel.Version.String()
		entry.BestStatus = "selected"
		fillResolutionCounts(&entry, total, eligible, true, "typescript")
		return ts, entry
	}
	// 未选中：确定最佳候选与具体根因。
	if local.Found {
		entry.BestCandidate = localVersion
		switch {
		case !local.Usable && strings.Contains(local.Reason, "未批准"):
			entry.Status = "unapproved_candidate"
			entry.BestStatus = "unapproved"
			entry.Reason = fmt.Sprintf("本地 TypeScript %s 候选未批准（需隔离环境 trust approve-tool typescript 批准真实入口与摘要）", localVersion)
			if local.ProjectDir != "" {
				entry.Reason = fmt.Sprintf("子工程 %s 的本地 TypeScript %s 候选未批准（需隔离环境 trust approve-tool typescript 批准真实入口与摘要）", local.ProjectDir, localVersion)
			}
			ts.Reason = entry.Reason
		case !local.Usable && strings.Contains(local.Reason, "包装器") || !local.Usable && strings.Contains(local.Reason, "入口") && !strings.Contains(local.Reason, "需要 node"):
			entry.Status = "local_invalid"
			entry.BestStatus = "local_invalid"
			entry.Reason = local.Reason
			ts.Reason = entry.Reason
		case !local.Usable && (strings.Contains(local.Reason, "需要 node") || strings.Contains(local.Reason, "未找到 node") || strings.Contains(local.Reason, "运行时")):
			entry.Status = "runtime_missing"
			entry.BestStatus = "runtime_missing"
			entry.Reason = fmt.Sprintf("本地 TypeScript %s 需要 node 运行时，但 PATH 未找到 node", localVersion)
			if local.ProjectDir != "" {
				entry.Reason = fmt.Sprintf("子工程 %s 的本地 TypeScript %s 需要 node 运行时，但 PATH 未找到 node", local.ProjectDir, localVersion)
			}
			ts.Reason = entry.Reason
		case !local.Usable && strings.Contains(local.Reason, "不一致"):
			entry.Status = "version_mismatch"
			entry.BestStatus = "version_mismatch"
			entry.Reason = local.Reason
			ts.Reason = entry.Reason
		case !local.Usable:
			entry.Status = "local_invalid"
			entry.BestStatus = "local_invalid"
			entry.Reason = local.Reason
			ts.Reason = entry.Reason
		default:
			entry.Status = "version_conflict"
			entry.BestStatus = "version_rejected"
			entry.Reason = tsConflictReason(firstReasonClause(res.Reason), rej, total, localVersion)
			ts.Reason = entry.Reason
		}
	} else if len(rej) > 0 || len(cands) > 0 {
		if pathFound && entry.BestCandidate == "" {
			entry.BestCandidate = ""
		}
		entry.Status = "version_conflict"
		entry.BestStatus = "rejected"
		entry.Reason = tsConflictReason(firstReasonClause(res.Reason), rej, total, "")
		ts.Reason = entry.Reason
	} else {
		entry.Status = "unavailable"
		entry.BestStatus = "unavailable"
		entry.Reason = firstReasonClause(res.Reason)
		ts.Reason = entry.Reason
	}
	ts.Available = false
	ts.Rejections = entry.Rejections
	fillResolutionCounts(&entry, total, eligible, false, "typescript")
	return ts, entry
}

// conciseGoRejections 汇总非缓存路径类的拒绝原因（损坏/限制/版本等），控制长度供默认文本展示。
func conciseGoRejections(rejections []string) string {
	seen := map[string]bool{}
	var out []string
	for _, r := range rejections {
		if strings.Contains(r, "go-toolchain-cache") || strings.Contains(r, "toolchain@") {
			continue
		}
		r = strings.TrimSpace(r)
		if r == "" || seen[r] {
			continue
		}
		seen[r] = true
		if len([]rune(r)) > 140 {
			r = string([]rune(r)[:140]) + "…"
		}
		out = append(out, r)
		if len(out) >= 2 {
			break
		}
	}
	return strings.Join(out, "；")
}

// firstReasonClause 去掉 compat.Select 拼接的逐候选拒绝明细，仅保留结论句。
func firstReasonClause(reason string) string {
	if i := strings.Index(reason, "；"); i > 0 {
		return reason[:i]
	}
	return reason
}

// tsConflictReason 生成不含完整路径列表的 TypeScript 候选冲突摘要。
func tsConflictReason(base string, rejections []string, total int, best string) string {
	reason := base
	for _, r := range rejections {
		if strings.Contains(r, "不兼容") || strings.Contains(r, "项目固定") || strings.Contains(r, "版本") {
			short := r
			if i := strings.Index(short, ":"); i > 0 && i+2 < len(short) && (short[i+1] == '\\' || short[i+1] == '/') {
				short = short[:i]
			}
			if len(short) > 120 {
				short = short[:120]
			}
			reason += "；" + short
			break
		}
	}
	if best != "" {
		reason += fmt.Sprintf("；候选 %d 个，最佳候选 %s", total, best)
	}
	return reason
}

// resolvePIOGCC 为 PlatformIO 工程发现并选择目标交叉编译器，未批准候选只报告不执行。
func resolvePIOGCC(root string, t workspace.Target, req toolReq, pol compat.Policy, entry report.ResolutionEntry, cfg *config.Config, pio *runner.PIOInfo) (runner.ToolSelection, report.ResolutionEntry) {
	explicit := ""
	if cfg != nil && cfg.Toolchains != nil {
		if tc, ok := cfg.Toolchains["gcc"]; ok {
			explicit = tc.Path
		}
	}
	disc := runner.DiscoverPlatformIOCompilers(root, t.AbsRoot, pio, explicit)
	mcu := ""
	if pio != nil && pio.Primary != nil {
		mcu = runner.MCUDisplayName(pio.Primary.MCU)
	}
	var candNote []string
	for _, c := range disc.Candidates {
		candNote = append(candNote, fmt.Sprintf("%s %s %s", c.Source, c.Path, c.Version.String()))
	}
	rejections := append([]string{}, disc.Rejections...)
	for _, u := range disc.Unapproved {
		candNote = append(candNote, fmt.Sprintf("unapproved %s %s", u.Source, u.Path))
		rejections = append(rejections, fmt.Sprintf("已发现 %s 交叉编译器（%s）尚未批准: %s", mcu, u.Source, u.Path))
	}
	entry.Candidates = candNote
	entry.Rejections = rejections
	ts := runner.ToolSelection{Name: "gcc", Policy: pol.Canonical(), Required: req.Required, Capabilities: req.Capabilities}
	if disc.ExpectedPrefix != "" {
		entry.Requirement = "target=" + disc.ExpectedPrefix
	}
	if disc.ExplicitError != "" {
		ts.Available = false
		ts.Reason = disc.ExplicitError
		ts.Source = "显式工具链"
		entry.Status = "tool_error"
		entry.Reason = disc.ExplicitError
		return ts, entry
	}
	if len(disc.Candidates) == 0 {
		reason := "未找到已批准的 " + mcu + " 交叉编译器"
		if len(disc.Unapproved) > 0 {
			reason = fmt.Sprintf("已发现 %s 交叉编译器，尚未批准（%d 个候选）", mcu, len(disc.Unapproved))
			entry.Status = "unapproved_candidate"
		} else if len(rejections) > 0 {
			entry.Status = "unavailable"
		}
		if len(rejections) > 0 {
			reason += "；" + strings.Join(rejections, "；")
		}
		ts.Available = false
		ts.Reason = reason
		ts.Source = "PlatformIO toolchain"
		ts.Rejections = rejections
		entry.Reason = reason
		return ts, entry
	}
	res := compat.Select("gcc", pol, req.Min, disc.Candidates)
	entry.Rejections = append(entry.Rejections, res.Rejections...)
	if res.Selected == nil {
		reason := res.Reason
		if len(rejections) > 0 {
			reason += "；" + strings.Join(rejections, "；")
		}
		ts.Available = false
		ts.Reason = reason
		ts.Source = "PlatformIO toolchain"
		entry.Status = "version_conflict"
		entry.Reason = reason
		return ts, entry
	}
	sel := res.Selected
	ts.Path = sel.Path
	ts.Version = sel.Raw
	ts.Digest = sel.Digest
	ts.Source = sel.Source
	ts.Selected = sel.Version.String()
	ts.Available = true
	ts.Approved = true
	ts.Platform = runtime.GOOS + "/" + runtime.GOARCH
	entry.Status = "selected"
	entry.Selected = sel.Version.String()
	entry.Version = sel.Raw
	entry.Digest = sel.Digest
	entry.Source = sel.Source
	return ts, entry
}

// buildTargetEnvironmentViews 从 PlatformIO 解析结果生成终端树观测与聚合警告。
func buildTargetEnvironmentViews(tp *m6TargetPlan, root string, rcfg *config.Config, singleFile string) {
	if tp == nil || tp.PIO == nil {
		return
	}
	gccOK := false
	if ts, ok := tp.ToolSelections["gcc"]; ok && ts.Available && ts.Selected != "" {
		gccOK = true
	}
	for _, env := range tp.PIO.Envs {
		// 多板分别报告：所有已解析环境都进入观测，Active 标记默认环境。
		mcu := runner.MCUDisplayName(env.MCU)
		compiler := ""
		if env.ToolchainPrefix != "" {
			compiler = env.ToolchainPrefix + "-gcc"
		}
		approved := gccOK
		if tp.PIO.Primary != nil && env.Name == tp.PIO.Primary.Name && !gccOK {
			approved = false
		}
		tp.Observations = append(tp.Observations, report.ToolchainObservation{
			Project: tp.Target.Project, Target: tp.Target.Name, Ecosystem: "platformio",
			Environment: env.Name, MCU: mcu, Architecture: env.Architecture,
			Toolchain: env.ToolchainPrefix, Compiler: compiler, Approved: approved, Active: env.Active,
		})
	}
	gccUnapproved := false
	gccReason := ""
	for _, re := range tp.Resolution {
		if re.Tool == "gcc" && re.Status != "selected" {
			if re.Status == "unapproved_candidate" || strings.Contains(re.Reason, "尚未批准") || strings.Contains(strings.Join(re.Rejections, "；"), "未批准") {
				gccUnapproved = true
				gccReason = re.Reason
			}
		}
	}
	if gccUnapproved {
		mcu := ""
		if tp.PIO.Primary != nil {
			mcu = runner.MCUDisplayName(tp.PIO.Primary.MCU)
		}
		units := translationUnitCount(root, tp.Target, rcfg, singleFile)
		detail := ""
		if gccReason != "" {
			detail = gccReason
		}
		tp.Warnings = append(tp.Warnings, report.ToolWarning{
			Project: tp.Target.Project, Target: tp.Target.Name, Engine: "gcc.syntax", Tool: "gcc",
			Title:  "已发现 " + mcu + " 交叉编译器，尚未批准",
			Detail: detail,
			Impact: fmt.Sprintf("影响 %d 个翻译单元，已使用基础分析", units),
			Count:  units,
		})
	}
}

// translationUnitCount 统计目标内 C/C++ 翻译单元数量（不含头文件）。
func translationUnitCount(root string, t workspace.Target, rcfg *config.Config, singleFile string) int {
	excludes := append([]string{}, rcfg.Project.Exclude...)
	excludes = append(excludes, config.BusinessExcludePatterns(rcfg)...)
	files, err := config.MatchFiles(root, rcfg.Project.Include, excludes)
	if err != nil {
		return 0
	}
	n := 0
	for _, f := range files {
		switch strings.ToLower(filepath.Ext(f.Rel)) {
		case ".c", ".cc", ".cpp", ".cxx":
			n++
		}
	}
	return n
}

// resolveRustTool 解析配置的隔离 Rust 工具链（官方版本、通道或显式批准的自定义别名）。
func resolveRustTool(root string, t workspace.Target, req toolReq, pol compat.Policy, entry report.ResolutionEntry, cfg *config.Config) (runner.ToolSelection, report.ResolutionEntry) {
	var tc config.ToolchainConfig
	explicit := false
	if cfg != nil && cfg.Toolchains != nil {
		tc = cfg.Toolchains["rust"]
		explicit = tc.Channel != "" || tc.Provider != "" || tc.Path != ""
	}
	if !explicit {
		// 未显式配置时尝试读取项目 rust-toolchain.toml 与 .tools 隔离目录；仍未获批准的工具不会执行。
		if auto := runner.AutoDetectRustToolchainConfig(root, t.AbsRoot); auto != nil {
			tc = *auto
			explicit = true
		}
	}
	if !explicit {
		ts := resolveGenericTool(req, pol)
		return ts, applyGenericSelection(entry, req, pol, ts)
	}
	disc := runner.DiscoverRustToolchain(root, t.AbsRoot, &tc)
	var candNote []string
	for _, c := range disc.Tools {
		candNote = append(candNote, fmt.Sprintf("%s %s %s", c.Source, c.Path, c.Version.String()))
	}
	if disc.Spec.Channel != "" {
		candNote = append(candNote, fmt.Sprintf("channel=%s kind=%s target=%s", disc.Spec.Channel, disc.Spec.Kind, disc.Spec.Target))
	}
	entry.Candidates = candNote
	entry.Rejections = append([]string{}, disc.Rejections...)
	ts := runner.ToolSelection{
		Name: req.Name, Policy: pol.Canonical(), Required: req.Required, Capabilities: req.Capabilities,
		Provider: disc.Spec.Provider, Channel: disc.Spec.Channel, RustTarget: disc.Spec.Target,
		ToolchainKind: disc.Spec.Kind, ToolchainRoot: disc.Spec.ToolchainRoot,
		RustupHome: disc.Spec.RustupHome, CargoHome: disc.Spec.CargoHome,
	}
	if disc.Reason != "" {
		ts.Available = false
		ts.Reason = disc.Reason
		ts.Source = disc.Spec.Provider
		if disc.Unapproved {
			entry.Status = "unapproved_candidate"
		} else {
			entry.Status = "tool_error"
		}
		entry.Reason = disc.Reason
		return ts, entry
	}
	cand, ok := disc.Tools[req.Name]
	if !ok {
		reason := "Rust 工具链缺少 " + req.Name + " 候选"
		ts.Available = false
		ts.Reason = reason
		entry.Status = "unavailable"
		entry.Reason = reason
		return ts, entry
	}
	res := compat.Select(req.Name, pol, req.Min, []compat.Candidate{cand})
	entry.Rejections = append(entry.Rejections, res.Rejections...)
	if res.Selected == nil {
		ts.Available = false
		ts.Reason = res.Reason
		ts.Source = disc.Spec.Provider
		entry.Status = "version_conflict"
		entry.Reason = res.Reason
		return ts, entry
	}
	sel := res.Selected
	ts.Path = sel.Path
	ts.Version = sel.Raw
	ts.Digest = sel.Digest
	ts.Source = disc.Spec.Provider
	ts.Selected = sel.Version.String()
	ts.Available = true
	ts.Approved = true
	ts.Platform = runtime.GOOS + "/" + runtime.GOARCH
	if req.Name == "rustc" {
		if disc.Spec.Target != "" {
			entry.Requirement = "target=" + disc.Spec.Target
		} else if disc.Spec.Channel != "" {
			entry.Requirement = "channel=" + disc.Spec.Channel
		}
	}
	entry.Status = "selected"
	entry.Selected = sel.Version.String()
	entry.Version = sel.Raw
	entry.Digest = sel.Digest
	entry.Source = disc.Spec.Provider
	return ts, entry
}

// buildRustEnvironmentView 将隔离 Rust 工具链解析结果写入观测与聚合警告。
func buildRustEnvironmentView(tp *m6TargetPlan, cfg *config.Config) {
	if tp == nil {
		return
	}
	rustcTS, ok := tp.ToolSelections["rustc"]
	if !ok || rustcTS.Provider == "" {
		return
	}
	tc, hasCfg := config.ToolchainConfig{}, false
	if cfg != nil && cfg.Toolchains != nil {
		tc, hasCfg = cfg.Toolchains["rust"]
	}
	spec := &runner.RustToolchainSpec{
		Configured: true, Provider: rustcTS.Provider, ConfiguredFor: tc.Provider,
		Channel: rustcTS.Channel, Target: rustcTS.RustTarget, Kind: rustcTS.ToolchainKind,
		ToolchainRoot: rustcTS.ToolchainRoot, BinDir: "",
		RustupHome: rustcTS.RustupHome, CargoHome: rustcTS.CargoHome, AllowCustom: tc.AllowCustom,
	}
	if hasCfg && spec.ConfiguredFor == "" {
		if tc.Path != "" {
			spec.ConfiguredFor = "path"
		} else {
			spec.ConfiguredFor = "rustup"
		}
	}
	if rustcTS.Available {
		spec.RustcPath = rustcTS.Path
		spec.RustcVersion = rustcTS.Version
		if c, ok := tp.ToolSelections["cargo"]; ok && c.Available {
			spec.CargoPath = c.Path
			spec.CargoVersion = c.Version
		}
		if c, ok := tp.ToolSelections["clippy"]; ok && c.Available {
			spec.ClippyPath = c.Path
			spec.ClippyVersion = c.Version
		}
	}
	tp.Rust = spec
	channel := rustcTS.Channel
	if channel == "" {
		channel = rustcTS.Selected
	}
	tp.Observations = append(tp.Observations, report.ToolchainObservation{
		Project: tp.Target.Project, Target: tp.Target.Name, Ecosystem: "rust",
		Channel: channel, RustTarget: rustcTS.RustTarget, Provider: rustcTS.Provider,
		Kind: rustcTS.ToolchainKind, Approved: rustcTS.Available, Active: true,
	})
	if !rustcTS.Available && (strings.Contains(rustcTS.Reason, "尚未批准") || strings.Contains(rustcTS.Reason, "未批准")) {
		title := "已发现 Rust 工具链，尚未批准"
		if rustcTS.ToolchainKind == "custom-alias" {
			title = "已发现自定义 Rust 工具链，尚未批准"
		}
		tp.Warnings = append(tp.Warnings, report.ToolWarning{
			Project: tp.Target.Project, Target: tp.Target.Name, Engine: "rust.clippy", Tool: "clippy",
			Title: title, Detail: rustcTS.Reason, Impact: "已使用基础分析",
		})
	}
}

// basicToolNotices 在 basic 模式只声明不探测外部工具，保证零子进程。
func basicToolNotices(t workspace.Target, sel *catalog.Selection) ([]report.ResolutionEntry, []report.Capability) {
	reqs, err := collectToolRequirements(t, sel)
	if err != nil {
		return nil, nil
	}
	var res []report.ResolutionEntry
	var caps []report.Capability
	for _, req := range reqs {
		if req.NotExecutable {
			continue
		}
		res = append(res, report.ResolutionEntry{Tool: req.Name, Policy: req.Policy, Status: "not_probed", Reason: "basic 模式不探测外部工具"})
		caps = append(caps, report.Capability{Tool: req.Name, Name: strings.Join(req.Capabilities, "/"), Available: false, Optional: true, Reason: "basic 模式未探测"})
	}
	return res, caps
}

// buildExpectedLockM6 按共享计划与策略构造期望锁；basic 不探测外部工具。
func buildExpectedLockM6(plan *m6Plan, existing *config.Lock, strategy, mode, stage string) (*config.Lock, error) {
	if plan.Cfg == nil {
		return nil, fmt.Errorf("无配置模式不生成锁文件")
	}
	rulesDigest, err := config.DigestFS(standards.Assets, "rules")
	if err != nil {
		return nil, err
	}
	presetsDigest, err := config.DigestFS(standards.Assets, "presets")
	if err != nil {
		return nil, err
	}
	configDigest := config.DigestFile(config.ConfigFileName, plan.Raw)
	if plan.Cfg.IsSchema2() {
		configDigest = config.ConfigDigestM6(plan.Cfg)
	}
	useV2 := plan.Cfg.IsSchema2() || strategy == "range" || (strategy == "exact" && plan.Cfg.IsSchema2())
	if useV2 {
		if strategy == "" {
			strategy = "range"
		}
		if plan.Cfg.IsSchema2() {
			// 将目标所需但未显式声明的工具按 auto 写入锁策略。
			cfgCopy := *plan.Cfg
			cfgCopy.Projects = append([]config.ProjectConfig{}, plan.Cfg.Projects...)
			for i := range cfgCopy.Projects {
				p := &cfgCopy.Projects[i]
				tc := map[string]string{}
				for k, v := range p.Toolchain {
					tc[k] = canonicalOrRaw(v)
				}
				for _, tp := range plan.Targets {
					if tp.Target.Name != p.Name {
						continue
					}
					reqs, _ := collectToolRequirements(tp.Target, tp.Sel)
					for _, req := range reqs {
						if req.NotExecutable || strings.EqualFold(req.Name, "node") && !req.Required {
							continue
						}
						if _, ok := tc[req.Name]; !ok {
							tc[req.Name] = "auto"
						}
					}
				}
				if len(tc) > 0 {
					p.Toolchain = tc
				}
			}
			targets, err := config.BuildTargetLocks(&cfgCopy)
			if err != nil {
				return nil, err
			}
			var tools []config.ToolLock
			platformTools := map[string]string{}
			for _, tp := range plan.Targets {
				names := make([]string, 0, len(tp.ToolSelections))
				for n := range tp.ToolSelections {
					names = append(names, n)
				}
				sort.Strings(names)
				for _, n := range names {
					ts := tp.ToolSelections[n]
					if !ts.Available || ts.Path == "" || n == "node" {
						continue
					}
					exists := false
					for _, existingTool := range tools {
						if existingTool.Name == n {
							exists = true
							break
						}
					}
					if !exists {
						tools = append(tools, config.ToolLock{Name: n, Version: ts.Version})
					}
					platformTools[n] = ts.Digest
				}
			}
			platforms := map[string]config.PlatformLock{config.PlatformKey(): {Tools: platformTools}}
			lock, err := config.NewLockV2(toolVersion, catalog.RulesVersion, rulesDigest, presetsDigest, configDigest, strategy, targets, tools, platforms)
			if err != nil {
				return nil, err
			}
			if err := applyLocalLockFieldsM6(lock, plan); err != nil {
				return nil, err
			}
			if err := applyEvidenceDigestLockStage(lock, plan.Root, existing, stage); err != nil {
				return nil, err
			}
			return lock, nil
		}
		// schema 1 配置显式迁移到 schema 2 锁。
		targets, err := config.BuildTargetLocks(plan.Cfg)
		if err != nil {
			return nil, err
		}
		var tools []config.ToolLock
		platformTools := map[string]string{}
		for _, tp := range plan.Targets {
			for n, ts := range tp.ToolSelections {
				if !ts.Available || ts.Path == "" || n == "node" {
					continue
				}
				tools = append(tools, config.ToolLock{Name: n, Version: ts.Version})
				platformTools[n] = ts.Digest
			}
		}
		platforms := map[string]config.PlatformLock{config.PlatformKey(): {Tools: platformTools}}
		lock, err := config.NewLockV2(toolVersion, catalog.RulesVersion, rulesDigest, presetsDigest, configDigest, strategy, targets, tools, platforms)
		if err != nil {
			return nil, err
		}
		if err := applyLocalLockFieldsM6(lock, plan); err != nil {
			return nil, err
		}
		if err := applyEvidenceDigestLockStage(lock, plan.Root, existing, stage); err != nil {
			return nil, err
		}
		return lock, nil
	}
	// schema 1 保持旧锁结构；basic 模式复用现有工具字段避免探测。
	var tools []config.ToolLock
	platforms := map[string]config.PlatformLock{}
	if existing != nil && (mode == "basic" || planHasUnavailableTool(plan)) {
		// 工具缺失/冲突由执行阶段报告真实故障；锁校验不提前改写工具段。
		tools = existing.Tools
		platforms = existing.Platforms
	} else {
		seen := map[string]bool{}
		platTools := map[string]string{}
		for _, tp := range plan.Targets {
			names := make([]string, 0, len(tp.ToolSelections))
			for n := range tp.ToolSelections {
				names = append(names, n)
			}
			sort.Strings(names)
			for _, n := range names {
				ts := tp.ToolSelections[n]
				if !ts.Available || ts.Path == "" || n == "node" {
					continue
				}
				if !seen[n] {
					seen[n] = true
					tools = append(tools, config.ToolLock{Name: n, Version: ts.Version})
				}
				platTools[n] = ts.Digest
			}
		}
		if len(platTools) > 0 {
			platforms[config.PlatformKey()] = config.PlatformLock{Tools: platTools}
		}
	}
	lock := config.NewLock(toolVersion, catalog.RulesVersion, rulesDigest, presetsDigest, configDigest, tools, platforms)
	if err := applyLocalLockFieldsM6(lock, plan); err != nil {
		return nil, err
	}
	if err := applyEvidenceDigestLockStage(lock, plan.Root, existing, stage); err != nil {
		return nil, err
	}
	return lock, nil
}

// applyEvidenceDigestLockStage 仅在 release 阶段计算证据目录摘要；日常静态/CI 阶段不枚举证据。
func applyEvidenceDigestLockStage(lock *config.Lock, root string, existing *config.Lock, stage string) error {
	if stage != "release" {
		if existing != nil {
			lock.EvidenceDigest = existing.EvidenceDigest
		}
		return nil
	}
	return applyEvidenceDigestLock(lock, root)
}

// applyEvidenceDigestLock 将工作区 facts 证据目录摘要写入锁；无证据时保持空字段兼容旧锁。
func applyEvidenceDigestLock(lock *config.Lock, root string) error {
	digest, err := evidenceDirDigest(root)
	if err != nil {
		return err
	}
	lock.EvidenceDigest = digest
	return nil
}

// evidenceDirDigest 计算 .yofut/evidence 目录内所有普通文件的稳定摘要。
func evidenceDirDigest(root string) (string, error) {
	dir := filepath.Join(root, ".yofut", "evidence")
	st, err := os.Lstat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("读取 facts 证据目录失败: %w", err)
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return "", fmt.Errorf("facts 证据目录必须为普通目录且不能是链接")
	}
	entries := map[string][]byte{}
	err = filepath.WalkDir(dir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == dir {
			return nil
		}
		info, lerr := os.Lstat(p)
		if lerr != nil {
			return lerr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("facts 证据目录含符号链接: %s", filepath.ToSlash(p))
		}
		if d.IsDir() {
			return nil
		}
		data, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return rerr
		}
		entries[filepath.ToSlash(rel)] = data
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("计算 facts 证据摘要失败: %w", err)
	}
	if len(entries) == 0 {
		return "", nil
	}
	return config.HashEntries(entries), nil
}

// applyLocalLockFieldsM6 按计划中的本地来源计算锁扩展字段。
func applyLocalLockFieldsM6(lock *config.Lock, plan *m6Plan) error {
	if len(plan.Local) == 0 {
		return nil
	}
	var locks []config.LocalSourceLock
	for _, src := range plan.Local {
		rulesDigest, err := config.DigestFS(src.FS, "rules")
		if err != nil {
			return err
		}
		presetsDigest, err := config.DigestFS(src.FS, "profiles")
		if err != nil {
			return err
		}
		fixturesDigest, err := config.DigestFS(src.FS, "fixtures")
		if err != nil {
			return err
		}
		plansDigest, perr := localPlansDigest(src)
		if perr != nil {
			return perr
		}
		stagesDigest, serr := localStagesDigest(src, plan.Cat)
		if serr != nil {
			return serr
		}
		locks = append(locks, config.LocalSourceLock{Root: src.Root, RulesDigest: rulesDigest, PresetsDigest: presetsDigest, FixturesDigest: fixturesDigest, PlansDigest: plansDigest, StagesDigest: stagesDigest})
	}
	sort.Slice(locks, func(i, j int) bool { return locks[i].Root < locks[j].Root })
	lock.LocalSources = locks
	entries := map[string][]byte{}
	for _, t := range lock.Tools {
		entries["tool/"+t.Name] = []byte(t.Version)
	}
	for plat, p := range lock.Platforms {
		for tool, digest := range p.Tools {
			entries["platform/"+plat+"/"+tool] = []byte(digest)
		}
	}
	lock.AdaptersDigest = config.HashEntries(entries)
	return nil
}

// planHasUnavailableTool 判断是否存在未满足的工具求解结果。
func planHasUnavailableTool(plan *m6Plan) bool {
	for _, tp := range plan.Targets {
		for _, re := range tp.Resolution {
			if re.Tool == "node" || re.Status == "declarative" || re.Status == "selected" || re.Status == "not_probed" {
				continue
			}
			return true
		}
	}
	return false
}
