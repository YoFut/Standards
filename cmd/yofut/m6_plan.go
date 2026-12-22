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
func prepareM6Plan(root string, opt *cliOptions, singleFile string) (*m6Plan, error) {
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
		if opt.analysisMode == "basic" {
			tp.ToolSelections = nil
			tp.Resolution, tp.Capabilities = basicToolNotices(t, sel)
		} else {
			tp.ToolSelections, tp.Resolution, tp.Capabilities, tp.PlanFailures = planTargetTools(t, sel, opt.analysisMode)
		}
		tp.Files = targetFileCount(rootAbs, t, rcfg, singleFile)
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
						tp.ToolSelections, tp.Resolution, tp.Capabilities, tp.PlanFailures = planTargetTools(tp.Target, refined, opt.analysisMode)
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
	if cfg != nil {
		policy = cfg.Policy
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
		Schema:  1,
		Extends: append([]string{}, t.Presets...),
		Project: config.Project{Name: t.Name, Include: append([]string{}, t.Include...), Exclude: excludes},
		Rules:   t.Rules,
		Policy:  policy,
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

// planTargetTools 按能力与项目约束探测并选择工具；不下载、不执行项目内工具。
func planTargetTools(t workspace.Target, sel *catalog.Selection, mode string) (map[string]runner.ToolSelection, []report.ResolutionEntry, []report.Capability, []report.Failure) {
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
		ts, found := runner.ProbeSystemTool(req.Name)
		if !found {
			reason := "未找到 " + req.Name + " 工具"
			ts = runner.ToolSelection{Name: req.Name, Available: false, Reason: reason, Policy: pol.Canonical(), Required: req.Required, Source: "PATH"}
		} else if !ts.Available {
			reason := "工具输出损坏: " + ts.Reason
			ts.Reason = reason
			ts.Policy = pol.Canonical()
			ts.Required = req.Required
			entry.Status = "tool_error"
		} else {
			ver, verr := compat.ExtractVersion(ts.Version)
			if verr != nil {
				reason := "工具版本输出损坏: " + verr.Error()
				ts = runner.ToolSelection{Name: req.Name, Path: ts.Path, Digest: ts.Digest, Version: ts.Version, Available: false, Reason: reason, Policy: pol.Canonical(), Required: req.Required, Source: "PATH"}
				entry.Status = "tool_error"
			} else {
				// TypeScript 项目约束不能被全局版本悄悄替换。
				if req.Name == "typescript" {
					if maj, min, exact, ok := tsProjectConstraint(t.AbsRoot); ok {
						compatible := true
						if exact != nil {
							compatible = ver.Compare(*exact) == 0
						} else if min > 0 {
							compatible = ver.Major == maj && ver.Minor == min
						} else {
							compatible = ver.Major == maj
						}
						if !compatible {
							reason := fmt.Sprintf("项目固定 TypeScript %d.%d.x，不能用全局 %s 替换", maj, min, ver.String())
							ts = runner.ToolSelection{Name: req.Name, Path: ts.Path, Digest: ts.Digest, Version: ts.Version, Available: false, Reason: reason, Policy: pol.Canonical(), Required: req.Required, Source: "PATH"}
							entry.Status = "version_conflict"
							entry.Reason = reason
						}
					}
				}
				if ts.Available {
					cands := []compat.Candidate{{
						Tool: req.Name, Source: "system PATH", Priority: 4, Path: ts.Path, Digest: ts.Digest,
						Raw: ts.Version, Version: ver, Approved: true,
					}}
					res := compat.Select(req.Name, pol, req.Min, cands)
					entry.Rejections = res.Rejections
					if res.Selected == nil {
						entry.Status = "version_conflict"
						entry.Reason = res.Reason
						ts.Available = false
						ts.Reason = res.Reason
						ts.Approved = true
						ts.Policy = pol.Canonical()
						ts.Required = req.Required
					} else {
						entry.Status = "selected"
						entry.Selected = ver.String()
						entry.Version = ts.Version
						entry.Digest = ts.Digest
						entry.Source = "system PATH"
						ts.Selected = ver.String()
						ts.Approved = true
						ts.Policy = pol.Canonical()
						ts.Required = req.Required
						ts.Capabilities = req.Capabilities
						ts.Platform = runtime.GOOS + "/" + runtime.GOARCH
					}
				}
			}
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
			Version: ts.Version, Digest: ts.Digest, Source: "PATH", Reason: ts.Reason,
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
func buildExpectedLockM6(plan *m6Plan, existing *config.Lock, strategy, mode string) (*config.Lock, error) {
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
	return lock, nil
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
		locks = append(locks, config.LocalSourceLock{Root: src.Root, RulesDigest: rulesDigest, PresetsDigest: presetsDigest, FixturesDigest: fixturesDigest})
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
