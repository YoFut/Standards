// 本文件实现多适配器事实合并、冲突检测与未知降级。
package factsproto

import "fmt"

// Merge 合并同一语言的两个事实集合；冲突记录到 issues 并降级语义能力状态。
//
// 合并不会用后写覆盖先写：标量上下文冲突保留前者并生成 conflict 问题，
// 同时把语义能力降为 partial，迫使相关规则输出 unknown 而不是虚假通过。
func Merge(base, extra *Facts) (*Facts, []Issue) {
	if base == nil {
		return extra, nil
	}
	if extra == nil {
		return base, nil
	}
	out := *base
	if base.Language != extra.Language {
		issue := Issue{
			Kind:    "conflict",
			Path:    base.Context.Root,
			Detail:  fmt.Sprintf("事实语言冲突: %s vs %s", base.Language, extra.Language),
			Affects: []string{base.Language, extra.Language},
		}
		return &out, []Issue{issue}
	}
	var issues []Issue
	conflict := false
	out.Toolchain = mergeToolchain(base.Toolchain, extra.Toolchain, &issues, &conflict)
	out.Context = mergeContext(base.Context, extra.Context, &issues, &conflict)
	out.Capabilities = mergeCapabilities(base.Capabilities, extra.Capabilities)
	out.Coverage = Coverage{
		DiscoveredFiles: base.Coverage.DiscoveredFiles + extra.Coverage.DiscoveredFiles,
		AnalyzedFiles:   base.Coverage.AnalyzedFiles + extra.Coverage.AnalyzedFiles,
		ExcludedFiles:   base.Coverage.ExcludedFiles + extra.Coverage.ExcludedFiles,
		UnknownFiles:    base.Coverage.UnknownFiles + extra.Coverage.UnknownFiles,
		Packages:        append(append([]string{}, base.Coverage.Packages...), extra.Coverage.Packages...),
		UnknownReasons:  append(append([]string{}, base.Coverage.UnknownReasons...), extra.Coverage.UnknownReasons...),
	}
	out.Diagnostics = append(append([]Diagnostic{}, base.Diagnostics...), extra.Diagnostics...)
	out.Symbols = append(append([]Symbol{}, base.Symbols...), extra.Symbols...)
	out.Types = append(append([]TypeFact{}, base.Types...), extra.Types...)
	out.Calls = append(append([]Call{}, base.Calls...), extra.Calls...)
	out.CallTargets = append(append([]CallTarget{}, base.CallTargets...), extra.CallTargets...)
	out.Constants = append(append([]Constant{}, base.Constants...), extra.Constants...)
	out.Dataflow = append(append([]Dataflow{}, base.Dataflow...), extra.Dataflow...)
	out.UnknownEdges = append(append([]UnknownEdge{}, base.UnknownEdges...), extra.UnknownEdges...)
	out.Issues = append(append([]Issue{}, base.Issues...), extra.Issues...)
	out.Issues = append(out.Issues, issues...)
	if conflict {
		// 上下文/工具链冲突时，语义能力不得保持 complete。
		out.Capabilities.TypeInformation = degrade(out.Capabilities.TypeInformation)
		out.Capabilities.ResolvedSymbols = degrade(out.Capabilities.ResolvedSymbols)
		out.Capabilities.ResolvedCalls = degrade(out.Capabilities.ResolvedCalls)
		out.Capabilities.ConstantEvaluation = degrade(out.Capabilities.ConstantEvaluation)
		out.Capabilities.ArrayBoundKind = degrade(out.Capabilities.ArrayBoundKind)
		out.Capabilities.CallGraph = degrade(out.Capabilities.CallGraph)
		out.Capabilities.Dataflow = degrade(out.Capabilities.Dataflow)
	}
	out.Normalize()
	return &out, issues
}

func degrade(status string) string {
	switch NormalizeStatus(status) {
	case string(StatusComplete):
		return string(StatusPartial)
	case string(StatusPartial):
		return string(StatusPartial)
	case string(StatusUnsupported):
		return string(StatusUnsupported)
	case string(StatusUnavailable):
		return string(StatusUnavailable)
	default:
		return string(StatusFailed)
	}
}

func mergeToolchain(a, b Toolchain, issues *[]Issue, conflict *bool) Toolchain {
	out := a
	if out.Name == "" {
		out.Name = b.Name
	}
	if out.Version == "" {
		out.Version = b.Version
	}
	if out.RawVersion == "" {
		out.RawVersion = b.RawVersion
	}
	if out.Digest == "" {
		out.Digest = b.Digest
	}
	if out.Path == "" {
		out.Path = b.Path
	}
	if out.Source == "" {
		out.Source = b.Source
	}
	if a.Digest != "" && b.Digest != "" && a.Digest != b.Digest {
		*conflict = true
		*issues = append(*issues, Issue{
			Kind:   "conflict",
			Detail: fmt.Sprintf("工具链摘要冲突: %s vs %s", a.Digest, b.Digest),
		})
	}
	return out
}

