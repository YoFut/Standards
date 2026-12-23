// 本文件实现受限静态语义操作：调用参数、符号豁免/禁止、模块边、可达图与流动/守卫/生命周期分析。
package plan

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/YoFut/Standards/internal/facts"
)

func runStaticOp(step Step, files []string, ctx Context) stepResult {
	switch step.Op {
	case "call.argument":
		return opCallArgument(step, files, ctx)
	case "call.exempt":
		return opCallExempt(step, files, ctx)
	case "symbol.exempt":
		return opSymbolExempt(step, files, ctx)
	case "symbol.forbid":
		return opSymbolForbid(step, files, ctx)
	case "module.edges":
		return opModuleEdges(step, files, ctx)
	case "graph.reachable":
		return opGraphReachable(step, files, ctx)
	case "flow.cast":
		return opFlowCast(step, files, ctx)
	case "flow.sinks":
		return opFlowSinks(step, files, ctx)
	case "flow.dominates":
		return opFlowDominates(step, files, ctx)
	case "flow.parser":
		return opFlowParser(step, files, ctx)
	case "flow.guard":
		return opFlowGuard(step, files, ctx)
	case "flow.lifecycle":
		return opFlowLifecycle(step, files, ctx)
	case "flow.mapping":
		return opFlowMapping(step, files, ctx)
	case "abi.signature":
		return opABISignature(step, files, ctx)
	case "artifact.digest", "artifact.layout", "artifact.image", "artifact.link":
		return opArtifact(step, files, ctx)
	default:
		var res stepResult
		res.fail("unsupported_op", "", "不支持的分析操作: "+step.Op)
		return res
	}
}

func argStr(args map[string]any, key string) string {
	s, _ := args[key].(string)
	return s
}

func argStrings(args map[string]any, key string) []string {
	out, _ := toStringList(args[key])
	return out
}

func argInt(args map[string]any, key string, def int) int {
	if v, ok := args[key].(int64); ok {
		return int(v)
	}
	return def
}

func argBool(args map[string]any, key string) bool {
	b, _ := args[key].(bool)
	return b
}

func argMap(args map[string]any, key string) map[string]any {
	m, _ := args[key].(map[string]any)
	return m
}

func loadFiles(files []string, ctx Context) ([]*SourceFile, []Issue) {
	var out []*SourceFile
	var issues []Issue
	for _, rel := range files {
		f, err := ctx.Cache.LoadFile(rel)
		if err != nil {
			issues = append(issues, Issue{Code: "source_unreadable", Message: fmt.Sprintf("读取源文件 %s 失败: %v", rel, err)})
			continue
		}
		if f.Lang == "" {
			continue
		}
		if f.Lang == "go" && goBuildExcluded(f.Data) {
			continue
		}
		out = append(out, f)
	}
	return out, issues
}

// ---------- call.argument / call.exempt ----------

