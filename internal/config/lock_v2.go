// 本文件实现 M6 schema 2 范围/精确锁的构造、校验与漂移比较。
package config

import (
	"fmt"
	"sort"
	"strings"

	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/compat"
)

// BuildTargetLocks 从配置构造稳定的目标策略锁列表（按名称排序）。
func BuildTargetLocks(cfg *Config) ([]TargetLock, error) {
	if cfg == nil {
		return nil, fmt.Errorf("配置为空")
	}
	targets := cfg.Targets()
	out := make([]TargetLock, 0, len(targets))
	for _, p := range targets {
		presets := append([]string{}, EffectiveExtends(cfg, p)...)
		include := append([]string{}, p.Include...)
		sort.Strings(include)
		exclude := append([]string{}, p.Exclude...)
		sort.Strings(exclude)
		toolchain := map[string]string{}
		for name, raw := range p.Toolchain {
			pol, err := compat.ParsePolicy(raw)
			if err != nil {
				return nil, fmt.Errorf("工程 %q 的 toolchain.%s 无效: %w", p.Name, name, err)
			}
			toolchain[name] = pol.Canonical()
		}
		if len(toolchain) == 0 {
			toolchain = nil
		}
		entries := map[string][]byte{
			"name":    []byte(p.Name),
			"root":    []byte(p.Root),
			"kind":    []byte(p.Kind),
			"presets": []byte(strings.Join(presets, "\n")),
			"include": []byte(strings.Join(include, "\n")),
			"exclude": []byte(strings.Join(exclude, "\n")),
		}
		toolNames := make([]string, 0, len(toolchain))
		for name := range toolchain {
			toolNames = append(toolNames, name)
		}
		sort.Strings(toolNames)
		for _, name := range toolNames {
			entries["toolchain/"+name] = []byte(toolchain[name])
		}
		out = append(out, TargetLock{
			Name:         p.Name,
			Root:         p.Root,
			Kind:         p.Kind,
			Presets:      presets,
			Include:      include,
			Exclude:      exclude,
			Toolchain:    toolchain,
			PolicyDigest: HashEntries(entries),
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// BuildToolPolicies 从目标锁收集规范化工具策略（按工具与规范化策略排序）。
func BuildToolPolicies(targets []TargetLock) ([]ToolPolicyLock, error) {
	seen := map[string]bool{}
	var out []ToolPolicyLock
	for _, t := range targets {
		names := make([]string, 0, len(t.Toolchain))
		for name := range t.Toolchain {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			pol, err := compat.ParsePolicy(t.Toolchain[name])
			if err != nil {
				return nil, fmt.Errorf("目标 %s 工具 %s 策略无效: %w", t.Name, name, err)
			}
			key := name + "|" + pol.Canonical()
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, ToolPolicyLock{
				Tool:   name,
				Policy: pol.Canonical(),
				Digest: pol.Digest(),
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Tool != out[j].Tool {
			return out[i].Tool < out[j].Tool
		}
		return out[i].Policy < out[j].Policy
	})
	return out, nil
}

// CapabilitiesDigest 计算必需能力集合摘要；与补丁版本无关。
func CapabilitiesDigest(targets []TargetLock) string {
	caps := map[string]bool{}
	for _, t := range targets {
		switch t.Kind {
		case "go-module", "go-workspace":
			caps["go:module-load"] = true
			caps["go:stdlib-types"] = true
			caps["go:alias-resolution"] = true
		case "vite", "react", "vue", "node", "typescript", "package":
			caps["typescript:project-config"] = true
			caps["typescript:no-emit"] = true
			caps["typescript:diagnostics"] = true
			caps["node:version"] = true
			caps["node:esm"] = true
			if t.Kind == "react" {
				caps["react:jsx"] = true
				caps["react:tsx"] = true
				caps["react:hooks"] = true
			}
			if t.Kind == "vue" {
				caps["vue:sfc"] = true
				caps["vue:template"] = true
				caps["vue:script"] = true
			}
		case "cargo", "rust":
			caps["rust:cargo-metadata"] = true
			caps["rust:clippy-json"] = true
			caps["rust:target"] = true
		case "platformio", "cmake", "compile-db", "cpp", "c":
			caps["gcc:syntax-only"] = true
			caps["gcc:diagnostics"] = true
			caps["gcc:target"] = true
		}
		for tool := range t.Toolchain {
			caps["policy:"+tool] = true
		}
	}
	entries := map[string][]byte{}
	for c := range caps {
		entries[c] = []byte("required")
	}
	return HashEntries(entries)
}

// NewLockV2 构造 schema 2 锁；range 策略不固定补丁，exact 策略记录实际版本与平台摘要。
func NewLockV2(cliVersion, rulesVersion, rulesDigest, presetsDigest, configDigest, strategy string,
	targets []TargetLock, tools []ToolLock, platforms map[string]PlatformLock) (*Lock, error) {
	if strategy != "range" && strategy != "exact" {
		return nil, fmt.Errorf("锁策略必须为 range 或 exact")
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("schema 2 锁缺少工程目标")
	}
	policies, err := BuildToolPolicies(targets)
	if err != nil {
		return nil, err
	}
	l := &Lock{
		Schema:             LockSchemaVersionM6,
		CLIVersion:         cliVersion,
		RulesVersion:       rulesVersion,
		RulesDigest:        rulesDigest,
		PresetsDigest:      presetsDigest,
		ConfigDigest:       configDigest,
		Strategy:           strategy,
		Targets:            append([]TargetLock{}, targets...),
		ToolPolicies:       policies,
		CapabilitiesDigest: CapabilitiesDigest(targets),
		Tools:              []ToolLock{},
		Platforms:          map[string]PlatformLock{},
	}
	if strategy == "exact" {
		ts := append([]ToolLock{}, tools...)
		sort.Slice(ts, func(i, j int) bool { return ts[i].Name < ts[j].Name })
		ps := map[string]PlatformLock{}
		for k, v := range platforms {
			toolsCopy := map[string]string{}
			for tk, tv := range v.Tools {
				toolsCopy[tk] = tv
			}
			ps[k] = PlatformLock{Tools: toolsCopy}
		}
		l.Tools = ts
		l.Platforms = ps
	}
	return l, nil
}

// validateLockV2 校验 schema 2 锁。
func validateLockV2(l *Lock) error {
	if l.Strategy != "range" && l.Strategy != "exact" {
		return fmt.Errorf("%s: schema 2 锁字段 strategy 必须为 range 或 exact", LockFileName)
	}
	if strings.TrimSpace(l.CLIVersion) == "" || strings.TrimSpace(l.RulesVersion) == "" {
		return fmt.Errorf("%s: cliVersion 与 rulesVersion 不能为空", LockFileName)
	}
	for name, val := range map[string]string{
		"rulesDigest": l.RulesDigest, "presetsDigest": l.PresetsDigest, "configDigest": l.ConfigDigest,
		"capabilitiesDigest": l.CapabilitiesDigest,
	} {
		if !digestPattern.MatchString(val) {
			return fmt.Errorf("%s: 字段 %s 不是合法的 sha256 摘要", LockFileName, name)
		}
	}
	if len(l.Targets) == 0 {
		return fmt.Errorf("%s: schema 2 锁缺少 targets", LockFileName)
	}
	seenTargets := map[string]bool{}
	for i, t := range l.Targets {
		if strings.TrimSpace(t.Name) == "" || strings.TrimSpace(t.Root) == "" || strings.TrimSpace(t.Kind) == "" {
			return fmt.Errorf("%s: targets[%d] 的 name/root/kind 不能为空", LockFileName, i)
		}
		if seenTargets[t.Name] {
			return fmt.Errorf("%s: targets 含重复工程 %q", LockFileName, t.Name)
		}
		seenTargets[t.Name] = true
		if !digestPattern.MatchString(t.PolicyDigest) {
			return fmt.Errorf("%s: targets[%d].policyDigest 格式非法", LockFileName, i)
		}
		for tool, policy := range t.Toolchain {
			p, err := compat.ParsePolicy(policy)
			if err != nil {
				return fmt.Errorf("%s: targets[%d].toolchain.%s 策略非法: %w", LockFileName, i, tool, err)
			}
			if p.Canonical() != policy {
				return fmt.Errorf("%s: targets[%d].toolchain.%s 未规范化，应为 %s", LockFileName, i, tool, p.Canonical())
			}
		}
	}
	seenPolicies := map[string]bool{}
	for i, tp := range l.ToolPolicies {
		if strings.TrimSpace(tp.Tool) == "" {
			return fmt.Errorf("%s: toolPolicies[%d].tool 不能为空", LockFileName, i)
		}
		p, err := compat.ParsePolicy(tp.Policy)
		if err != nil || p.Canonical() != tp.Policy {
			return fmt.Errorf("%s: toolPolicies[%d].policy 未规范化或非法", LockFileName, i)
		}
		if !digestPattern.MatchString(tp.Digest) || tp.Digest != p.Digest() {
			return fmt.Errorf("%s: toolPolicies[%d].digest 与策略不符", LockFileName, i)
		}
		key := tp.Tool + "|" + tp.Policy
		if seenPolicies[key] {
			return fmt.Errorf("%s: toolPolicies 含重复条目 %s", LockFileName, key)
		}
		seenPolicies[key] = true
	}
	for i, t := range l.Tools {
		if strings.TrimSpace(t.Name) == "" || strings.TrimSpace(t.Version) == "" {
			return fmt.Errorf("%s: tools[%d] 的 name 与 version 不能为空", LockFileName, i)
		}
	}
	for plat, entry := range l.Platforms {
		if !strings.Contains(plat, "/") {
			return fmt.Errorf("%s: 平台键 %q 格式应为 os/arch", LockFileName, plat)
		}
		for tool, digest := range entry.Tools {
			if strings.TrimSpace(tool) == "" || !digestPattern.MatchString(digest) {
				return fmt.Errorf("%s: 平台 %s 工具 %s 的摘要格式非法", LockFileName, plat, tool)
			}
		}
	}
	if l.Strategy == "exact" && len(l.ToolPolicies) > 0 && len(l.Tools) == 0 {
		return fmt.Errorf("%s: exact 策略锁必须记录实际工具版本", LockFileName)
	}
	// 本地来源与适配器摘要沿用既有校验规则。
	seenRoots := map[string]bool{}
	for i, src := range l.LocalSources {
		if err := catalog.ValidateRelativePath(src.Root); err != nil {
			return fmt.Errorf("%s: localSources[%d].root 无效: %w", LockFileName, i, err)
		}
		if seenRoots[src.Root] {
			return fmt.Errorf("%s: localSources 含重复根目录 %q", LockFileName, src.Root)
		}
		seenRoots[src.Root] = true
		for name, val := range map[string]string{
			"rulesDigest": src.RulesDigest, "presetsDigest": src.PresetsDigest, "fixturesDigest": src.FixturesDigest,
		} {
			if !digestPattern.MatchString(val) {
				return fmt.Errorf("%s: localSources[%d].%s 不是合法的 sha256 摘要", LockFileName, i, name)
			}
		}
		if src.PlansDigest != "" && !digestPattern.MatchString(src.PlansDigest) {
			return fmt.Errorf("%s: localSources[%d].plansDigest 不是合法的 sha256 摘要", LockFileName, i)
		}
		if src.StagesDigest != "" && !digestPattern.MatchString(src.StagesDigest) {
			return fmt.Errorf("%s: localSources[%d].stagesDigest 不是合法的 sha256 摘要", LockFileName, i)
		}
	}
	if l.AdaptersDigest != "" && !digestPattern.MatchString(l.AdaptersDigest) {
		return fmt.Errorf("%s: 字段 adaptersDigest 不是合法的 sha256 摘要", LockFileName)
	}
	if l.EvidenceDigest != "" && !digestPattern.MatchString(l.EvidenceDigest) {
		return fmt.Errorf("%s: 字段 evidenceDigest 不是合法的 sha256 摘要", LockFileName)
	}
	return nil
}

// compareLockV2 比较 schema 2 锁；range 策略忽略补丁级版本与二进制摘要漂移。
func compareLockV2(lock, want *Lock) []string {
	var diffs []string
	if lock.Schema != LockSchemaVersionM6 || want.Schema != LockSchemaVersionM6 {
		return []string{fmt.Sprintf("锁 schema 不同（锁文件 %d，当前 %d），请显式执行 lock --update 迁移", lock.Schema, want.Schema)}
	}
	if lock.Strategy != want.Strategy {
		diffs = append(diffs, fmt.Sprintf("锁策略漂移: 锁文件 %q，当前 %q", lock.Strategy, want.Strategy))
	}
	if lock.RulesDigest != want.RulesDigest {
		diffs = append(diffs, fmt.Sprintf("规则目录摘要漂移: 锁文件 %s，当前 %s", lock.RulesDigest, want.RulesDigest))
	}
	if lock.PresetsDigest != want.PresetsDigest {
		diffs = append(diffs, fmt.Sprintf("预设摘要漂移: 锁文件 %s，当前 %s", lock.PresetsDigest, want.PresetsDigest))
	}
	if lock.ConfigDigest != want.ConfigDigest {
		diffs = append(diffs, fmt.Sprintf("配置摘要漂移: 锁文件 %s，当前 %s", lock.ConfigDigest, want.ConfigDigest))
	}
	if lock.CapabilitiesDigest != want.CapabilitiesDigest {
		diffs = append(diffs, fmt.Sprintf("必需能力摘要漂移: 锁文件 %s，当前 %s", lock.CapabilitiesDigest, want.CapabilitiesDigest))
	}
	// 目标策略比较。
	lockTargets := map[string]TargetLock{}
	for _, t := range lock.Targets {
		lockTargets[t.Name] = t
	}
	wantTargets := map[string]TargetLock{}
	for _, t := range want.Targets {
		wantTargets[t.Name] = t
	}
	names := make([]string, 0, len(lockTargets)+len(wantTargets))
	seen := map[string]bool{}
	for n := range lockTargets {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	for n := range wantTargets {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		lt, lok := lockTargets[name]
		wt, wok := wantTargets[name]
		switch {
		case !lok:
			diffs = append(diffs, fmt.Sprintf("锁文件缺少工程目标 %s", name))
		case !wok:
			diffs = append(diffs, fmt.Sprintf("锁文件包含已移除工程目标 %s", name))
		default:
			if lt.Root != wt.Root || lt.Kind != wt.Kind || lt.PolicyDigest != wt.PolicyDigest ||
				strings.Join(lt.Presets, ",") != strings.Join(wt.Presets, ",") ||
				strings.Join(lt.Include, ",") != strings.Join(wt.Include, ",") ||
				strings.Join(lt.Exclude, ",") != strings.Join(wt.Exclude, ",") {
				diffs = append(diffs, fmt.Sprintf("工程目标 %s 的策略漂移", name))
			}
			ltTools := normalizedMap(lt.Toolchain)
			wtTools := normalizedMap(wt.Toolchain)
			if ltTools != wtTools {
				diffs = append(diffs, fmt.Sprintf("工程目标 %s 的工具范围策略漂移: 锁文件 %s，当前 %s", name, ltTools, wtTools))
			}
		}
	}
	if lockLocal := toolPoliciesKey(lock.ToolPolicies); lockLocal != toolPoliciesKey(want.ToolPolicies) {
		diffs = append(diffs, fmt.Sprintf("工具范围策略漂移: 锁文件 %s，当前 %s", lockLocal, toolPoliciesKey(want.ToolPolicies)))
	}
	// localSources 与 adaptersDigest 比较（复用旧语义）。
	lockLocal := map[string]LocalSourceLock{}
	for _, src := range lock.LocalSources {
		lockLocal[src.Root] = src
	}
	wantLocal := map[string]LocalSourceLock{}
	for _, src := range want.LocalSources {
		wantLocal[src.Root] = src
	}
	localRoots := make([]string, 0, len(lockLocal)+len(wantLocal))
	seenLocal := map[string]bool{}
	for root := range lockLocal {
		if !seenLocal[root] {
			seenLocal[root] = true
			localRoots = append(localRoots, root)
		}
	}
	for root := range wantLocal {
		if !seenLocal[root] {
			seenLocal[root] = true
			localRoots = append(localRoots, root)
		}
	}
	sort.Strings(localRoots)
	for _, root := range localRoots {
		lv, lok := lockLocal[root]
		wv, wok := wantLocal[root]
		switch {
		case !lok:
			diffs = append(diffs, fmt.Sprintf("锁文件缺少本地规则来源 %s 的摘要", root))
		case !wok:
			diffs = append(diffs, fmt.Sprintf("锁文件包含已移除的本地规则来源 %s", root))
		default:
			if lv.RulesDigest != wv.RulesDigest || lv.PresetsDigest != wv.PresetsDigest || lv.FixturesDigest != wv.FixturesDigest {
				diffs = append(diffs, fmt.Sprintf("本地规则来源 %s 的摘要漂移", root))
			}
			if lv.PlansDigest != wv.PlansDigest {
				if lv.PlansDigest == "" && wv.PlansDigest != "" {
					diffs = append(diffs, fmt.Sprintf("[计划待迁移] 本地规则来源 %s 未记录分析计划摘要: 锁文件缺少 plansDigest，当前 %s", root, wv.PlansDigest))
				} else {
					diffs = append(diffs, fmt.Sprintf("[计划漂移] 本地规则来源 %s 的分析计划摘要不一致: 锁文件 %q，当前 %q", root, lv.PlansDigest, wv.PlansDigest))
				}
			}
			if lv.StagesDigest != wv.StagesDigest {
				if lv.StagesDigest == "" && wv.StagesDigest != "" {
					diffs = append(diffs, fmt.Sprintf("[阶段待迁移] 本地规则来源 %s 未记录阶段摘要: 锁文件缺少 stagesDigest，当前 %s", root, wv.StagesDigest))
				} else {
					diffs = append(diffs, fmt.Sprintf("[阶段漂移] 本地规则来源 %s 的阶段摘要不一致: 锁文件 %q，当前 %q", root, lv.StagesDigest, wv.StagesDigest))
				}
			}
		}
	}
	if lock.AdaptersDigest != want.AdaptersDigest {
		diffs = append(diffs, fmt.Sprintf("本地适配器版本摘要漂移: 锁文件 %q，当前 %q", lock.AdaptersDigest, want.AdaptersDigest))
	}
	if lock.EvidenceDigest != want.EvidenceDigest {
		diffs = append(diffs, fmt.Sprintf("facts 证据摘要漂移: 锁文件 %q，当前 %q（请显式运行 lock --update）", lock.EvidenceDigest, want.EvidenceDigest))
	}
	if lock.Strategy == "exact" {
		lockTools := map[string]string{}
		for _, t := range lock.Tools {
			lockTools[t.Name] = t.Version
		}
		wantTools := map[string]string{}
		for _, t := range want.Tools {
			wantTools[t.Name] = t.Version
		}
		toolNames := make([]string, 0, len(lockTools)+len(wantTools))
		seenTools := map[string]bool{}
		for n := range lockTools {
			if !seenTools[n] {
				seenTools[n] = true
				toolNames = append(toolNames, n)
			}
		}
		for n := range wantTools {
			if !seenTools[n] {
				seenTools[n] = true
				toolNames = append(toolNames, n)
			}
		}
		sort.Strings(toolNames)
		for _, name := range toolNames {
			lv, lok := lockTools[name]
			wv, wok := wantTools[name]
			switch {
			case !lok:
				diffs = append(diffs, fmt.Sprintf("精确锁缺少工具 %s 的版本记录", name))
			case !wok:
				diffs = append(diffs, fmt.Sprintf("精确锁包含未选中的工具记录 %s", name))
			case lv != wv:
				diffs = append(diffs, fmt.Sprintf("精确锁工具 %s 版本漂移: 锁文件 %q，当前 %q", name, lv, wv))
			}
		}
		for plat, wantPlat := range want.Platforms {
			lockPlat, ok := lock.Platforms[plat]
			if !ok {
				diffs = append(diffs, fmt.Sprintf("精确锁缺少平台 %s 的工具摘要", plat))
				continue
			}
			toolNames := make([]string, 0, len(wantPlat.Tools))
			for t := range wantPlat.Tools {
				toolNames = append(toolNames, t)
			}
			sort.Strings(toolNames)
			for _, tool := range toolNames {
				got, ok := lockPlat.Tools[tool]
				if !ok {
					diffs = append(diffs, fmt.Sprintf("精确锁缺少平台 %s 工具 %s 的摘要", plat, tool))
				} else if got != wantPlat.Tools[tool] {
					diffs = append(diffs, fmt.Sprintf("精确锁平台 %s 工具 %s 摘要漂移", plat, tool))
				}
			}
		}
	}
	return diffs
}

func normalizedMap(m map[string]string) string {
	if len(m) == 0 {
		return "{}"
	}
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, k := range names {
		parts = append(parts, k+"="+m[k])
	}
	return strings.Join(parts, ";")
}

func toolPoliciesKey(list []ToolPolicyLock) string {
	if len(list) == 0 {
		return "[]"
	}
	parts := make([]string, 0, len(list))
	for _, p := range list {
		parts = append(parts, fmt.Sprintf("%s=%s(%s,%t)", p.Tool, p.Policy, p.Digest, p.Mandatory))
	}
	sort.Strings(parts)
	return strings.Join(parts, ";")
}