func mergeContext(a, b Context, issues *[]Issue, conflict *bool) Context {
	out := a
	fill := func(dst *string, src string, field string) {
		if *dst == "" {
			*dst = src
			return
		}
		if src != "" && *dst != src {
			*conflict = true
			*issues = append(*issues, Issue{
				Kind:   "conflict",
				Path:   *dst,
				Detail: fmt.Sprintf("上下文 %s 冲突: %s vs %s", field, *dst, src),
			})
		}
	}
	fill(&out.Root, b.Root, "root")
	fill(&out.Target, b.Target, "target")
	fill(&out.Edition, b.Edition, "edition")
	fill(&out.Profile, b.Profile, "profile")
	fill(&out.Standard, b.Standard, "standard")
	fill(&out.Compiler, b.Compiler, "compiler")
	fill(&out.Environment, b.Environment, "environment")
	fill(&out.ModulePath, b.ModulePath, "modulePath")
	fill(&out.GoVersion, b.GoVersion, "goVersion")
	fill(&out.GOOS, b.GOOS, "goos")
	fill(&out.GOARCH, b.GOARCH, "goarch")
	fill(&out.GoWorkDigest, b.GoWorkDigest, "goWorkDigest")
	fill(&out.ReplaceDigest, b.ReplaceDigest, "replaceDigest")
	fill(&out.TSVersion, b.TSVersion, "tsVersion")
	fill(&out.NodeVersion, b.NodeVersion, "nodeVersion")
	fill(&out.VueTSCVersion, b.VueTSCVersion, "vueTscVersion")
	fill(&out.TSConfigDigest, b.TSConfigDigest, "tsconfigDigest")
	fill(&out.ConfigDigest, b.ConfigDigest, "configDigest")
	fill(&out.DefinesDigest, b.DefinesDigest, "definesDigest")
	fill(&out.IncludeDigest, b.IncludeDigest, "includeDigest")
	fill(&out.ArgumentsDigest, b.ArgumentsDigest, "argumentsDigest")
	fill(&out.SDKDigest, b.SDKDigest, "sdkDigest")
	out.CGO = a.CGO || b.CGO
	out.Features = append(append([]string{}, a.Features...), b.Features...)
	out.BuildTags = append(append([]string{}, a.BuildTags...), b.BuildTags...)
	if len(a.Ext) > 0 || len(b.Ext) > 0 {
		out.Ext = map[string]any{}
		for k, v := range a.Ext {
			out.Ext[k] = v
		}
		for k, v := range b.Ext {
			if old, ok := out.Ext[k]; ok && fmt.Sprint(old) != fmt.Sprint(v) {
				*conflict = true
				*issues = append(*issues, Issue{Kind: "conflict", Detail: "上下文字段冲突: " + k})
				continue
			}
			out.Ext[k] = v
		}
	}
	return out
}

func mergeCapabilities(a, b Capabilities) Capabilities {
	unprovided := func(v string) bool {
		return v == "" || NormalizeStatus(v) == string(StatusUnavailable)
	}
	combine := func(x, y string) string {
		if unprovided(x) {
			if unprovided(y) {
				return string(StatusUnavailable)
			}
			return y
		}
		if unprovided(y) {
			return x
		}
		return WeakestStatus(x, y)
	}
	return Capabilities{
		Syntax:             combine(a.Syntax, b.Syntax),
		NativeDiagnostics:  combine(a.NativeDiagnostics, b.NativeDiagnostics),
		TypeInformation:    combine(a.TypeInformation, b.TypeInformation),
		ResolvedSymbols:    combine(a.ResolvedSymbols, b.ResolvedSymbols),
		ResolvedCalls:      combine(a.ResolvedCalls, b.ResolvedCalls),
		CallGraph:          combine(a.CallGraph, b.CallGraph),
		ConstantEvaluation: combine(a.ConstantEvaluation, b.ConstantEvaluation),
		ArrayBoundKind:     combine(a.ArrayBoundKind, b.ArrayBoundKind),
		Dataflow:           combine(a.Dataflow, b.Dataflow),
	}
}

// MergeAll 依序合并多个事实集合。
func MergeAll(parts ...*Facts) (*Facts, []Issue) {
	var out *Facts
	var all []Issue
	for _, p := range parts {
		merged, issues := Merge(out, p)
		out = merged
		all = append(all, issues...)
	}
	if out != nil {
		out.Normalize()
	}
	return out, all
}

// CoverageComplete 判断覆盖范围内是否存在未分析文件。
func CoverageComplete(c Coverage) bool {
	return c.UnknownFiles == 0 && c.DiscoveredFiles == c.AnalyzedFiles+c.ExcludedFiles
}