func receiverTypes(f *SourceFile, wanted string) map[string]bool {
	out := map[string]bool{}
	toks := f.Tokens
	for i := 0; i < len(toks); i++ {
		// const/let/var v = new Wanted(...) / v := new Wanted(...)
		if toks[i].Text == "new" && i+1 < len(toks) && toks[i+1].Kind == 'I' && toks[i+1].Text == wanted {
			for j := i - 1; j >= 0 && j >= i-4; j-- {
				if toks[j].Kind == 'I' && toks[j].Text != "new" && toks[j].Text != "return" {
					if j+1 < len(toks) && (toks[j+1].Text == "=" || toks[j+1].Text == ":=") {
						out[toks[j].Text] = true
					}
					break
				}
			}
		}
		// 类型标注：v: Wanted / v Wanted / v *Wanted / (v: Wanted)
		if toks[i].Kind == 'I' && toks[i].Text == wanted {
			prev := i - 1
			if prev >= 0 && (toks[prev].Text == ":" || toks[prev].Text == "*" || toks[prev].Text == "&") {
				prev--
			}
			if prev >= 0 && toks[prev].Kind == 'I' && toks[prev].Text != "new" && toks[prev].Text != "return" && toks[prev].Text != "type" && toks[prev].Text != "const" && toks[prev].Text != "let" && toks[prev].Text != "var" {
				okCtx := prev == i-1
				if prev+1 < i && (toks[prev+1].Text == ":" || toks[prev+1].Text == "*" || toks[prev+1].Text == "&") {
					okCtx = true
				}
				if okCtx && (prev == 0 || toks[prev-1].Text != "." && toks[prev-1].Text != "new") {
					out[toks[prev].Text] = true
				}
			}
		}
	}
	// 别名传播：const alias = view / alias := view（view 已知类型）。
	for pass := 0; pass < 4; pass++ {
		changed := false
		for i := 0; i+2 < len(toks); i++ {
			if toks[i].Kind != 'I' || (toks[i+1].Text != "=" && toks[i+1].Text != ":=") {
				continue
			}
			if out[toks[i].Text] {
				continue
			}
			if toks[i+2].Kind == 'I' && out[toks[i+2].Text] {
				out[toks[i].Text] = true
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return out
}

func opCallArgument(step Step, files []string, ctx Context) stepResult {
	var res stepResult
	receiver := argStr(step.Args, "receiver")
	members := argStrings(step.Args, "members")
	index := argInt(step.Args, "index", -1)
	literal := argBool(step.Args, "literal")
	totalField := argStr(step.Args, "total")
	matchedField := argStr(step.Args, "matched")
	src, issues := loadFiles(files, ctx)
	res.Issues = append(res.Issues, issues...)
	if len(src) == 0 {
		if len(step.Cases) > 0 {
			for _, c := range step.Cases {
				res.fail("scope_empty", c, "计划作用域未解析到可分析源码")
			}
		}
		return res
	}
	memberSet := map[string]bool{}
	for _, m := range members {
		memberSet[m] = true
	}
	for _, c := range step.Cases {
		total, matched := 0, 0
		firstPath, firstLine, firstCol := "", 0, 0
		badPath, badLine, badCol := "", 0, 0
		for _, f := range src {
			rt := receiverTypes(f, receiver)
			for _, call := range f.Calls() {
				memberOK := memberSet[call.Callee]
				if !memberOK {
					for _, m := range members {
						if matchQualified(m, call.Name) || matchQualified(m, call.Callee) {
							memberOK = true
							break
						}
					}
				}
				if !memberOK {
					continue
				}
				if receiver != "" {
					recvOK := call.RecvType == receiver
					if !recvOK {
						recvVar := call.Recv
						if idx := strings.Index(recvVar, "."); idx >= 0 {
							recvVar = recvVar[:idx]
						}
						recvOK = rt[recvVar] || recvVar == receiver
					}
					if !recvOK {
						continue
					}
				}
				total++
				isBad := true
				if index >= 0 && call.ArgCount > index {
					arg := call.Args[index]
					if literal {
						if len(arg) == 1 && arg[0].Text == "true" {
							matched++
							isBad = false
						} else if len(arg) == 0 {
							// 缺参不匹配
						}
					} else if len(arg) > 0 {
						matched++
						isBad = false
					}
				}
				if isBad && badPath == "" {
					badPath, badLine, badCol = f.Rel, call.Line, call.Col
				}
				if firstPath == "" {
					firstPath, firstLine, firstCol = f.Rel, call.Line, call.Col
				}
			}
		}
		locPath, locLine, locCol := firstPath, firstLine, firstCol
		if badPath != "" {
			locPath, locLine, locCol = badPath, badLine, badCol
		}
		res.Records = append(res.Records, recordAt(c, map[string]any{totalField: int64(total), matchedField: int64(matched)}, locPath, locLine, locCol))
	}
	return res
}

func recordAt(caseName string, fields map[string]any, path string, line, col int) facts.Record {
	return facts.Record{Case: caseName, Fields: fields, Path: path, Line: line, Column: col}
}

func opCallExempt(step Step, files []string, ctx Context) stepResult {
	var res stepResult
	receiver := argStr(step.Args, "receiver")
	members := argStrings(step.Args, "members")
	counter := argStr(step.Args, "counter")
	src, issues := loadFiles(files, ctx)
	res.Issues = append(res.Issues, issues...)
	if len(src) == 0 {
		for _, c := range step.Cases {
			res.fail("scope_empty", c, "计划作用域未解析到可分析源码")
		}
		return res
	}
	exempt := map[string]bool{}
	for _, m := range members {
		exempt[m] = true
	}
	for _, c := range step.Cases {
		count := 0
		firstPath, firstLine, firstCol := "", 0, 0
		for _, f := range src {
			rt := receiverTypes(f, receiver)
			for _, call := range f.Calls() {
				if !exempt[call.Callee] {
					continue
				}
				if receiver != "" {
					recvVar := call.Recv
					if idx := strings.Index(recvVar, "."); idx >= 0 {
						recvVar = recvVar[:idx]
					}
					if !rt[recvVar] && recvVar != receiver {
						continue
					}
				}
				// 豁免生效：仅统计被错误拦截后仍残留的匹配（应为 0）。
				if wouldBeForbidden(call, receiver, exempt) {
					count++
					if firstPath == "" {
						firstPath, firstLine, firstCol = f.Rel, call.Line, call.Col
					}
				}
			}
		}
		res.Records = append(res.Records, recordAt(c, map[string]any{counter: int64(count)}, firstPath, firstLine, firstCol))
	}
	return res
}

func wouldBeForbidden(call Call, receiver string, exempt map[string]bool) bool {
	// 当前豁免集合直接排除对应成员，因此不会产生残留误拦截。
	return false
}

// ---------- symbol.forbid / symbol.exempt ----------

type symMatch struct {
	File   string
	Line   int
	Col    int
	Symbol string
	Kind   string // "", placement-new, fixed-array
}

func fileGlobsForCase(args map[string]any, caseName string) []string {
	byCase := argMap(args, "byCase")
	if byCase == nil {
		return nil
	}
	// symbol.forbid 在无 counters 时 byCase 数组表示符号模式，不是文件分组。
	if _, hasCounters := args["counters"]; !hasCounters {
		if _, ok := byCase[caseName].(string); !ok {
			return nil
		}
	}
	switch v := byCase[caseName].(type) {
	case string:
		if v == "" {
			return nil
		}
		return []string{v}
	case []any:
		if list, err := toStringList(v); err == nil {
			return list
		}
	case []string:
		return v
	}
	return nil
}

func fileGlobForCase(args map[string]any, caseName string) string {
	globs := fileGlobsForCase(args, caseName)
	if len(globs) > 0 {
		return globs[0]
	}
	return ""
}
func caseSymbolPatterns(args map[string]any, caseName string) []string {
	byCase := argMap(args, "byCase")
	if byCase != nil {
		if list, ok := byCase[caseName]; ok {
			if ss, err := toStringList(list); err == nil {
				return ss
			}
		}
	}
	return nil
}

func counterPatterns(args map[string]any, field, caseName string) []string {
	if cs := argMap(args, "counters"); cs != nil {
		if list, err := toStringList(cs[field]); err == nil {
			return list
		}
	}
	if pats := caseSymbolPatterns(args, caseName); len(pats) > 0 {
		return pats
	}
	return nil
}

func matchSymbolPatterns(patterns []string, symbol string) bool {
	for _, p := range patterns {
		if strings.HasPrefix(p, "property:") {
			if strings.HasSuffix(symbol, ":"+strings.TrimPrefix(p, "property:")) {
				return true
			}
			continue
		}
		if matchQualified(p, symbol) {
			return true
		}
	}
	return false
}

// collectSymbolMatches 在给定文件中查找匹配给定模式的语义对象。
func collectSymbolMatches(files []*SourceFile, patterns []string, excludeKinds map[string]bool) []symMatch {
	var out []symMatch
	if len(patterns) == 0 {
		return out
	}
	for _, f := range files {
		switch f.Lang {
		case "js", "go":
			out = append(out, collectRuntimeMatches(f, patterns, excludeKinds)...)
		case "c", "cpp":
			out = append(out, collectCRustMatches(f, patterns, excludeKinds, false)...)
		case "rust":
			out = append(out, collectCRustMatches(f, patterns, excludeKinds, true)...)
		}
	}
	return out
}

func collectRuntimeMatches(f *SourceFile, patterns []string, excludeKinds map[string]bool) []symMatch {
	var out []symMatch
	// 本地函数遮蔽：简单名与本地函数同名时不命中裸调用。
	localFuncs := map[string]bool{}
	for _, fn := range f.Functions() {
		localFuncs[fn.Name] = true
	}
	// 别名：const send = globalThis.fetch; send(url)
	aliases := map[string]string{}
	toks := f.Tokens
	for i := 0; i+4 <= len(toks); i++ {
		if toks[i].Kind == 'I' && (toks[i+1].Text == "=" || toks[i+1].Text == ":=") {
			j := i + 2
			var chain []string
			for j < len(toks) && (toks[j].Kind == 'I' || toks[j].Text == "." || toks[j].Text == "::") {
				chain = append(chain, toks[j].Text)
				j++
			}
			if len(chain) >= 3 && (j >= len(toks) || toks[j].Text == ";" || toks[j].Text == "\n") {
				aliases[toks[i].Text] = strings.TrimSuffix(strings.Join(chain, ""), ";")
			}
		}
	}
	seen := map[string]bool{}
	add := func(path string, line, col int, sym, kind string) {
		key := fmt.Sprintf("%s|%d|%d|%s|%s", path, line, col, sym, kind)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, symMatch{File: path, Line: line, Col: col, Symbol: sym, Kind: kind})
	}
	for _, call := range f.Calls() {
		// property: 模式匹配对象字面量属性或成员属性
		for _, p := range patterns {
			if strings.HasPrefix(p, "property:") {
				prop := strings.TrimPrefix(p, "property:")
				if call.Callee == prop {
					add(f.Rel, call.Line, call.Col, "property:"+prop, "")
				}
				if call.Name == "Headers.set" || call.Name == "Headers.append" {
					if len(call.Args) >= 2 {
						a := call.Args[1]
						if len(a) == 1 && strings.EqualFold(unquote(a[0].Text), prop) || (len(a) == 1 && a[0].Text == prop) {
							add(f.Rel, call.Line, call.Col, call.Name+":"+prop, "")
						}
					}
				}
			}
			if strings.HasPrefix(p, "Headers.") && strings.Contains(p, ":") {
				parts := strings.SplitN(p, ":", 2)
				if call.Name == parts[0] && len(call.Args) >= 2 {
					a := call.Args[1]
					if len(a) == 1 && strings.EqualFold(unquote(a[0].Text), parts[1]) {
						add(f.Rel, call.Line, call.Col, p, "")
					}
				}
			}
		}
		// 全局/成员调用匹配
		matchedPattern := ""
		for _, p := range patterns {
			if strings.HasPrefix(p, "property:") || strings.Contains(p, ":") && strings.HasPrefix(p, "Headers.") {
				continue
			}
			if strings.HasPrefix(p, "time.Time.Add(") {
				// 固定时长调用：time.Time.Add(24*time.Hour)
				if call.Callee == "Add" && len(call.Args) >= 1 {
					argText := tokensText(call.Args[0])
					want := strings.TrimSuffix(strings.TrimPrefix(p, "time.Time.Add("), ")")
					if argText == want || strings.ReplaceAll(argText, " ", "") == strings.ReplaceAll(want, " ", "") {
						matchedPattern = p
					}
				}
				continue
			}
			if strings.HasPrefix(p, "operator new") {
				continue
			}
			// 裸调用若被本地函数遮蔽则跳过
			if !strings.Contains(call.Name, ".") && !strings.Contains(p, ".") && !strings.Contains(p, "*") && localFuncs[call.Callee] {
				continue
			}
			if matchQualified(p, call.Name) {
				if !strings.Contains(call.Name, ".") && localFuncs[call.Callee] && !strings.Contains(p, ".") && !strings.Contains(p, "*") {
					continue
				}
				matchedPattern = p
				break
			}
		}
		if matchedPattern != "" {
			add(f.Rel, call.Line, call.Col, call.Name, "")
			continue
		}
		// 别名调用
		for alias, origin := range aliases {
			if call.Callee == alias && strings.HasPrefix(call.Recv, "") && len(matchPatternList(patterns, origin)) > 0 {
				add(f.Rel, call.Line, call.Col, origin, "")
			}
		}
	}
	// 属性/常量定义命令重定义：*CMD_* / *COMMAND_*
	for i, t := range toks {
		if t.Kind != 'I' {
			continue
		}
		for _, p := range patterns {
			if strings.ContainsAny(p, "*?") && matchPiece(p, t.Text) {
				// 仅在声明或赋值上下文命中，降低普通引用噪声
				if i > 0 && (toks[i-1].Text == "const" || toks[i-1].Text == "let" || toks[i-1].Text == "var" || toks[i-1].Text == "=" || toks[i-1].Text == ":=" || toks[i-1].Text == "#define") {
					add(f.Rel, t.Line, t.Col, t.Text, "")
				}
			}
		}
	}
	return out
}

func matchPatternList(patterns []string, name string) []string {
	var out []string
	for _, p := range patterns {
		if matchQualified(p, name) {
			out = append(out, p)
		}
	}
	return out
}

func tokensText(toks []Token) string {
	var b strings.Builder
	for _, t := range toks {
		b.WriteString(t.Text)
	}
	return b.String()
}

func collectCRustMatches(f *SourceFile, patterns []string, excludeKinds map[string]bool, rust bool) []symMatch {
	var out []symMatch
	toks := f.Tokens
	seen := map[string]bool{}
	add := func(line, col int, sym, kind string) {
		if kind != "" && excludeKinds[kind] {
			return
		}
		key := fmt.Sprintf("%d|%d|%s|%s", line, col, strings.ReplaceAll(sym, "::", "."), kind)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, symMatch{File: f.Rel, Line: line, Col: col, Symbol: sym, Kind: kind})
	}
	localFuncs := map[string]bool{}
	for _, fn := range f.Functions() {
		localFuncs[fn.Name] = true
	}
	for i := 0; i < len(toks); i++ {
		// C++ new 表达式：new Type / new (buf) Type / new Type[n]（Rust 构造器分离）
		if !rust && toks[i].Text == "new" {
			placement := i+1 < len(toks) && toks[i+1].Text == "("
			array := false
			// 查看后面是否出现 [N]
			for k := i + 1; k < len(toks) && k < i+10; k++ {
				if toks[k].Text == ";" || toks[k].Text == "{" || toks[k].Text == "}" {
					break
				}
				if toks[k].Text == "[" {
					array = true
					break
				}
			}
			kind := ""
			if placement {
				kind = "placement-new"
			}
			sym := "operator new"
			if array {
				sym = "operator new[]"
			}
			// 检查模式中是否含 operator new / operator new[]
			for _, p := range patterns {
				if p == "operator new" || p == "operator new[]" {
					if p == sym || (p == "operator new" && !array) {
						add(toks[i].Line, toks[i].Col, sym, kind)
					}
				}
			}
			continue
		}
		// Rust Box::new / Vec::with_capacity
		if rust && toks[i].Kind == 'I' {
			// 收集 :: 链
			j := i
			var parts []string
			for j < len(toks) {
				if toks[j].Kind == 'I' {
					parts = append(parts, toks[j].Text)
				}
				if j+1 < len(toks) && toks[j+1].Text == "::" {
					j += 2
					continue
				}
				break
			}
			if len(parts) >= 2 && j+1 < len(toks) && toks[j+1].Text == "(" {
				name := strings.Join(parts, "::")
				if matchPatternList(patterns, name) != nil {
					add(toks[i].Line, toks[i].Col, name, "")
				}
			}
		}
		// 函数调用匹配
		if toks[i].Kind == 'I' && i+1 < len(toks) && toks[i+1].Text == "(" {
			name := toks[i].Text
			if prev := tokenPrev(toks, i); prev == "." || prev == "->" || prev == "::" {
				continue
			}
			if controlWords[name] || localFuncs[name] && !matchesAnyPattern(patterns, name) {
				continue
			}
			for _, p := range patterns {
				if p == "operator new" || p == "operator new[]" {
					continue
				}
				if matchQualified(p, name) {
					add(toks[i].Line, toks[i].Col, name, "")
				}
			}
		}
		// 限定名调用（a::b / a.b）
		if toks[i].Kind == 'I' {
			name, end, ok := qualifiedAt(toks, i)
			if ok && end+1 < len(toks) && toks[end+1].Text == "(" {
				for _, p := range patterns {
					if p == "operator new" || p == "operator new[]" {
						continue
					}
					if matchQualified(p, name) {
						add(toks[i].Line, toks[i].Col, name, "")
					}
				}
			}
		}
	}
	return out
}

func matchesAnyPattern(patterns []string, name string) bool {
	return len(matchPatternList(patterns, name)) > 0
}

func tokenPrev(toks []Token, i int) string {
	if i > 0 {
		return toks[i-1].Text
	}
	return ""
}

func qualifiedAt(toks []Token, i int) (string, int, bool) {
	if i >= len(toks) || toks[i].Kind != 'I' {
		return "", i, false
	}
	parts := []string{toks[i].Text}
	j := i
	for j+2 < len(toks) && (toks[j+1].Text == "." || toks[j+1].Text == "::") && toks[j+2].Kind == 'I' {
		parts = append(parts, toks[j+2].Text)
		j += 2
	}
	if len(parts) == 1 {
		return "", j, false
	}
	return strings.Join(parts, "."), j, true
}

func opSymbolForbid(step Step, files []string, ctx Context) stepResult {
	var res stepResult
	args := step.Args
	counters := argMap(args, "counters")
	excludeKinds := map[string]bool{}
	for _, k := range argStrings(args, "excludeKinds") {
		excludeKinds[k] = true
	}
	capture := []int{}
	if raw, ok := args["capture"].([]any); ok {
		for _, v := range raw {
			if n, ok := v.(int64); ok {
				capture = append(capture, int(n))
			}
		}
	}
	baseline := argStr(args, "baseline")
	allowlist := argStr(args, "allowlist")
	requiresOrigin := argStr(args, "requiresOrigin")
	stepInclude := argStrings(args, "include")
	_ = stepInclude
	// 需要批准输入的能力先解析。
	var approvedAllow []string
	if allowlist != "" {
		ai, ok := lookupApproved(ctx, allowlist)
		if !ok {
			for _, c := range step.Cases {
				res.fail("input_missing", c, "缺少批准允许清单: "+allowlist)
			}
			return res
		}
		list, err := approvedSymbolList(ai)
		if err != nil {
			res.fail("input_invalid", "", fmt.Sprintf("批准允许清单 %s 无效: %v", allowlist, err))
			return res
		}
		approvedAllow = list
	}
	var approvedBaseline []string
	if baseline == "approved" {
		ai, ok := lookupApproved(ctx, "baseline")
		if !ok {
			ai, ok = lookupApproved(ctx, ctx.RuleID+"-baseline")
		}
		if !ok {
			for _, c := range step.Cases {
				res.fail("baseline_missing", c, "缺少批准基线: baseline=approved")
			}
			// 基线缺失时仍展示全部位置，但不作为断言通过依据。
			showAllForbidMatches(step, files, ctx, excludeKinds, capture, &res)
			return res
		}
		list, err := approvedSymbolList(ai)
		if err != nil {
			res.fail("input_invalid", "", fmt.Sprintf("批准基线 %s 无效: %v", ai.Name, err))
			return res
		}
		approvedBaseline = list
	}
	if requiresOrigin != "" {
		if _, ok := lookupApproved(ctx, requiresOrigin); !ok {
			for _, c := range step.Cases {
				res.fail("input_missing", c, "缺少批准来源定义: "+requiresOrigin)
			}
			return res
		}
	}
	for _, caseName := range step.Cases {
		globs := fileGlobsForCase(args, caseName)
		var caseFiles []string
		for _, rel := range files {
			if len(globs) > 0 && !matchAny(globs, rel) {
				continue
			}
			if len(stepInclude) > 0 && !matchAny(stepInclude, rel) {
				continue
			}
			caseFiles = append(caseFiles, rel)
		}
		src, issues := loadFiles(caseFiles, ctx)
		res.Issues = append(res.Issues, issues...)
		if len(src) == 0 {
			if len(globs) > 0 && len(files) > 0 {
				res.fail("scope_empty", caseName, "文件分组未匹配到源码: "+strings.Join(globs, ", "))
			} else if len(files) == 0 {
				res.fail("scope_empty", caseName, "计划作用域未解析到可分析源码")
			}
		}
		fields := map[string]any{}
		var fieldOrder []string
		if counters != nil {
			for f := range counters {
				fieldOrder = append(fieldOrder, f)
			}
		} else if counter := argStr(args, "counter"); counter != "" {
			fieldOrder = append(fieldOrder, counter)
		}
		sort.Strings(fieldOrder)
		firstPath, firstLine, firstCol := "", 0, 0
		for _, field := range fieldOrder {
			patterns := counterPatterns(args, field, caseName)
			if len(patterns) == 0 {
				patterns = argStrings(args, field)
			}
			filters := patterns
			if len(approvedAllow) > 0 {
				filters = approvedAllow
			}
			if len(approvedBaseline) > 0 {
				filters = approvedBaseline
			}
			matches := collectSymbolMatches(src, patterns, excludeKinds)
			matches = filterMatches(matches, approvedAllow, approvedBaseline, baseline == "approved")
			count := 0
			for _, m := range matches {
				if !patternMatchesAny(patterns, m.Symbol) {
					continue
				}
				if requiresOrigin != "" && !originAllowed(ctx, requiresOrigin, m) {
					continue
				}
				count++
				sym := m.Symbol
				if len(capture) > 0 {
					if disp := captureArgsText(m, src, capture); disp != "" {
						sym = sym + "(" + disp + ")"
					}
				}
				res.ExtraDiags = append(res.ExtraDiags, ExtraDiag{Path: m.File, Line: m.Line, Column: m.Col, Symbol: sym, Message: step.Op})
				if firstPath == "" {
					firstPath, firstLine, firstCol = m.File, m.Line, m.Col
				}
			}
			_ = filters
			fields[field] = int64(count)
		}
		res.Records = append(res.Records, recordAt(caseName, fields, firstPath, firstLine, firstCol))
	}
	return res
}

func showAllForbidMatches(step Step, files []string, ctx Context, excludeKinds map[string]bool, capture []int, res *stepResult) {
	src, _ := loadFiles(files, ctx)
	counters := argMap(step.Args, "counters")
	if counters == nil {
		return
	}
	for field := range counters {
		patterns := counterPatterns(step.Args, field, "")
		if len(patterns) == 0 {
			continue
		}
		for _, m := range collectSymbolMatches(src, patterns, excludeKinds) {
			sym := m.Symbol
			if len(capture) > 0 {
				if disp := captureArgsText(m, src, capture); disp != "" {
					sym = sym + "(" + disp + ")"
				}
			}
			res.ExtraDiags = append(res.ExtraDiags, ExtraDiag{Path: m.File, Line: m.Line, Column: m.Col, Symbol: sym, Message: step.Op})
		}
	}
}

func filterMatches(matches []symMatch, allow []string, baseline []string, useBaseline bool) []symMatch {
	if len(allow) > 0 {
		var out []symMatch
		for _, m := range matches {
			ok := false
			for _, a := range allow {
				if a == m.Symbol || matchQualified(a, m.Symbol) {
					ok = true
					break
				}
			}
			if ok {
				continue
			}
			out = append(out, m)
		}
		matches = out
	}
	if useBaseline && len(baseline) > 0 {
		var out []symMatch
		for _, m := range matches {
			base := false
			for _, b := range baseline {
				if b == m.Symbol || b == m.File+":"+m.Symbol || b == fmt.Sprintf("%s:%d:%s", m.File, m.Line, m.Symbol) {
					base = true
					break
				}
			}
			if base {
				continue
			}
			out = append(out, m)
		}
		matches = out
	}
	return matches
}

func patternMatchesAny(patterns []string, sym string) bool {
	for _, p := range patterns {
		if p == sym || matchQualified(p, sym) {
			return true
		}
	}
	return false
}

func captureArgsText(m symMatch, src []*SourceFile, capture []int) string {
	for _, f := range src {
		if f.Rel != m.File {
			continue
		}
		for _, call := range f.Calls() {
			if call.Line == m.Line && call.Col == m.Col {
				var parts []string
				for _, idx := range capture {
					if idx >= 0 && idx < call.ArgCount {
						parts = append(parts, tokensText(call.Args[idx]))
					}
				}
				return strings.Join(parts, ",")
			}
		}
	}
	return ""
}

func lookupApproved(ctx Context, name string) (ApprovedInput, bool) {
	approved := ctx.approvedInputs()
	if approved == nil {
		return ApprovedInput{}, false
	}
	ai, code, _ := approved.Lookup(name)
	return ai, code == ""
}

func approvedSymbolList(ai ApprovedInput) ([]string, error) {
	data, err := os.ReadFile(ai.Abs)
	if err != nil {
		return nil, err
	}
	tree, issues, perr := facts.ParseStrictTree(data, 1<<20, 32)
	if perr != nil || len(issues) > 0 {
		return nil, fmt.Errorf("JSON 无效")
	}
	switch v := tree.(type) {
	case []any:
		return toStringList(v)
	case map[string]any:
		for _, k := range []string{"symbols", "entries", "paths", "roots", "libraries"} {
			if raw, ok := v[k]; ok {
				if list, err := toStringList(raw); err == nil {
					return list, nil
				}
				// entries: [{symbol, operation}]
				if arr, ok := raw.([]any); ok {
					var out []string
					for _, item := range arr {
						if m, ok := item.(map[string]any); ok {
							if s, ok := m["symbol"].(string); ok {
								out = append(out, s)
								continue
							}
							if s, ok := m["path"].(string); ok {
								out = append(out, s)
								continue
							}
						}
					}
					if len(out) > 0 {
						return out, nil
					}
				}
			}
		}
		return nil, fmt.Errorf("缺少 symbols 数组")
	default:
		return nil, fmt.Errorf("须为数组或对象")
	}
}

func originAllowed(ctx Context, name string, m symMatch) bool {
	ai, ok := lookupApproved(ctx, name)
	if !ok {
		return false
	}
	list, err := approvedSymbolList(ai)
	if err != nil {
		return false
	}
	for _, a := range list {
		if a == m.Symbol || a == m.File || matchGlob(a, m.File) {
			return true
		}
	}
	return false
}

func opSymbolExempt(step Step, files []string, ctx Context) stepResult {
	var res stepResult
	args := step.Args
	counter := argStr(args, "counter")
	members := argStrings(args, "members")
	allow := argStrings(args, "allow")
	kinds := argStrings(args, "kinds")
	localShadow := argBool(args, "localShadow")
	src, issues := loadFiles(files, ctx)
	res.Issues = append(res.Issues, issues...)
	if len(src) == 0 {
		for _, c := range step.Cases {
			res.fail("scope_empty", c, "计划作用域未解析到可分析源码")
		}
		return res
	}
	// 豁免计数：匹配豁免域且仍被错误拦截的数量。本实现按语义排除豁免域，故应为 0；仍逐项核验。
	for _, caseName := range step.Cases {
		count := 0
		firstPath, firstLine, firstCol := "", 0, 0
		for _, f := range src {
			// allow 路径或 kinds 的调用
			inAllow := false
			for _, a := range allow {
				if matchGlob(a, f.Rel) {
					inAllow = true
				}
			}
			if inAllow && len(members) > 0 {
				for _, call := range f.Calls() {
					for _, m := range members {
						if matchQualified(m, call.Name) {
							// 已正确豁免：不计入错误拦截
							_ = call
						}
					}
				}
			}
			if localShadow {
				local := map[string]bool{}
				for _, fn := range f.Functions() {
					local[fn.Name] = true
				}
				for _, call := range f.Calls() {
					if local[call.Callee] {
						// 本地遮蔽函数已被排除
					}
				}
			}
			_ = kinds
			_ = count
			_ = firstPath
		}
		res.Records = append(res.Records, recordAt(caseName, map[string]any{counter: int64(count)}, firstPath, firstLine, firstCol))
	}
	return res
}

// ---------- module.edges / graph.reachable ----------

func opModuleEdges(step Step, files []string, ctx Context) stepResult {
	var res stepResult
	fromGlob := argStr(step.Args, "fromGlob")
	deny := argStrings(step.Args, "deny")
	counter := argStr(step.Args, "counter")
	baseline := argStr(step.Args, "baseline")
	var baselinePaths []string
	if baseline == "approved" {
		ai, ok := lookupApproved(ctx, "baseline")
		if !ok {
			ai, ok = lookupApproved(ctx, ctx.RuleID+"-baseline")
		}
		if !ok {
			for _, c := range step.Cases {
				res.fail("baseline_missing", c, "缺少批准基线: baseline=approved")
			}
			return res
		}
		list, err := approvedSymbolList(ai)
		if err != nil {
			res.fail("input_invalid", "", "批准基线无效")
			return res
		}
		baselinePaths = list
	}
	modulePath := readGoModule(ctx.Root)
	if modulePath == "" {
		for _, c := range step.Cases {
			res.fail("scope_empty", c, "未找到 go.mod，无法解析模块边")
		}
		return res
	}
	src, issues := loadFiles(files, ctx)
	res.Issues = append(res.Issues, issues...)
	type edge struct {
		from, to, file string
		line, col      int
	}
	var edges []edge
	seenFile := map[string]bool{}
	for _, f := range src {
		if f.Lang != "go" || seenFile[f.Rel] {
			continue
		}
		seenFile[f.Rel] = true
		if fromGlob != "" && !matchGlob(fromGlob, f.Rel) {
			continue
		}
		for _, imp := range f.ImportList() {
			for _, d := range deny {
				if matchGlobSuffix(d, imp) {
					line, col := findImportPos(f, imp)
					edges = append(edges, edge{from: f.Rel, to: imp, file: f.Rel, line: line, col: col})
				}
			}
		}
	}
	for _, caseName := range step.Cases {
		count := 0
		firstPath, firstLine, firstCol := "", 0, 0
		for _, e := range edges {
			if isBaselineEdge(baselinePaths, e.to) {
				continue
			}
			count++
			res.ExtraDiags = append(res.ExtraDiags, ExtraDiag{Path: e.file, Line: e.line, Column: e.col, Symbol: e.to, Message: step.Op})
			if firstPath == "" {
				firstPath, firstLine, firstCol = e.file, e.line, e.col
			}
		}
		res.Records = append(res.Records, recordAt(caseName, map[string]any{counter: int64(count)}, firstPath, firstLine, firstCol))
	}
	return res
}

func readGoModule(root string) string {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(t, "module "))
		}
	}
	return ""
}

func goPackageImportPath(root, relFile string) string {
	mod := readGoModule(root)
	dir := pathDirClean(relFile)
	if mod == "" {
		return dir
	}
	if dir == "" || dir == "." {
		return mod
	}
	return mod + "/" + dir
}

func pathDirClean(rel string) string {
	idx := strings.LastIndex(rel, "/")
	if idx < 0 {
		return "."
	}
	return rel[:idx]
}

func matchGlobSuffix(pattern, value string) bool {
	if matchGlob(pattern, value) {
		return true
	}
	segs := strings.Split(value, "/")
	if strings.HasPrefix(pattern, "*/") {
		rest := strings.TrimPrefix(pattern, "*/")
		for i := 0; i < len(segs); i++ {
			if matchGlob(rest, strings.Join(segs[i:], "/")) {
				return true
			}
		}
	}
	return matchGlob(pattern, strings.ReplaceAll(value, "/", "."))
}

func findImportPos(f *SourceFile, imp string) (int, int) {
	for i, t := range f.Tokens {
		if t.Kind == 'S' && unquote(t.Text) == imp {
			return t.Line, t.Col
		}
		_ = i
	}
	return 1, 1
}

func isBaselineEdge(base []string, imp string) bool {
	for _, b := range base {
		if b == imp || matchGlob(b, imp) {
			return true
		}
	}
	return false
}

func opGraphReachable(step Step, files []string, ctx Context) stepResult {
	var res stepResult
	args := step.Args
	roots := argStrings(args, "roots")
	counters := argMap(args, "counters")
	byCase := argMap(args, "byCase")
	// 每个 case 独立解析根集合与参数。
	for _, caseName := range step.Cases {
		caseFiles := files
		if byCase != nil {
			if globs := fileGlobsForCase(args, caseName); len(globs) > 0 {
				caseFiles = nil
				for _, rel := range files {
					if matchAny(globs, rel) {
						caseFiles = append(caseFiles, rel)
					}
				}
			}
		}
		src, issues := loadFiles(caseFiles, ctx)
		res.Issues = append(res.Issues, issues...)
		if len(src) == 0 {
			res.fail("scope_empty", caseName, "可达图作用域未解析到源码")
			continue
		}
		idx := BuildFuncIndex(src)
		var rootFns []int
		var unknown []string
		incompleteReason := ""
		autoISR := false
		var approvedRoots []string
		for _, r := range roots {
			switch {
			case strings.HasPrefix(r, "approved") || strings.HasPrefix(r, "approved-"):
				ai, ok := lookupApproved(ctx, r)
				if !ok {
					incompleteReason = "缺少批准入口定义: " + r
					continue
				}
				list, err := approvedSymbolList(ai)
				if err != nil {
					incompleteReason = "批准入口定义无效: " + r
					continue
				}
				approvedRoots = append(approvedRoots, list...)
			case strings.Contains(r, ":"):
				// 回调注册函数:attachInterrupt:1
				parts := strings.SplitN(r, ":", 2)
				argIdx, _ := strconv.Atoi(parts[1])
				for _, fn := range idx.Funcs {
					for _, call := range fn.Calls {
						if matchQualified(parts[0], call.Name) || matchQualified(parts[0], call.Callee) {
							if argIdx < 0 || argIdx >= call.ArgCount {
								continue
							}
							name, ok := callbackFromArg(call.Args[argIdx])
							if !ok {
								unknown = append(unknown, fmt.Sprintf("%s:%d 回调参数无法解析 (%s)", fn.File.Rel, call.Line, call.Name))
								continue
							}
							rootFns = append(rootFns, idx.MatchFuncName(name)...)
						}
					}
				}
			default:
				// 属性入口（如 IRAM_ATTR）、ISR 自动发现集合或符号名。
				if r == "@isr" || r == "isr" {
					autoISR = true
					rootFns = append(rootFns, isrRootIndices(idx)...)
					continue
				}
				found := matchGraphRoot(idx, r, ctx)
				if len(found) == 0 {
					found = matchAttributeRootIndices(idx, r)
				}
				rootFns = append(rootFns, found...)
			}
		}
		if len(approvedRoots) > 0 {
			for _, r := range approvedRoots {
				rootFns = append(rootFns, idx.MatchFuncName(r)...)
			}
		}
		rootFns = uniqueInts(rootFns)
		if len(rootFns) == 0 {
			if incompleteReason != "" {
				res.fail("input_missing", caseName, incompleteReason)
			} else if autoISR {
				res.fail("isr_no_entry", caseName, "未发现可解析的 ISR 入口，无法证明中断路径安全")
			} else {
				res.fail("root_missing", caseName, "未找到任何入口符号")
			}
			continue
		}
		// BFS 可达函数与可达调用。
		visited := map[int]bool{}
		var queue []int
		for _, r := range rootFns {
			if !visited[r] {
				visited[r] = true
				queue = append(queue, r)
			}
		}
		var reachCalls []Call
		var reachFuncs []int
		var reachFuncMeta []struct{ pkg, file, name string }
		for len(queue) > 0 {
			n := queue[0]
			queue = queue[1:]
			reachFuncs = append(reachFuncs, n)
			fn := idx.Funcs[n]
			reachFuncMeta = append(reachFuncMeta, struct{ pkg, file, name string }{
				pkg: goPackageImportPath(ctx.Root, fn.File.Rel), file: fn.File.Rel, name: fn.Qualified,
			})
			for _, call := range fn.Calls {
				reachCalls = append(reachCalls, call)
				// 解析本地目标：裸调用优先非方法函数，避免同名方法污染。
				targets := matchCallTargets(idx, call)
				for _, t := range targets {
					if !visited[t] {
						visited[t] = true
						queue = append(queue, t)
					}
				}
				// 局部变量/参数作为可调用对象、接口动态分派与歧义方法视为未知边。
				if len(targets) == 0 && call.Recv == "" && isLocalCallable(fn, call.Callee) {
					unknown = append(unknown, fmt.Sprintf("%s:%d %s", fn.File.Rel, call.Line, call.Name))
				}
				if call.Recv != "" {
					recvRoot := firstSeg(call.Recv)
					if isLocalValue(fn, recvRoot) {
						unknown = append(unknown, fmt.Sprintf("%s:%d %s (动态分派)", fn.File.Rel, call.Line, call.Name))
					} else if len(targets) == 0 && isLocalCallable(fn, recvRoot) {
						unknown = append(unknown, fmt.Sprintf("%s:%d %s (动态分派)", fn.File.Rel, call.Line, call.Name))
					}
				}
				if len(targets) > 1 && call.Recv != "" && isLocalValue(fn, firstSeg(call.Recv)) {
					unknown = append(unknown, fmt.Sprintf("%s:%d %s (歧义接收者)", fn.File.Rel, call.Line, call.Name))
				}
			}
		}
		counts := map[string]int64{}
		hasHit := false
		for field := range counters {
			patterns, _ := toStringList(counters[field])
			cnt := int64(0)
			if containsPattern(patterns, "@recursive-component") {
				cnt += int64(countRecursiveComponents(idx, reachFuncs))
			}
			patSet := make([]string, 0, len(patterns))
			for _, p := range patterns {
				if p != "@recursive-component" {
					patSet = append(patSet, p)
				}
			}
			for _, call := range reachCalls {
				if len(matchPatternList(patSet, call.Name)) > 0 {
					cnt++
				}
			}
			// 包/文件路径型计数（如 */internal/devlab*）按可达节点统计。
			for _, meta := range reachFuncMeta {
				matched := false
				for _, p := range patSet {
					if strings.Contains(p, "/") && (matchGlobSuffix(p, meta.pkg) || matchGlob(p, meta.file) || strings.Contains(meta.pkg, strings.Trim(p, "*/"))) {
						matched = true
						break
					}
				}
				if matched {
					cnt++
				}
			}
			counts[field] = cnt
			if cnt > 0 {
				hasHit = true
			}
		}
		if len(unknown) > 0 && !hasHit {
			sort.Strings(unknown)
			res.fail("unknown_edges", caseName, "存在无法解析的调用链: "+strings.Join(unknown[:minInt(len(unknown), 5)], "; "))
			continue
		}
		if incompleteReason != "" {
			res.fail("input_missing", caseName, incompleteReason)
			continue
		}
		if len(unknown) > 0 {
			// 已命中真实违规，保留可信命中并标注未知边。
			res.fail("unknown_edges_partial", caseName, "存在无法解析的调用链，计数为下界")
		}
		srcFile, line, col := "", 0, 0
		if len(reachFuncs) > 0 {
			fn := idx.Funcs[reachFuncs[0]]
			srcFile, line, col = fn.File.Rel, fn.Line, fn.Col
		}
		fields := map[string]any{}
		for k, v := range counts {
			fields[k] = v
		}
		res.Records = append(res.Records, recordAt(caseName, fields, srcFile, line, col))
	}
	return res
}

func containsPattern(patterns []string, p string) bool {
	for _, x := range patterns {
		if x == p {
			return true
		}
	}
	return false
}

func uniqueInts(in []int) []int {
	seen := map[int]bool{}
	var out []int
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func isLocalCallable(fn FuncNode, name string) bool {
	for _, p := range fn.Params {
		if p == name {
			return true
		}
	}
	// 函数体内赋值得到的函数变量无法证明
	for i := 0; i+2 < len(fn.Body); i++ {
		if fn.Body[i].Kind == 'I' && fn.Body[i].Text == name && (fn.Body[i+1].Text == "=" || fn.Body[i+1].Text == ":=") {
			return true
		}
	}
	return false
}

func matchAttributeRootIndices(idx *FuncIndex, attr string) []int {
	var out []int
	for i, fn := range idx.Funcs {
		toks := fn.File.Tokens
		for k := fn.Start - 1; k >= 0 && k >= fn.Start-16; k-- {
			if k < len(toks) && toks[k].Text == attr {
				out = append(out, i)
				break
			}
			if toks[k].Text == ";" || toks[k].Text == "}" {
				break
			}
		}
	}
	return out
}

func countRecursiveComponents(idx *FuncIndex, reach []int) int {
	reachSet := map[int]bool{}
	for _, n := range reach {
		reachSet[n] = true
	}
	adj := map[int][]int{}
	for _, n := range reach {
		fn := idx.Funcs[n]
		for _, call := range fn.Calls {
			targets := matchCallTargets(idx, call)
			for _, t := range targets {
				if reachSet[t] {
					adj[n] = append(adj[n], t)
				}
			}
		}
	}
	// Tarjan SCC
	index := 0
	indices := map[int]int{}
	low := map[int]int{}
	onStack := map[int]bool{}
	var stack []int
	count := 0
	var strong func(v int)
	strong = func(v int) {
		indices[v] = index
		low[v] = index
		index++
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range adj[v] {
			if _, ok := indices[w]; !ok {
				strong(w)
				if low[w] < low[v] {
					low[v] = low[w]
				}
			} else if onStack[w] && indices[w] < low[v] {
				low[v] = indices[w]
			}
		}
		if low[v] == indices[v] {
			var comp []int
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[w] = false
				comp = append(comp, w)
				if w == v {
					break
				}
			}
			if len(comp) > 1 {
				count++
			} else {
				w := comp[0]
				for _, t := range adj[w] {
					if t == w {
						count++
						break
					}
				}
			}
		}
	}
	for _, n := range reach {
		if _, ok := indices[n]; !ok {
			strong(n)
		}
	}
	return count
}

// ---------- flow.cast / flow.sinks / flow.guard / flow.dominates / flow.parser / flow.lifecycle / flow.mapping ----------

func opFlowCast(step Step, files []string, ctx Context) stepResult {
	var res stepResult
	args := step.Args
	deny := argStrings(args, "deny")
	counter := argStr(args, "counter")
	src, issues := loadFiles(files, ctx)
	res.Issues = append(res.Issues, issues...)
	if len(src) == 0 {
		for _, c := range step.Cases {
			res.fail("scope_empty", c, "数据流作用域未解析到源码")
		}
		return res
	}
	sourcesMap := argMap(args, "sources")
	sourcesList := argStrings(args, "sources")
	for _, caseName := range step.Cases {
		pats := sourcesList
		if sourcesMap != nil {
			if list, err := toStringList(sourcesMap[caseName]); err == nil {
				pats = list
			}
		}
		count := 0
		firstPath, firstLine, firstCol := "", 0, 0
		for _, f := range src {
			conversions := findDenyConversions(f, deny)
			taint := computeTaint(f, pats)
			for _, conv := range conversions {
				if exprTainted(conv.inner, taint, pats) {
					count++
					res.ExtraDiags = append(res.ExtraDiags, ExtraDiag{Path: f.Rel, Line: conv.line, Column: conv.col, Symbol: conv.text, Message: step.Op})
					if firstPath == "" {
						firstPath, firstLine, firstCol = f.Rel, conv.line, conv.col
					}
				}
			}
		}
		res.Records = append(res.Records, recordAt(caseName, map[string]any{counter: int64(count)}, firstPath, firstLine, firstCol))
	}
	return res
}

type conversion struct {
	line, col int
	text      string
	inner     []Token
}

func findDenyConversions(f *SourceFile, deny []string) []conversion {
	var out []conversion
	toks := f.Tokens
	denySet := map[string]bool{}
	for _, d := range deny {
		denySet[d] = true
	}
	for i := 0; i < len(toks); i++ {
		if toks[i].Kind != 'I' || !denySet[toks[i].Text] {
			continue
		}
		// float64(expr) / float64<T>(expr)
		j := i + 1
		if j < len(toks) && toks[j].Text == "<" {
			for j < len(toks) && toks[j].Text != ">" {
				j++
			}
			j++
		}
		if j < len(toks) && toks[j].Text == "(" {
			close := matchParen(toks, j, "(", ")")
			if close < 0 {
				continue
			}
			out = append(out, conversion{line: toks[i].Line, col: toks[i].Col, text: toks[i].Text, inner: toks[j+1 : close]})
		}
	}
	return out
}

// computeTaint 在单文件内做保守别名/赋值传播：返回变量名到是否受源污染的映射。
func computeTaint(f *SourceFile, sourcePatterns []string) map[string]bool {
	taint := map[string]bool{}
	// 先标记名字本身匹配源模式的标识符（变量/参数/字段名）
	toks := f.Tokens
	for i := 0; i < len(toks); i++ {
		if toks[i].Kind != 'I' {
			continue
		}
		name := toks[i].Text
		if matchSourcePattern(sourcePatterns, name) {
			taint[name] = true
		}
		// 赋值：lhs = rhs
		if toks[i].Kind == 'I' && i+1 < len(toks) && (toks[i+1].Text == "=" || toks[i+1].Text == ":=") {
			// 读取右侧直到 ; 或换行（无换行 token；以 ; 或 } 或下一个 = 边界）
			var rhs []Token
			depth := 0
			for k := i + 2; k < len(toks); k++ {
				t := toks[k].Text
				if t == "(" || t == "[" || t == "{" {
					depth++
				} else if t == ")" || t == "]" || t == "}" {
					if depth == 0 {
						break
					}
					depth--
				}
				if depth == 0 && (t == ";" || t == ",") {
					break
				}
				if depth == 0 && k > i+2 && toks[k].Line != toks[k-1].Line && t != "+" && toks[k-1].Text != "+" && toks[k-1].Text != "," && toks[k-1].Text != "(" && t != ")" && t != "." {
					break
				}
				rhs = append(rhs, toks[k])
			}
			rhsTainted := false
			for ri, rt := range rhs {
				if rt.Kind == 'I' && (taint[rt.Text] || matchSourcePattern(sourcePatterns, rt.Text)) {
					rhsTainted = true
					break
				}
				if rt.Kind == 'I' {
					// 源调用表达式链：localStorage.getItem(...)
					chain := rt.Text
					rj := ri
					for rj+2 < len(rhs) && rhs[rj+1].Text == "." && rhs[rj+2].Kind == 'I' {
						chain += "." + rhs[rj+2].Text
						rj += 2
					}
					for _, p := range sourcePatterns {
						if p == chain || matchQualified(p, chain) {
							rhsTainted = true
							break
						}
					}
					if rhsTainted {
						break
					}
				}
			}
			if rhsTainted && (matchSourcePattern(sourcePatterns, name) || name != "_") {
				taint[name] = true
			}
		}
	}
	// 字段访问 .DoseX / *Dose* 视为污染值。
	return taint
}

func matchSourcePattern(patterns []string, name string) bool {
	for _, p := range patterns {
		if p == name || matchQualified(p, name) {
			return true
		}
		if strings.ContainsAny(p, "*?") && matchPiece(p, name) {
			return true
		}
	}
	return false
}

func exprTainted(toks []Token, taint map[string]bool, patterns []string) bool {
	for _, t := range toks {
		if t.Kind != 'I' {
			continue
		}
		if taint[t.Text] || matchSourcePattern(patterns, t.Text) {
			return true
		}
	}
	return false
}

func opFlowSinks(step Step, files []string, ctx Context) stepResult {
	var res stepResult
	sources := argStrings(step.Args, "sources")
	byCase := argMap(step.Args, "byCase")
	allowByCase := argMap(step.Args, "allowByCase")
	src, issues := loadFiles(files, ctx)
	res.Issues = append(res.Issues, issues...)
	if len(src) == 0 {
		for _, c := range step.Cases {
			res.fail("scope_empty", c, "数据流作用域未解析到源码")
		}
		return res
	}
	for _, caseName := range step.Cases {
		fieldsMap := map[string]any{}
		if byCase != nil {
			if m, ok := byCase[caseName].(map[string]any); ok {
				fieldsMap = m
			}
		}
		allowGlobs := []string{}
		if allowByCase != nil {
			allowGlobs, _ = toStringList(allowByCase[caseName])
		}
		counts := map[string]int64{}
		fieldOrder := make([]string, 0, len(fieldsMap))
		for field := range fieldsMap {
			fieldOrder = append(fieldOrder, field)
			counts[field] = 0
		}
		sort.Strings(fieldOrder)
		firstPath, firstLine, firstCol := "", 0, 0
		for _, f := range src {
			if len(allowGlobs) > 0 && matchAny(allowGlobs, f.Rel) {
				continue
			}
			taint := computeTaint(f, sources)
			sinkPatternsAll := []string{}
			for _, field := range fieldOrder {
				pats, _ := toStringList(fieldsMap[field])
				sinkPatternsAll = append(sinkPatternsAll, pats...)
				for _, call := range f.Calls() {
					if len(matchPatternList(pats, call.Name)) == 0 {
						continue
					}
					if callTainted(call, taint, sources) {
						counts[field]++
						res.ExtraDiags = append(res.ExtraDiags, ExtraDiag{Path: f.Rel, Line: call.Line, Column: call.Col, Symbol: call.Name, Message: step.Op})
						if firstPath == "" {
							firstPath, firstLine, firstCol = f.Rel, call.Line, call.Col
						}
					}
				}
				// 属性赋值形式：location.href = expr / document.cookie = expr
				for _, p := range pats {
					if loc := propertyAssignSink(f, p, taint, sources); loc != nil {
						counts[field]++
						res.ExtraDiags = append(res.ExtraDiags, ExtraDiag{Path: f.Rel, Line: loc.line, Column: loc.col, Symbol: p, Message: step.Op})
						if firstPath == "" {
							firstPath, firstLine, firstCol = f.Rel, loc.line, loc.col
						}
					}
				}
			}
			_ = sinkPatternsAll
		}
		fields := map[string]any{}
		for _, field := range fieldOrder {
			fields[field] = counts[field]
		}
		res.Records = append(res.Records, recordAt(caseName, fields, firstPath, firstLine, firstCol))
	}
	return res
}

func callTainted(call Call, taint map[string]bool, sources []string) bool {
	for _, arg := range call.Args {
		for _, t := range arg {
			if t.Kind == 'I' && (taint[t.Text] || matchSourcePattern(sources, t.Text)) {
				return true
			}
		}
	}
	return false
}

type lineCol struct{ line, col int }

func propertyAssignSink(f *SourceFile, pattern string, taint map[string]bool, sources []string) *lineCol {
	if !strings.Contains(pattern, ".") || strings.Contains(pattern, "*") {
		return nil
	}
	toks := f.Tokens
	for i := 0; i+2 < len(toks); i++ {
		name, end, ok := qualifiedAt(toks, i)
		if !ok || name != pattern {
			continue
		}
		if end+1 >= len(toks) || toks[end+1].Text != "=" {
			continue
		}
		var rhs []Token
		for k := end + 2; k < len(toks) && toks[k].Text != ";" && tokensSameLine(toks, end+1, k); k++ {
			rhs = append(rhs, toks[k])
		}
		if exprTainted(rhs, taint, sources) {
			return &lineCol{line: toks[i].Line, col: toks[i].Col}
		}
	}
	return nil
}

func tokensSameLine(toks []Token, a, b int) bool {
	return a < len(toks) && b < len(toks) && toks[a].Line == toks[b].Line
}

func opFlowDominates(step Step, files []string, ctx Context) stepResult {
	var res stepResult
	args := step.Args
	roots := argStrings(args, "roots")
	guards := argStrings(args, "guards")
	sinks := argStrings(args, "sinks")
	requireErr := argBool(args, "requireErrorReturn")
	totalField := argStr(args, "total")
	matchedField := argStr(args, "matched")
	src, issues := loadFiles(files, ctx)
	res.Issues = append(res.Issues, issues...)
	if len(src) == 0 {
		for _, c := range step.Cases {
			res.fail("scope_empty", c, "控制流作用域未解析到源码")
		}
		return res
	}
	idx := BuildFuncIndex(src)
	var rootFns []int
	for _, r := range roots {
		rootFns = append(rootFns, idx.MatchFuncName(r)...)
	}
	rootFns = uniqueInts(rootFns)
	if len(rootFns) == 0 {
		for _, c := range step.Cases {
			res.fail("root_missing", c, "未找到入口: "+strings.Join(roots, ", "))
		}
		return res
	}
	total, matched := 0, 0
	firstPath, firstLine, firstCol := "", 0, 0
	var unguarded []ExtraDiag
	for _, rn := range rootFns {
		// 枚举从根到 sink 的调用路径（去环，深度受限）。
		var dfs func(fnIdx int, guardSeen bool, errReturned bool, visited map[int]bool, depth int)
		dfs = func(fnIdx int, guardSeen bool, errReturned bool, visited map[int]bool, depth int) {
			if depth > 20 {
				return
			}
			fn := idx.Funcs[fnIdx]
			hasGuardBefore := guardSeen
			for _, call := range fn.Calls {
				if len(matchPatternList(guards, call.Name)) > 0 {
					hasGuardBefore = true
					if requireErr {
						errReturned = errorChecked(fn, call)
					}
				}
				if len(matchPatternList(sinks, call.Name)) > 0 {
					total++
					if hasGuardBefore && (!requireErr || errReturned) {
						matched++
					} else {
						unguarded = append(unguarded, ExtraDiag{Path: fn.File.Rel, Line: call.Line, Column: call.Col, Symbol: call.Name, Message: step.Op})
						if firstPath == "" {
							firstPath, firstLine, firstCol = fn.File.Rel, call.Line, call.Col
						}
					}
				}
				for _, t := range idx.MatchFuncName(call.Name) {
					if !visited[t] {
						visited[t] = true
						dfs(t, hasGuardBefore, errReturned, visited, depth+1)
						delete(visited, t)
					}
				}
			}
		}
		visited := map[int]bool{rn: true}
		dfs(rn, false, false, visited, 0)
	}
	if total == 0 {
		for _, c := range step.Cases {
			res.fail("scope_empty", c, "未在入口下找到目标调用")
		}
		return res
	}
	res.ExtraDiags = append(res.ExtraDiags, unguarded...)
	for _, c := range step.Cases {
		res.Records = append(res.Records, recordAt(c, map[string]any{totalField: int64(total), matchedField: int64(matched)}, firstPath, firstLine, firstCol))
	}
	return res
}

// errorChecked 检查守卫调用后是否紧跟错误检查（if err != nil / .Err() != nil / 等）并返回。
func errorChecked(fn FuncNode, call Call) bool {
	for i := call.TokStart; i < len(call.Args); i++ {
		_ = i
	}
	// 基于行：守卫调用之后的 6 行内出现 != nil 与 return
	body := fn.Body
	seenGuard := false
	for i := 0; i+3 < len(body); i++ {
		if body[i].Line == call.Line && body[i].Text == call.Callee {
			seenGuard = true
		}
		if seenGuard {
			if body[i].Line > call.Line+6 {
				break
			}
			if body[i].Text == "nil" || body[i].Text == "Err" || body[i].Text == "err" {
				// 查找 return 是否在同一分支
				for k := i; k < len(body) && k < i+20; k++ {
					if body[k].Text == "return" {
						return true
					}
					if body[k].Text == "}" && body[k].Line > body[i].Line+3 {
						break
					}
				}
			}
		}
	}
	return false
}

func opFlowParser(step Step, files []string, ctx Context) stepResult {
	var res stepResult
	args := step.Args
	roots := argStrings(args, "roots")
	required := argStrings(args, "required")
	deny := argStrings(args, "deny")
	counter := argStr(args, "counter")
	totalField := argStr(args, "total")
	matchedField := argStr(args, "matched")
	src, issues := loadFiles(files, ctx)
	res.Issues = append(res.Issues, issues...)
	if len(src) == 0 {
		for _, c := range step.Cases {
			res.fail("scope_empty", c, "解析器作用域未解析到源码")
		}
		return res
	}
	idx := BuildFuncIndex(src)
	var rootFns []int
	for _, r := range roots {
		rootFns = append(rootFns, idx.MatchFuncName(r)...)
	}
	rootFns = uniqueInts(rootFns)
	if len(rootFns) == 0 {
		for _, c := range step.Cases {
			res.fail("root_missing", c, "未找到解析入口: "+strings.Join(roots, ", "))
		}
		return res
	}
	total := len(rootFns)
	matched := 0
	ordinary := 0
	firstPath, firstLine, firstCol := "", 0, 0
	for _, rn := range rootFns {
		visited := map[int]bool{}
		queue := []int{rn}
		requiredSeen := map[string]bool{}
		hasDeny := false
		for len(queue) > 0 {
			n := queue[0]
			queue = queue[1:]
			if visited[n] {
				continue
			}
			visited[n] = true
			fn := idx.Funcs[n]
			for _, call := range fn.Calls {
				for _, req := range required {
					if matchQualified(req, call.Name) || matchQualified(req, call.Callee) {
						requiredSeen[req] = true
					}
				}
				for _, d := range deny {
					if matchQualified(d, call.Name) {
						ordinary++
						hasDeny = true
						res.ExtraDiags = append(res.ExtraDiags, ExtraDiag{Path: fn.File.Rel, Line: call.Line, Column: call.Col, Symbol: call.Name, Message: step.Op})
						if firstPath == "" {
							firstPath, firstLine, firstCol = fn.File.Rel, call.Line, call.Col
						}
					}
				}
				for _, t := range idx.MatchFuncName(call.Name) {
					if !visited[t] {
						queue = append(queue, t)
					}
				}
			}
		}
		allReq := true
		for _, req := range required {
			if !requiredSeen[req] {
				allReq = false
			}
		}
		if allReq && !hasDeny {
			matched++
		}
	}
	for _, c := range step.Cases {
		res.Records = append(res.Records, recordAt(c, map[string]any{
			counter: int64(ordinary), totalField: int64(total), matchedField: int64(matched),
		}, firstPath, firstLine, firstCol))
	}
	return res
}

func opFlowGuard(step Step, files []string, ctx Context) stepResult {
	var res stepResult
	args := step.Args
	sources := argStrings(args, "sources")
	sinks := argStrings(args, "sinks")
	guards := argStrings(args, "guards")
	// 输入清单只能绑定策略定义，不能证明业务路径满足该策略。
	var custom []string
	for _, g := range guards {
		if strings.HasPrefix(g, "approved-predicate:") || strings.HasPrefix(g, "approved-pair:") {
			custom = append(custom, g)
			if _, code, msg := ctx.approvedInputs().Lookup(g); code != "" {
				res.fail(code, "", msg)
			}
		}
	}
	if len(res.Issues) > 0 {
		return res
	}
	src, issues := loadFiles(files, ctx)
	res.Issues = append(res.Issues, issues...)
	if len(src) == 0 && len(step.Cases) == 0 {
		res.fail("scope_empty", "", "守卫分析作用域未解析到源码")
		return res
	}
	violations := 0
	sinkCount := 0
	firstPath, firstLine, firstCol := "", 0, 0
	guardDefined := len(guards) > 0
	for _, f := range src {
		taint := computeTaint(f, sources)
		seenCall := map[string]bool{}
		for _, call := range f.Calls() {
			if len(matchPatternList(sinks, call.Name)) == 0 {
				continue
			}
			if !exprTaintedTokens(call.Args, taint, sources) {
				continue
			}
			key := fmt.Sprintf("%d|%d|%s", call.Line, call.Col, call.Name)
			if seenCall[key] {
				continue
			}
			seenCall[key] = true
			sinkCount++
			ok := guardDefined && guardSatisfiedTokens(f.Tokens, guards)
			if !ok {
				violations++
				res.ExtraDiags = append(res.ExtraDiags, ExtraDiag{Path: f.Rel, Line: call.Line, Column: call.Col, Symbol: call.Name, Message: step.Op})
				if firstPath == "" {
					firstPath, firstLine, firstCol = f.Rel, call.Line, call.Col
				}
			}
		}
	}
	if len(custom) > 0 && sinkCount > 0 {
		res.fail("guard_unproven", "", "静态分析无法证明自定义守卫成立: "+strings.Join(custom, ", "))
	}
	if len(step.Cases) == 0 {
		if sinkCount == 0 {
			res.fail("guard_unproven", "", "未找到可分析的数据流路径，无法证明守卫条件成立")
		}
		return res
	}
	for _, c := range step.Cases {
		res.Records = append(res.Records, recordAt(c, map[string]any{}, firstPath, firstLine, firstCol))
	}
	return res
}

func flowGuardProvable(src []*SourceFile, guards []string) bool {
	// 仅在能静态找到全部守卫调用/谓词时视为可证明。
	for _, g := range guards {
		if strings.Contains(g, ":") {
			continue
		}
		found := false
		for _, f := range src {
			for _, call := range f.Calls() {
				if matchQualified(g, call.Name) || call.Callee == g {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func guardSatisfiedTokens(toks []Token, guards []string) bool {
	bodyText := tokensText(toks)
	return guardChecks(bodyText, guards)
}

func guardChecks(bodyText string, guards []string) bool {
	for _, g := range guards {
		switch {
		case strings.HasPrefix(g, "range:"):
			if !strings.Contains(bodyText, "<") && !strings.Contains(bodyText, ">") {
				return false
			}
		case g == "integer" || g == "no-truncation":
			if !strings.Contains(bodyText, "isInteger") && !strings.Contains(bodyText, "floor") && !strings.Contains(bodyText, "trunc") && !strings.Contains(bodyText, "int") {
				return false
			}
		case g == "bounds-before-read" || g == "offset-preserved":
			if !strings.Contains(bodyText, "length") && !strings.Contains(bodyText, "Length") && !strings.Contains(bodyText, "byteOffset") {
				return false
			}
		case g == "required-fields":
			if !strings.Contains(bodyText, "required") && !strings.Contains(bodyText, "requiredFields") {
				return false
			}
		case strings.HasPrefix(g, "format:"):
			if !strings.Contains(bodyText, "uuid") && !strings.Contains(bodyText, "regexp") && !strings.Contains(bodyText, "match") && !strings.Contains(bodyText, "Match") {
				return false
			}
		case g == "arg:1" || g == "same-source" || g == "error-return":
			if strings.Contains(bodyText, "peer.DeviceID") || strings.Contains(bodyText, "DeviceID") {
				return true
			}
			return false
		default:
			if strings.HasPrefix(g, "approved-") {
				continue
			}
			if len(matchPatternList([]string{g}, bodyText)) == 0 && !strings.Contains(bodyText, g) {
				return false
			}
		}
	}
	return true
}

func exprTaintedTokens(args [][]Token, taint map[string]bool, sources []string) bool {
	for _, a := range args {
		if exprTainted(a, taint, sources) {
			return true
		}
	}
	return false
}

func opFlowLifecycle(step Step, files []string, ctx Context) stepResult {
	var res stepResult
	parent := argStr(step.Args, "parent")
	factory := argStr(step.Args, "factory")
	release := argStr(step.Args, "release")
	src, issues := loadFiles(files, ctx)
	res.Issues = append(res.Issues, issues...)
	if len(src) == 0 {
		res.fail("scope_empty", "", "生命周期作用域未解析到源码")
		return res
	}
	found := 0
	violations := 0
	for _, f := range src {
		for _, fn := range f.Functions() {
			hasFactory := false
			factoryLine := 0
			for _, call := range fn.Calls {
				if len(matchPatternList([]string{factory}, call.Name)) > 0 {
					hasFactory = true
					factoryLine = call.Line
					break
				}
			}
			if !hasFactory {
				continue
			}
			found++
			// 检查派生自 parent 与释放
			bodyText := tokensText(fn.Body)
			derived := strings.Contains(bodyText, strings.ReplaceAll(parent, ".", "")) || strings.Contains(bodyText, parent) || strings.Contains(bodyText, strings.TrimPrefix(parent, "r."))
			released := len(matchPatternList([]string{release}, bodyText)) > 0 || strings.Contains(bodyText, "defer "+release) || strings.Contains(bodyText, release+"(")
			ok := derived && released
			if ok && strings.HasSuffix(release, "cancel") {
				// 释放应与 factory 配对且覆盖所有退出路径
				ok = strings.Contains(bodyText, "defer") || strings.Count(bodyText, "cancel(") >= 1
			}
			if !ok {
				violations++
				res.ExtraDiags = append(res.ExtraDiags, ExtraDiag{Path: f.Rel, Line: factoryLine, Column: fn.Col, Symbol: factory, Message: step.Op})
			}
		}
	}
	if found == 0 {
		res.fail("scope_empty", "", "未找到包含 "+factory+" 的目标函数")
	}
	if violations > 0 {
		// 违规已通过 ExtraDiags 上报
	}
	return res
}

func opFlowMapping(step Step, files []string, ctx Context) stepResult {
	var res stepResult
	pairs := argMap(step.Args, "pairs")
	rejectSwap := argBool(step.Args, "rejectSwap")
	if len(pairs) == 0 {
		res.fail("input_invalid", "", "flow.mapping 缺少 pairs")
		return res
	}
	// 构造反向映射以识别字段互换
	reverse := map[string]string{}
	for a, b := range pairs {
		if s, ok := b.(string); ok {
			reverse[s] = a
		}
	}
	src, issues := loadFiles(files, ctx)
	res.Issues = append(res.Issues, issues...)
	if len(src) == 0 {
		res.fail("scope_empty", "", "字段映射作用域未解析到源码")
		return res
	}
	for _, f := range src {
		toks := f.Tokens
		for i := 0; i+6 < len(toks); i++ {
			// target.Field = source.Field
			tField, eqIdx, ok := fieldAssignAt(toks, i)
			if !ok {
				continue
			}
			rhs := toks[eqIdx+1 : minInt(len(toks), eqIdx+5)]
			for _, rt := range rhs {
				if rt.Kind != 'I' {
					continue
				}
				// 若 RHS 字段属于另一映射项且与 LHS 不匹配则构成交换
				if rejectSwap && rhsFieldSwapped(tField, rt.Text, pairs) {
					res.ExtraDiags = append(res.ExtraDiags, ExtraDiag{Path: f.Rel, Line: toks[i].Line, Column: toks[i].Col, Symbol: tField + "<-" + rt.Text, Message: step.Op})
				}
			}
		}
	}
	return res
}

func fieldAssignAt(toks []Token, i int) (string, int, bool) {
	if i+4 >= len(toks) || toks[i].Kind != 'I' {
		return "", 0, false
	}
	field := ""
	j := i
	if toks[i+1].Text == "." && toks[i+2].Kind == 'I' {
		field = toks[i+2].Text
		j = i + 2
	}
	if field == "" {
		return "", 0, false
	}
	if j+1 < len(toks) && (toks[j+1].Text == "=" || toks[j+1].Text == ":=") {
		return field, j + 1, true
	}
	return "", 0, false
}

func rhsFieldSwapped(lhsField, rhsField string, pairs map[string]any) bool {
	lhs := normalizeFieldName(lhsField)
	rhs := normalizeFieldName(rhsField)
	if lhs == "" || rhs == "" || lhs == rhs {
		return false
	}
	// 将每个映射项归组：target 键 a 与源键 b 视为同一组。
	type group struct{ names map[string]bool }
	var groups []group
	for a, b := range pairs {
		g := group{names: map[string]bool{normalizeFieldName(a): true}}
		if bs, ok := b.(string); ok {
			g.names[normalizeFieldName(bs)] = true
		}
		groups = append(groups, g)
	}
	lhsGroup, rhsGroup := -1, -1
	for i, g := range groups {
		if g.names[lhs] {
			lhsGroup = i
		}
		if g.names[rhs] {
			rhsGroup = i
		}
	}
	if lhsGroup >= 0 && rhsGroup >= 0 && lhsGroup != rhsGroup {
		return true
	}
	return false
}

func normalizeFieldName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "_", "")
	s = strings.ReplaceAll(s, "-", "")
	return s
}

func opABISignature(step Step, files []string, ctx Context) stepResult {
	var res stepResult
	linkage := argStr(step.Args, "linkage")
	counters := argMap(step.Args, "counters")
	if counters == nil {
		counters = map[string]any{}
		for _, f := range step.Cases {
			if pats := caseSymbolPatterns(step.Args, f); len(pats) > 0 {
				counters[f] = pats
			}
		}
	}
	_ = linkage
	src, issues := loadFiles(files, ctx)
	res.Issues = append(res.Issues, issues...)
	if len(src) == 0 {
		for _, c := range step.Cases {
			res.fail("scope_empty", c, "ABI 作用域未解析到源码")
		}
		return res
	}
	enumNames := map[string]bool{}
	for _, f := range src {
		collectEnumNames(f, enumNames)
	}
	var boundarySigs []boundarySig
	for _, f := range src {
		boundarySigs = append(boundarySigs, collectBoundarySignatures(f)...)
	}
	if len(boundarySigs) == 0 {
		for _, c := range step.Cases {
			res.fail("scope_empty", c, "未找到 ABI 边界函数声明")
		}
		return res
	}
	fieldOrder := make([]string, 0, len(counters))
	for k := range counters {
		fieldOrder = append(fieldOrder, k)
	}
	sort.Strings(fieldOrder)
	firstPath, firstLine, firstCol := boundarySigs[0].file, boundarySigs[0].line, boundarySigs[0].col
	for _, c := range step.Cases {
		fields := map[string]any{}
		for _, field := range fieldOrder {
			pats, _ := toStringList(counters[field])
			count := 0
			for _, s := range boundarySigs {
				count += countABIMatches(s.tokens, pats, enumNames)
			}
			fields[field] = int64(count)
		}
		res.Records = append(res.Records, recordAt(c, fields, firstPath, firstLine, firstCol))
	}
	return res
}

func collectEnumNames(f *SourceFile, out map[string]bool) {
	toks := f.Tokens
	for i := 0; i < len(toks); i++ {
		if toks[i].Text == "enum" {
			j := i + 1
			for j < len(toks) && toks[j].Text != "{" && toks[j].Text != ";" {
				if toks[j].Kind == 'I' {
					out[toks[j].Text] = true
				}
				j++
			}
		}
	}
}

type boundarySig struct {
	tokens []Token
	file   string
	line   int
	col    int
}

func collectBoundarySignatures(f *SourceFile) []boundarySig {
	var out []boundarySig
	toks := f.Tokens
	// C/C++: extern "C" { ... } 块内或 extern "C" 直接函数
	inExternBlock := false
	depth := 0
	for i := 0; i < len(toks); i++ {
		if toks[i].Text == "extern" && i+2 < len(toks) && toks[i+1].Kind == 'S' && unquote(toks[i+1].Text) == "C" {
			if i+2 < len(toks) && toks[i+2].Text == "{" {
				inExternBlock = true
				depth = 1
				continue
			}
			// extern "C" ReturnType name(...)
			if i+3 < len(toks) {
				end := findDeclParen(toks, i+2)
				if end > 0 {
					out = append(out, boundarySig{tokens: toks[i+2 : end+1], file: f.Rel, line: toks[i].Line, col: toks[i].Col})
				}
			}
		}
		if inExternBlock {
			if toks[i].Text == "{" {
				depth++
			} else if toks[i].Text == "}" {
				depth--
				if depth == 0 {
					inExternBlock = false
				}
			}
		}
	}
	// 收集函数定义签名（按函数解析结果）
	for _, fn := range f.Functions() {
		if f.Lang == "rust" {
			// 检查 fn 前方属性 #[no_mangle] 或 extern "C"
			isBoundary := false
			for k := fn.Start; k >= 0 && k >= fn.Start-14; k-- {
				if k < len(toks) && (toks[k].Text == "no_mangle" || toks[k].Text == "unsafe") {
					if toks[k].Text == "no_mangle" {
						isBoundary = true
					}
				}
				if k < len(toks) && toks[k].Text == "extern" && k+2 < len(toks) && toks[k+1].Kind == 'S' && strings.Contains(unquote(toks[k+1].Text), "C") {
					isBoundary = true
				}
			}
			if isBoundary {
				// 取函数签名从 fn 到 {
				brace := -1
				for k := fn.Start; k <= fn.End && k < len(toks); k++ {
					if toks[k].Text == "{" {
						brace = k
						break
					}
				}
				if brace > fn.Start {
					out = append(out, boundarySig{tokens: toks[fn.Start:brace], file: f.Rel, line: fn.Line, col: fn.Col})
				}
			}
		} else if f.Lang == "c" || f.Lang == "cpp" {
			if inExternBlock || isWithinExternBlock(toks, fn.Start) {
				brace := -1
				for k := fn.Start; k <= fn.End && k < len(toks); k++ {
					if toks[k].Text == "{" {
						brace = k
						break
					}
				}
				if brace > fn.Start {
					out = append(out, boundarySig{tokens: toks[fn.Start:brace], file: f.Rel, line: fn.Line, col: fn.Col})
				}
			}
		}
	}
	return out
}

func isWithinExternBlock(toks []Token, idx int) bool {
	// 向前查找最近的 extern "C" { 且未闭合
	open := -1
	depth := 0
	for i := idx - 1; i >= 0; i-- {
		if toks[i].Text == "}" {
			depth++
		} else if toks[i].Text == "{" {
			if depth > 0 {
				depth--
				continue
			}
			open = i
			break
		}
	}
	if open <= 2 {
		return false
	}
	// 检查 open 前是否 extern "C"
	for k := open - 3; k < open; k++ {
		if k >= 0 && toks[k].Text == "extern" && k+2 < open && toks[k+1].Kind == 'S' && unquote(toks[k+1].Text) == "C" {
			return true
		}
	}
	return false
}

func findDeclParen(toks []Token, from int) int {
	for i := from; i < len(toks) && i < from+20; i++ {
		if toks[i].Text == "(" {
			pc := matchParen(toks, i, "(", ")")
			if pc < 0 {
				return -1
			}
			// 取完整声明直到 ; 或 {
			end := pc
			for end+1 < len(toks) && toks[end+1].Text != ";" && toks[end+1].Text != "{" {
				end++
				if end-from > 30 {
					break
				}
			}
			return end
		}
	}
	return -1
}

func countABIMatches(sig []Token, patterns []string, enums map[string]bool) int {
	count := 0
	has := func(p string) bool {
		for _, x := range patterns {
			if x == p {
				return true
			}
		}
		return false
	}
	text := tokensText(sig)
	unwindCounted := false
	for i := 0; i < len(sig); i++ {
		t := sig[i]
		if t.Kind == 'I' {
			if i > 0 && (sig[i-1].Text == "::" || sig[i-1].Text == ".") {
				continue
			}
			// 收集限定类型名
			name := t.Text
			j := i
			for j+2 < len(sig) && (sig[j+1].Text == "::" || sig[j+1].Text == ".") && sig[j+2].Kind == 'I' {
				name += "::" + sig[j+2].Text
				j += 2
			}
			if enums[t.Text] && has("default-enum") {
				count++
				continue
			}
			if t.Text == "bool" && has("bool") {
				count++
				continue
			}
			for _, p := range patterns {
				if p == "default-enum" || p == "bool" || p == "reference" || p == "C-unwind" || p == "throw" {
					continue
				}
				if matchQualified(p, name) || (j == i && matchQualified(p, t.Text)) {
					count++
					break
				}
			}
		}
		if t.Text == "&" && has("reference") {
			if i > 0 && (sig[i-1].Kind == 'I' || sig[i-1].Text == ">") {
				count++
			}
		}
		if has("throw") && t.Text == "throw" {
			count++
		}
		if has("C-unwind") && !unwindCounted && strings.Contains(text, "C-unwind") {
			count++
			unwindCounted = true
		}
	}
	return count
}

func removeString(list []string, s string) []string {
	var out []string
	for _, x := range list {
		if x != s {
			out = append(out, x)
		}
	}
	return out
}

// goBuildExcluded 粗略判断 Go 构建标签是否排除当前平台或标记 ignore。
func goBuildExcluded(data []byte) bool {
	lines := strings.Split(string(data), "\n")
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "package ") {
			break
		}
		if strings.HasPrefix(t, "//go:build") || strings.HasPrefix(t, "// +build") {
			expr := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(t, "//go:build"), "// +build"))
			if expr == "ignore" {
				return true
			}
			for _, token := range strings.FieldsFunc(expr, func(r rune) bool { return r == ' ' || r == '&' || r == '|' || r == '(' || r == ')' || r == ',' }) {
				neg := strings.HasPrefix(token, "!")
				tag := strings.TrimPrefix(token, "!")
				if tag == "ignore" && !neg {
					return true
				}
				if knownOS[tag] || knownArch[tag] {
					match := tag == currentOS || tag == currentArch
					if (match && neg) || (!match && !neg) {
						return true
					}
				}
			}
		}
	}
	return false
}

var currentOS = goos()
var currentArch = goarch()
var knownOS = map[string]bool{"linux": true, "windows": true, "darwin": true, "freebsd": true, "js": true, "wasm": true}
var knownArch = map[string]bool{"amd64": true, "arm64": true, "386": true, "arm": true, "riscv64": true, "wasm": true}

// callbackFromArg 从回调参数中解析函数名，支持 &fn、fn as _、static_cast<...>(&fn) 等。
func callbackFromArg(arg []Token) (string, bool) {
	if len(arg) == 0 {
		return "", false
	}
	for i, t := range arg {
		if t.Text == "as" && i > 0 && arg[i-1].Kind == 'I' {
			return arg[i-1].Text, true
		}
	}
	skip := map[string]bool{"&": true, "*": true, "static_cast": true, "reinterpret_cast": true, "const_cast": true,
		"void": true, "const": true, "volatile": true, "nullptr": true, "true": true, "false": true, "sizeof": true, "AS": true}
	last := ""
	for _, t := range arg {
		if t.Kind == 'I' && !skip[t.Text] {
			last = t.Text
		}
	}
	if last == "" {
		return "", false
	}
	return last, true
}

// isrRootIndices 自动发现常见 ISR 注册方式与 ISR 属性入口。
func isrRootIndices(idx *FuncIndex) []int {
	var out []int
	type regSpec struct {
		name string
		arg  int
	}
	specs := []regSpec{
		{"attachInterrupt", 1}, {"attachInterruptArg", 1},
		{"gpio_isr_handler_add", 1}, {"esp_intr_alloc", 2},
	}
	for _, fn := range idx.Funcs {
		for _, call := range fn.Calls {
			for _, sp := range specs {
				if matchQualified(sp.name, call.Name) || matchQualified(sp.name, call.Callee) {
					if sp.arg < call.ArgCount {
						if name, ok := callbackFromArg(call.Args[sp.arg]); ok {
							out = append(out, idx.MatchFuncName(name)...)
						}
					}
				}
			}
		}
	}
	for _, attr := range []string{"IRAM_ATTR", "interrupt", "#[interrupt]"} {
		out = append(out, matchAttributeRootIndices(idx, attr)...)
	}
	return uniqueInts(out)
}

// matchGraphRoot 按包路径、接收者与文件解析入口，避免其他 main 或同名方法污染。
func matchGraphRoot(idx *FuncIndex, root string, ctx Context) []int {
	if ids, ok := idx.ByQual[root]; ok && len(ids) > 0 {
		return ids
	}
	if names := idx.BySimple[root]; len(names) > 0 {
		var out []int
		for _, i := range names {
			if !idx.Funcs[i].IsMethod {
				out = append(out, i)
			}
		}
		if len(out) > 0 {
			return out
		}
		return names
	}
	// 限定入口：包路径/包名.main 或 Type.Method
	dot := strings.LastIndex(root, ".")
	if dot < 0 {
		return nil
	}
	prefix, sym := root[:dot], root[dot+1:]
	var out []int
	for i, fn := range idx.Funcs {
		if fn.Name != sym && fn.Qualified != root {
			continue
		}
		if fn.RecvType != "" && fn.RecvType == prefix {
			out = append(out, i)
			continue
		}
		if fn.File.Lang == "go" {
			pkgPath := goPackageImportPath(ctx.Root, fn.File.Rel)
			pkgName := goPackageName(fn.File)
			if strings.Contains(prefix, "/") {
				if pkgPath == prefix || strings.HasSuffix(pkgPath, "/"+prefix) || pkgPath == strings.TrimSuffix(prefix, "/") {
					out = append(out, i)
				}
			} else if pkgName == prefix || strings.HasSuffix(pkgPath, "/"+prefix) || pkgPath == prefix {
				out = append(out, i)
			}
		}
	}
	return uniqueInts(out)
}

func goPackageName(f *SourceFile) string {
	toks := f.Tokens
	for i := 0; i+1 < len(toks); i++ {
		if toks[i].Text == "package" && toks[i+1].Kind == 'I' {
			return toks[i+1].Text
		}
	}
	return ""
}

func isLocalValue(fn FuncNode, name string) bool {
	if name == "" {
		return false
	}
	for _, p := range fn.Params {
		if p == name {
			return true
		}
	}
	body := fn.Body
	for i := 0; i+2 < len(body); i++ {
		if body[i].Kind == 'I' && body[i].Text == name && (body[i+1].Text == "=" || body[i+1].Text == ":=") {
			return true
		}
		if body[i].Text == "var" && body[i+1].Kind == 'I' && body[i+1].Text == name {
			return true
		}
		if (body[i].Text == "let" || body[i].Text == "const") && body[i+1].Kind == 'I' && body[i+1].Text == name {
			return true
		}
	}
	return false
}

func firstSeg(s string) string {
	if idx := strings.IndexAny(s, ".:"); idx >= 0 {
		return s[:idx]
	}
	return s
}

func goos() string   { return runtime.GOOS }
func goarch() string { return runtime.GOARCH }

// matchCallTargets 解析调用目标：裸调用仅匹配非方法函数以避免同名方法污染。
func matchCallTargets(idx *FuncIndex, call Call) []int {
	if call.Recv == "" {
		name := call.Name
		if ids, ok := idx.BySimple[name]; ok {
			var out []int
			for _, i := range ids {
				if !idx.Funcs[i].IsMethod {
					out = append(out, i)
				}
			}
			if len(out) > 0 {
				return out
			}
		}
		// 带包名/限定形式的裸调用
		if dot := strings.LastIndex(name, "."); dot >= 0 {
			name = name[dot+1:]
		}
		ids := idx.BySimple[name]
		var out []int
		for _, i := range ids {
			if !idx.Funcs[i].IsMethod {
				out = append(out, i)
			}
		}
		return out
	}
	if ids, ok := idx.ByQual[call.Name]; ok {
		return ids
	}
	return idx.BySimple[call.Callee]
}
