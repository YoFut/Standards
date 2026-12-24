// 本文件实现 YF-TS、YF-JS、YF-WEB、YF-REACT、YF-VUE 与 YF-NODE 规则的词法/语法分析器。
package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/progress"
	"github.com/YoFut/Standards/internal/report"
)

// vueScriptSection 表示 .vue 文件中的一段 script 内容范围。
type vueScriptSection struct {
	Start   int
	End     int
	Content []byte
}

// vueScriptSections 提取 .vue 文件中的全部 script 区块。
func vueScriptSections(data []byte) []vueScriptSection {
	var out []vueScriptSection
	src := string(data)
	pos := 0
	lower := strings.ToLower(src)
	for {
		idx := strings.Index(lower[pos:], "<script")
		if idx < 0 {
			break
		}
		startTag := pos + idx
		gt := strings.IndexByte(src[startTag:], '>')
		if gt < 0 {
			break
		}
		contentStart := startTag + gt + 1
		endIdx := strings.Index(lower[contentStart:], "</script>")
		if endIdx < 0 {
			break
		}
		contentEnd := contentStart + endIdx
		out = append(out, vueScriptSection{Start: contentStart, End: contentEnd, Content: data[contentStart:contentEnd]})
		pos = contentEnd + len("</script>")
	}
	return out
}

// htmlTag 表示模板标签及其属性。
type htmlTag struct {
	Name  string
	Attrs map[string]string
	Line  int
	Col   int
}

// parseTemplateTags 解析 .vue template 区块的标签与属性。
func parseTemplateTags(data []byte) []htmlTag {
	tplStart := 0
	tplEnd := len(data)
	lower := strings.ToLower(string(data))
	if i := strings.Index(lower, "<template"); i >= 0 {
		if gt := strings.IndexByte(string(data)[i:], '>'); gt >= 0 {
			tplStart = i + gt + 1
		}
	}
	if i := strings.LastIndex(lower, "</template>"); i > tplStart {
		tplEnd = i
	}
	if tplStart >= tplEnd {
		return nil
	}
	lines := []int{0}
	for i, b := range data {
		if b == '\n' {
			lines = append(lines, i+1)
		}
	}
	posOf := func(off int) (int, int) {
		idx := sort.Search(len(lines), func(i int) bool { return lines[i] > off }) - 1
		if idx < 0 {
			idx = 0
		}
		return idx + 1, off - lines[idx] + 1
	}
	var tags []htmlTag
	i := tplStart
	for i < tplEnd {
		if i+4 <= tplEnd && string(data[i:i+4]) == "<!--" {
			if end := strings.Index(string(data[i+4:tplEnd]), "-->"); end >= 0 {
				i += 4 + end + 3
				continue
			}
			break
		}
		if data[i] != '<' {
			i++
			continue
		}
		// 跳过结束标签。
		if i+1 < tplEnd && data[i+1] == '/' {
			if gt := strings.IndexByte(string(data[i:tplEnd]), '>'); gt >= 0 {
				i += gt + 1
			} else {
				break
			}
			continue
		}
		// 标签名。
		j := i + 1
		for j < tplEnd && (isJSIdentPart(data[j]) || data[j] == '-' || data[j] == ':') {
			j++
		}
		if j == i+1 {
			i++
			continue
		}
		name := strings.ToLower(string(data[i+1 : j]))
		line, col := posOf(i)
		attrs := map[string]string{}
		// 属性解析。
		for j < tplEnd {
			for j < tplEnd && (data[j] == ' ' || data[j] == '\t' || data[j] == '\r' || data[j] == '\n') {
				j++
			}
			if j >= tplEnd {
				break
			}
			if data[j] == '>' {
				j++
				break
			}
			if data[j] == '/' && j+1 < tplEnd && data[j+1] == '>' {
				j += 2
				break
			}
			attrStart := j
			for j < tplEnd && data[j] != '=' && data[j] != ' ' && data[j] != '\t' && data[j] != '\r' && data[j] != '\n' && data[j] != '>' && data[j] != '/' {
				j++
			}
			attrName := strings.ToLower(string(data[attrStart:j]))
			if attrName == "" {
				j++
				continue
			}
			val := ""
			k := j
			for k < tplEnd && (data[k] == ' ' || data[k] == '\t') {
				k++
			}
			if k < tplEnd && data[k] == '=' {
				k++
				for k < tplEnd && (data[k] == ' ' || data[k] == '\t') {
					k++
				}
				if k < tplEnd && (data[k] == '"' || data[k] == '\'') {
					q := data[k]
					k++
					vs := k
					for k < tplEnd && data[k] != q {
						k++
					}
					val = string(data[vs:k])
					if k < tplEnd {
						k++
					}
				} else {
					vs := k
					for k < tplEnd && data[k] != ' ' && data[k] != '>' && data[k] != '\r' && data[k] != '\n' {
						k++
					}
					val = string(data[vs:k])
				}
				j = k
			}
			attrs[attrName] = val
		}
		tags = append(tags, htmlTag{Name: name, Attrs: attrs, Line: line, Col: col})
		i = j
	}
	return tags
}

// jsCall 表示一次函数/方法调用。
type jsCall struct {
	Name     string
	NameIdx  int
	Receiver string
	RecvIdx  int
	LParen   int
	RParen   int
	Args     []jsArgRange
}

// findJSCalls 扫描词法单元并返回全部调用表达式。
func findJSCalls(tokens []jsToken) []jsCall {
	var calls []jsCall
	for i := 0; i < len(tokens); i++ {
		if tokens[i].Kind != jsTokIdent {
			continue
		}
		// 跳过 function 声明与属性定义关键字上下文。
		if i > 0 && tokens[i-1].Kind == jsTokIdent && tokens[i-1].Lit == "function" {
			continue
		}
		if i+1 < len(tokens) && tokens[i+1].Kind == jsTokPunct && tokens[i+1].Lit == "(" {
			close := matchJSPair(tokens, i+1)
			if close < 0 {
				continue
			}
			recv, recvIdx := "", -1
			if i >= 2 && tokens[i-1].Kind == jsTokPunct && tokens[i-1].Lit == "." && tokens[i-2].Kind == jsTokIdent {
				recv = tokens[i-2].Lit
				recvIdx = i - 2
			}
			calls = append(calls, jsCall{Name: tokens[i].Lit, NameIdx: i, Receiver: recv, RecvIdx: recvIdx,
				LParen: i + 1, RParen: close, Args: splitJSArgs(tokens, i+1, close)})
		}
	}
	return calls
}

// firstStringArg 返回调用首个字符串字面量参数内容。
func firstStringArg(js *jsSource, call jsCall) (string, *jsToken, bool) {
	if len(call.Args) == 0 {
		return "", nil, false
	}
	a := call.Args[0]
	if a.Start >= a.End || a.End > len(js.Tokens) {
		return "", nil, false
	}
	lead := js.Tokens[a.Start]
	if a.End-a.Start == 1 && (lead.Kind == jsTokString || lead.Kind == jsTokTemplate) {
		return lead.Lit, &lead, true
	}
	// 处理字符串拼接中的首个字面量：仅当全部为字面量拼接时视为常量。
	return "", nil, false
}

// jsUnit 表示一个待分析的 JS/TS/Vue script 分析单元。
type jsUnit struct {
	rel      string
	data     []byte
	isTS     bool
	isVue    bool
	script   []byte
	baseLine int
	js       *jsSource
}

// vueTemplateFile 表示一个 .vue 模板文件。
type vueTemplateFile struct {
	rel string
	raw []byte
}

// jsRuleEngine 执行 js.ast 引擎的全部选中规则。
func analyzeJS(ctx context.Context, root string, opt Options, matched []config.File, rules []planRule) engineResult {
	var res engineResult
	_ = ctx
	byCheck := map[string]planRule{}
	for _, pr := range rules {
		byCheck[pr.Rule.Check] = pr
	}
	var files []config.File
	for _, f := range matched {
		ext := strings.ToLower(filepath.Ext(f.Rel))
		switch ext {
		case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts", ".vue":
			files = append(files, f)
		}
	}
	// 读取并缓存每个文件的分析单元。
	var units []jsUnit
	var vueTemplates []vueTemplateFile
	readData := func(rel string) ([]byte, bool) {
		data, exists, err := safeReadRootFile(root, rel)
		if err != nil {
			res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: rel, Message: err.Error()})
			return nil, false
		}
		return data, exists
	}
	for idx, f := range files {
		emitProgress(opt, progress.Event{Phase: "engine", Engine: "js.ast", Message: "读取并分析前端文件", LocalDone: idx, LocalTotal: len(files), Unit: "files"})
		data, exists := readData(f.Rel)
		if !exists {
			continue
		}
		ext := strings.ToLower(filepath.Ext(f.Rel))
		if ext == ".vue" {
			vueTemplates = append(vueTemplates, vueTemplateFile{rel: f.Rel, raw: data})
			secs := vueScriptSections(data)
			for idx, sec := range secs {
				u := jsUnit{rel: f.Rel, data: data, isTS: true, isVue: true, script: sec.Content,
					baseLine: strings.Count(string(data[:sec.Start]), "\n") + 1}
				if idx == 0 {
					u.baseLine = strings.Count(string(data[:sec.Start]), "\n") + 1
				}
				u.js = newJSSource(sec.Content)
				units = append(units, u)
			}
			continue
		}
		units = append(units, jsUnit{rel: f.Rel, data: data, isTS: ext == ".ts" || ext == ".tsx" || ext == ".mts" || ext == ".cts", script: data, baseLine: 1, js: newJSSource(data)})
	}
	addDiag := func(ruleID, rel string, line, col int, symbol string) {
		if line < 1 {
			line = 1
		}
		if col < 1 {
			col = 1
		}
		res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: line, Column: col, Symbol: symbol})
	}

	if pr, ok := byCheck["local.js.deny-call"]; ok {
		symbols, err := pr.Rule.Symbols()
		names := map[string]bool{}
		valid := err == nil && len(symbols) > 0 && len(pr.Rule.Params) == 1
		for _, symbol := range symbols {
			if !directJSSymbol.MatchString(symbol) {
				valid = false
			}
			names[symbol] = true
		}
		if !valid {
			res.Failures = append(res.Failures, report.Failure{Kind: "config", Rule: pr.Rule.ID, Message: "params 仅允许非空 symbols 列表，格式为函数或对象.方法"})
		} else {
			for _, u := range units {
				if pr.Rule.Scope == "production" && productionTestFile(u.rel) {
					continue
				}
				toks := u.js.Tokens
				for _, call := range findJSCalls(toks) {
					start, name := call.NameIdx, call.Name
					if call.Receiver != "" {
						start = call.RecvIdx
						name = call.Receiver + "." + name
					}
					if start > 0 && (toks[start-1].Lit == "." || toks[start-1].Lit == "?.") {
						continue
					}
					if call.RParen+1 < len(toks) && toks[call.RParen+1].Lit == "{" {
						continue
					}
					if names[name] {
						addDiag(pr.Rule.ID, u.rel, toks[start].Line+u.baseLine-1, toks[start].Col, name)
					}
				}
			}
		}
	}
	if pr, ok := byCheck["ts.config"]; ok {
		runTSConfigRule(root, pr, units, &res)
	}
	if pr, ok := byCheck["ts.explicit-any"]; ok {
		for _, u := range units {
			if !u.isTS {
				continue
			}
			toks := u.js.Tokens
			for i := 0; i < len(toks); i++ {
				if toks[i].Kind == jsTokIdent && toks[i].Lit == "any" {
					if i > 0 && toks[i-1].Kind == jsTokPunct && toks[i-1].Lit == "." {
						continue
					}
					// 排除对象属性键 any: ... 等仍视为显式 any 类型上下文：属性键后为 : 时不是类型。
					if i+1 < len(toks) && toks[i+1].Kind == jsTokPunct && toks[i+1].Lit == ":" {
						// 可能是 { any: value } 属性键；仅当前一 token 为 { 或 , 时跳过。
						if i > 0 && toks[i-1].Kind == jsTokPunct && (toks[i-1].Lit == "{" || toks[i-1].Lit == ",") {
							continue
						}
					}
					addDiag(pr.Rule.ID, u.rel, toks[i].Line+u.baseLine-1, toks[i].Col, jsEnclosingSymbol(u.js, i))
				}
			}
			// as unknown as T 与 : Function / : Object。
			for i := 0; i+2 < len(toks); i++ {
				if toks[i].Kind == jsTokIdent && toks[i].Lit == "as" && toks[i+1].Kind == jsTokIdent && toks[i+1].Lit == "unknown" &&
					toks[i+2].Kind == jsTokIdent && toks[i+2].Lit == "as" {
					addDiag(pr.Rule.ID, u.rel, toks[i+2].Line+u.baseLine-1, toks[i+2].Col, jsEnclosingSymbol(u.js, i))
				}
				if toks[i].Kind == jsTokPunct && (toks[i].Lit == ":" || toks[i].Lit == "as") &&
					toks[i+1].Kind == jsTokIdent && (toks[i+1].Lit == "Function" || toks[i+1].Lit == "Object") {
					addDiag(pr.Rule.ID, u.rel, toks[i+1].Line+u.baseLine-1, toks[i+1].Col, jsEnclosingSymbol(u.js, i))
				}
			}
		}
	}
	if pr, ok := byCheck["ts.nonnull-index"]; ok {
		for _, u := range units {
			if !u.isTS {
				continue
			}
			toks := u.js.Tokens
			for i := 0; i < len(toks); i++ {
				if toks[i].Kind != jsTokPunct {
					continue
				}
				if toks[i].Lit == "!" && i+1 < len(toks) && toks[i+1].Kind == jsTokPunct &&
					(toks[i+1].Lit == "." || toks[i+1].Lit == "[" || toks[i+1].Lit == "(") {
					addDiag(pr.Rule.ID, u.rel, toks[i].Line+u.baseLine-1, toks[i].Col, jsEnclosingSymbol(u.js, i))
				}
				// 可疑索引：变量或动态表达式作为下标。
				if toks[i].Lit == "[" && i > 0 {
					prev := toks[i-1]
					isTarget := prev.Kind == jsTokIdent || (prev.Kind == jsTokPunct && (prev.Lit == "]" || prev.Lit == ")"))
					if isTarget && i+2 < len(toks) {
						inner := toks[i+1]
						if inner.Kind == jsTokIdent && i+2 < len(toks) && toks[i+2].Kind == jsTokPunct && toks[i+2].Lit == "]" {
							// 排除续行可选链与类型注解场景，下标变量视为可疑索引。
							if prev.Kind == jsTokIdent && !(prev.Lit == "return" || prev.Lit == "const" || prev.Lit == "let" || prev.Lit == "var" || prev.Lit == "type") {
								addDiag(pr.Rule.ID, u.rel, toks[i].Line+u.baseLine-1, toks[i].Col, jsEnclosingSymbol(u.js, i))
							}
						}
					}
				}
			}
		}
	}
	if pr, ok := byCheck["ts.exact-optional"]; ok {
		runTSExactOptional(root, pr, units, &res)
	}
	if pr, ok := byCheck["ts.untrusted-json"]; ok {
		for _, u := range units {
			toks := u.js.Tokens
			calls := findJSCalls(toks)
			for _, call := range calls {
				isJSONParse := call.Name == "parse" && call.Receiver == "JSON"
				isJSONMethod := call.Name == "json" && call.Receiver != ""
				if !isJSONParse && !isJSONMethod {
					continue
				}
				next := call.RParen + 1
				if next < len(toks) && toks[next].Kind == jsTokIdent && toks[next].Lit == "as" {
					// as unknown 单独使用视为安全收敛；as unknown as T 仍算直接断言成领域对象。
					if next+1 < len(toks) && toks[next+1].Kind == jsTokIdent && toks[next+1].Lit == "unknown" {
						if next+2 < len(toks) && toks[next+2].Kind == jsTokIdent && toks[next+2].Lit == "as" {
							next += 2
							addDiag(pr.Rule.ID, u.rel, toks[next].Line+u.baseLine-1, toks[next].Col, jsEnclosingSymbol(u.js, call.NameIdx))
						}
					} else {
						addDiag(pr.Rule.ID, u.rel, toks[next].Line+u.baseLine-1, toks[next].Col, jsEnclosingSymbol(u.js, call.NameIdx))
					}
				}
			}
		}
	}
	if pr, ok := byCheck["ts.promise-handling"]; ok {
		for _, u := range units {
			runTSPromiseRule(u.js, u.rel, u.baseLine, pr.Rule.ID, &res)
		}
	}
	if pr, ok := byCheck["js.dynamic-code"]; ok {
		for _, u := range units {
			runJSDynamicCode(u.js, u.rel, u.baseLine, pr.Rule.ID, &res)
		}
	}
	if pr, ok := byCheck["js.loose-equality"]; ok {
		for _, u := range units {
			toks := u.js.Tokens
			for i := 0; i < len(toks); i++ {
				t := toks[i]
				if t.Kind == jsTokIdent && t.Lit == "debugger" {
					addDiag(pr.Rule.ID, u.rel, t.Line+u.baseLine-1, t.Col, jsEnclosingSymbol(u.js, i))
					continue
				}
				if t.Kind == jsTokPunct && (t.Lit == "==" || t.Lit == "!=") {
					addDiag(pr.Rule.ID, u.rel, t.Line+u.baseLine-1, t.Col, jsEnclosingSymbol(u.js, i))
				}
				// 隐式整数截断：x | 0 或 ~~x 或 x >>> 0。
				if t.Kind == jsTokPunct && t.Lit == "|" && i+1 < len(toks) && toks[i+1].Kind == jsTokNumber && toks[i+1].Lit == "0" {
					addDiag(pr.Rule.ID, u.rel, t.Line+u.baseLine-1, t.Col, jsEnclosingSymbol(u.js, i))
				}
				if t.Kind == jsTokPunct && t.Lit == "~" && i+1 < len(toks) && toks[i+1].Kind == jsTokPunct && toks[i+1].Lit == "~" {
					addDiag(pr.Rule.ID, u.rel, t.Line+u.baseLine-1, t.Col, jsEnclosingSymbol(u.js, i))
				}
			}
		}
	}
	if pr, ok := byCheck["js.console"]; ok {
		for _, u := range units {
			for _, call := range findJSCalls(u.js.Tokens) {
				if call.Receiver == "console" || call.Name == "alert" {
					t := u.js.Tokens[call.NameIdx]
					addDiag(pr.Rule.ID, u.rel, t.Line+u.baseLine-1, t.Col, jsEnclosingSymbol(u.js, call.NameIdx))
				}
			}
		}
	}
	if pr, ok := byCheck["web.html-injection"]; ok {
		for _, u := range units {
			toks := u.js.Tokens
			for i := 0; i < len(toks); i++ {
				t := toks[i]
				if t.Kind == jsTokIdent && (t.Lit == "innerHTML" || t.Lit == "outerHTML") {
					addDiag(pr.Rule.ID, u.rel, t.Line+u.baseLine-1, t.Col, jsEnclosingSymbol(u.js, i))
				}
				if t.Kind == jsTokPunct && t.Lit == "." && i+1 < len(toks) && toks[i+1].Kind == jsTokIdent &&
					(toks[i+1].Lit == "insertAdjacentHTML") {
					addDiag(pr.Rule.ID, u.rel, t.Line+u.baseLine-1, t.Col, jsEnclosingSymbol(u.js, i))
				}
				if (t.Kind == jsTokString || t.Kind == jsTokTemplate) && strings.HasPrefix(strings.ToLower(strings.TrimSpace(t.Lit)), "javascript:") {
					addDiag(pr.Rule.ID, u.rel, t.Line+u.baseLine-1, t.Col, jsEnclosingSymbol(u.js, i))
				}
			}
			for _, call := range findJSCalls(toks) {
				if call.Receiver == "document" && (call.Name == "write" || call.Name == "writeln") {
					t := toks[call.NameIdx]
					addDiag(pr.Rule.ID, u.rel, t.Line+u.baseLine-1, t.Col, jsEnclosingSymbol(u.js, call.NameIdx))
				}
			}
		}
	}
	if pr, ok := byCheck["web.secret-exposure"]; ok {
		runWebSecretExposure(root, matched, pr, &res)
	}
	if pr, ok := byCheck["web.resource-cleanup"]; ok {
		for _, u := range units {
			runLifecycleRule(u.js, u.rel, u.baseLine, pr.Rule.ID, &res)
		}
	}
	if pr, ok := byCheck["react.hooks"]; ok {
		for _, u := range units {
			runReactHooksRule(u.js, u.rel, u.baseLine, pr.Rule.ID, &res)
		}
	}
	if pr, ok := byCheck["react.html-and-mutation"]; ok {
		for _, u := range units {
			toks := u.js.Tokens
			for i := 0; i < len(toks); i++ {
				t := toks[i]
				if t.Kind == jsTokIdent && t.Lit == "dangerouslySetInnerHTML" {
					addDiag(pr.Rule.ID, u.rel, t.Line+u.baseLine-1, t.Col, jsEnclosingSymbol(u.js, i))
				}
				// props.x = / props[...] = / state.x = / this.props.x = / this.state.x =
				if t.Kind == jsTokIdent && (t.Lit == "props" || t.Lit == "state") {
					// 排除函数调用与声明；向前后查找赋值。
					if i+2 < len(toks) && toks[i+1].Kind == jsTokPunct && (toks[i+1].Lit == "." || toks[i+1].Lit == "[") {
						for j := i + 2; j < len(toks) && j < i+6; j++ {
							if toks[j].Kind == jsTokPunct && toks[j].Lit == "=" {
								addDiag(pr.Rule.ID, u.rel, t.Line+u.baseLine-1, t.Col, jsEnclosingSymbol(u.js, i))
								break
							}
							if toks[j].Kind == jsTokPunct && (toks[j].Lit == ";" || toks[j].Lit == ")" || toks[j].Lit == ",") {
								break
							}
						}
					}
				}
			}
		}
	}
	if pr, ok := byCheck["react.keys-derived-state"]; ok {
		for _, u := range units {
			runReactKeysRule(u.js, u.rel, u.baseLine, pr.Rule.ID, &res)
		}
	}
	if pr, ok := byCheck["vue.template-safety"]; ok {
		runVueTemplateSafety(vueTemplates, units, pr.Rule.ID, &res, addDiag)
	}
	if pr, ok := byCheck["vue.computed-render"]; ok {
		runVueComputedRender(vueTemplates, units, pr.Rule.ID, &res, addDiag)
	}
	if pr, ok := byCheck["vue.watch-cleanup"]; ok {
		runVueWatchCleanup(units, pr.Rule.ID, &res, addDiag)
	}
	if pr, ok := byCheck["node.shell-buffer"]; ok {
		for _, u := range units {
			runNodeShellBuffer(u.js, u.rel, u.baseLine, pr.Rule.ID, &res)
		}
	}
	if pr, ok := byCheck["node.sync-api"]; ok {
		for _, u := range units {
			runNodeSyncAPI(u.js, u.rel, u.baseLine, pr.Rule.ID, &res)
		}
	}
	if pr, ok := byCheck["node.lockfile-install"]; ok {
		runNodeLockfileInstall(root, matched, pr, &res)
	}
	res.Evidence = append(res.Evidence, report.Evidence{
		Engine: "js.ast", Kind: "builtin", Level: "syntax", Source: "内置 JS/TS/JSX/TSX/Vue 词法与模板分析",
		Detail: "基础语法/结构证据；不替代 tsc/vue-tsc 类型检查",
	})
	if opt.analysisMode() != "basic" {
		res = runJSNative(ctx, root, opt, res, byCheck, matched)
	}
	return res
}

// stripJSONC 去除 JSONC 注释与尾随逗号，便于解析 tsconfig。
func stripJSONC(data []byte) string {
	s := string(data)
	var b strings.Builder
	i := 0
	inStr := false
	for i < len(s) {
		c := s[i]
		if inStr {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(s) {
				i++
				b.WriteByte(s[i])
			} else if c == '"' {
				inStr = false
			}
			i++
			continue
		}
		if c == '"' {
			inStr = true
			b.WriteByte(c)
			i++
			continue
		}
		if c == '/' && i+1 < len(s) && s[i+1] == '/' {
			for i < len(s) && s[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(s) && s[i+1] == '*' {
			i += 2
			for i+1 < len(s) && !(s[i] == '*' && s[i+1] == '/') {
				i++
			}
			i += 2
			continue
		}
		b.WriteByte(c)
		i++
	}
	out := b.String()
	// 去除尾随逗号。
	re := regexp.MustCompile(`,(\s*[}\]])`)
	for {
		n := re.ReplaceAllString(out, "$1")
		if n == out {
			break
		}
		out = n
	}
	return out
}

// loadTSConfig 解析 tsconfig.json 及有限的相对 extends 链，返回合并后的 compilerOptions。
func loadTSConfig(root, rel string) (map[string]any, error) {
	visited := map[string]bool{}
	opts := map[string]any{}
	var load func(rel string, depth int) error
	load = func(rel string, depth int) error {
		if visited[rel] || depth > 8 {
			return nil
		}
		visited[rel] = true
		data, exists, err := safeReadRootFile(root, rel)
		if err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("未找到 %s", rel)
		}
		var raw map[string]any
		if err := json.Unmarshal([]byte(stripJSONC(data)), &raw); err != nil {
			return fmt.Errorf("%s 解析失败: %v", rel, err)
		}
		if ext, ok := raw["extends"].(string); ok && strings.HasPrefix(ext, ".") {
			parent := filepath.ToSlash(filepath.Clean(filepath.Join(filepath.Dir(rel), ext)))
			if !strings.HasSuffix(parent, ".json") {
				parent += ".json"
			}
			_ = load(parent, depth+1)
		}
		if co, ok := raw["compilerOptions"].(map[string]any); ok {
			for k, v := range co {
				opts[k] = v
			}
		}
		return nil
	}
	if err := load(rel, 0); err != nil {
		return opts, err
	}
	return opts, nil
}

// tsOptionLine 查找 tsconfig.json 中指定选项所在行，找不到返回 1。
func tsOptionLine(root, key string) int {
	data, exists, err := safeReadRootFile(root, "tsconfig.json")
	if err != nil || !exists {
		return 1
	}
	line, _ := lineOfSubstring(data, `"`+key+`"`)
	return line
}

// runTSConfigRule 实现 YF-TS-001 的 tsconfig 严格选项检查。
func runTSConfigRule(root string, pr planRule, units []jsUnit, res *engineResult) {
	hasTS := false
	for _, u := range units {
		if u.isTS || strings.HasSuffix(strings.ToLower(u.rel), ".ts") || strings.HasSuffix(strings.ToLower(u.rel), ".tsx") || strings.HasSuffix(strings.ToLower(u.rel), ".vue") {
			hasTS = true
			break
		}
	}
	if !hasTS {
		return
	}
	opts, err := loadTSConfig(root, "tsconfig.json")
	if err != nil {
		res.Diags = append(res.Diags, rawEngineDiag{RuleID: pr.Rule.ID, Path: "tsconfig.json", Line: 1, Column: 1})
		return
	}
	add := func(line int) {
		if line < 1 {
			line = 1
		}
		res.Diags = append(res.Diags, rawEngineDiag{RuleID: pr.Rule.ID, Path: "tsconfig.json", Line: line, Column: 1})
	}
	for _, key := range []string{"strict", "noImplicitReturns"} {
		v, ok := opts[key].(bool)
		if !ok || !v {
			add(tsOptionLine(root, key))
		}
	}
}

// runTSExactOptional 实现 YF-TS-004 的 tsconfig 与可选字段显式 undefined 检查。
func runTSExactOptional(root string, pr planRule, units []jsUnit, res *engineResult) {
	hasTS := false
	for _, u := range units {
		if u.isTS || strings.HasSuffix(strings.ToLower(u.rel), ".ts") || strings.HasSuffix(strings.ToLower(u.rel), ".tsx") || strings.HasSuffix(strings.ToLower(u.rel), ".vue") {
			hasTS = true
			break
		}
	}
	if hasTS {
		opts, err := loadTSConfig(root, "tsconfig.json")
		if err == nil {
			if v, ok := opts["exactOptionalPropertyTypes"].(bool); !ok || !v {
				res.Diags = append(res.Diags, rawEngineDiag{RuleID: pr.Rule.ID, Path: "tsconfig.json", Line: tsOptionLine(root, "exactOptionalPropertyTypes"), Column: 1})
			}
		} else {
			res.Diags = append(res.Diags, rawEngineDiag{RuleID: pr.Rule.ID, Path: "tsconfig.json", Line: 1, Column: 1})
		}
	}
	for _, u := range units {
		if !u.isTS {
			continue
		}
		toks := u.js.Tokens
		for i := 0; i+2 < len(toks); i++ {
			if toks[i].Kind == jsTokIdent && toks[i+1].Kind == jsTokPunct && toks[i+1].Lit == "?" &&
				toks[i+2].Kind == jsTokPunct && toks[i+2].Lit == ":" {
				j := i + 3
				hasUndef := false
				for j < len(toks) {
					if toks[j].Kind == jsTokPunct && (toks[j].Lit == ";" || toks[j].Lit == "," || toks[j].Lit == "}" || toks[j].Lit == ")") {
						break
					}
					if toks[j].Kind == jsTokIdent && toks[j].Lit == "undefined" {
						hasUndef = true
					}
					j++
				}
				if hasUndef {
					t := toks[i+1]
					res.Diags = append(res.Diags, rawEngineDiag{RuleID: pr.Rule.ID, Path: u.rel, Line: t.Line + u.baseLine - 1, Column: t.Col, Symbol: jsEnclosingSymbol(u.js, i)})
				}
			}
		}
	}
}

// runVueTemplateSafety 实现 YF-VUE-001。
func runVueTemplateSafety(templates []vueTemplateFile, units []jsUnit, ruleID string, res *engineResult, add func(string, string, int, int, string)) {
	for _, tpl := range templates {
		for _, tag := range parseTemplateTags(tpl.raw) {
			bad := false
			for name := range tag.Attrs {
				if name == "v-html" || name == "v-bind:inner-html" || name == ":inner-html" {
					bad = true
				}
			}
			if bad {
				add(ruleID, tpl.rel, tag.Line, tag.Col, "")
			}
		}
	}
	for _, u := range units {
		if !u.isVue {
			continue
		}
		for _, call := range findJSCalls(u.js.Tokens) {
			if call.Name == "compile" {
				t := u.js.Tokens[call.NameIdx]
				add(ruleID, u.rel, t.Line+u.baseLine-1, t.Col, jsEnclosingSymbol(u.js, call.NameIdx))
			}
		}
		toks := u.js.Tokens
		for i := 0; i < len(toks); i++ {
			if toks[i].Kind == jsTokIdent && toks[i].Lit == "props" && i+2 < len(toks) &&
				toks[i+1].Kind == jsTokPunct && (toks[i+1].Lit == "." || toks[i+1].Lit == "[") {
				for j := i + 2; j < len(toks) && j < i+6; j++ {
					if toks[j].Kind == jsTokPunct && toks[j].Lit == "=" {
						add(ruleID, u.rel, toks[i].Line+u.baseLine-1, toks[i].Col, jsEnclosingSymbol(u.js, i))
						break
					}
					if toks[j].Kind == jsTokPunct && (toks[j].Lit == ";" || toks[j].Lit == ")" || toks[j].Lit == ",") {
						break
					}
				}
			}
		}
	}
}

// runVueComputedRender 实现 YF-VUE-002。
func runVueComputedRender(templates []vueTemplateFile, units []jsUnit, ruleID string, res *engineResult, add func(string, string, int, int, string)) {
	for _, tpl := range templates {
		for _, tag := range parseTemplateTags(tpl.raw) {
			_, hasIf := tag.Attrs["v-if"]
			_, hasFor := tag.Attrs["v-for"]
			if hasIf && hasFor {
				add(ruleID, tpl.rel, tag.Line, tag.Col, "")
			}
			if hasFor {
				hasKey := false
				for name := range tag.Attrs {
					if name == "key" || name == ":key" || name == "v-bind:key" {
						hasKey = true
					}
				}
				if !hasKey {
					add(ruleID, tpl.rel, tag.Line, tag.Col, "")
				}
			}
		}
	}
	for _, u := range units {
		if !u.isVue {
			continue
		}
		toks := u.js.Tokens
		for _, call := range findJSCalls(toks) {
			if call.Name != "computed" || len(call.Args) == 0 {
				continue
			}
			a := call.Args[0]
			for k := a.Start; k+2 < a.End; k++ {
				if toks[k].Kind == jsTokPunct && toks[k].Lit == "." && toks[k+1].Kind == jsTokIdent && toks[k+1].Lit == "value" &&
					toks[k+2].Kind == jsTokPunct && toks[k+2].Lit == "=" {
					t := toks[k]
					add(ruleID, u.rel, t.Line+u.baseLine-1, t.Col, jsEnclosingSymbol(u.js, k))
				}
			}
		}
	}
}

// runVueWatchCleanup 实现 YF-VUE-003。
func runVueWatchCleanup(units []jsUnit, ruleID string, res *engineResult, add func(string, string, int, int, string)) {
	for _, u := range units {
		if !u.isVue {
			continue
		}
		toks := u.js.Tokens
		hasCleanup := false
		cleanupNames := map[string]bool{"onUnmounted": true, "onBeforeUnmount": true, "removeEventListener": true, "clearInterval": true, "clearTimeout": true, "unsubscribe": true, "close": true, "disconnect": true}
		for _, tok := range toks {
			if tok.Kind == jsTokIdent && cleanupNames[tok.Lit] {
				hasCleanup = true
			}
		}
		starts := map[string]bool{"addEventListener": true, "setInterval": true, "subscribe": true, "WebSocket": true, "EventSource": true}
		for i, tok := range toks {
			if tok.Kind != jsTokIdent {
				continue
			}
			if tok.Lit == "watch" && i+1 < len(toks) && toks[i+1].Kind == jsTokPunct && toks[i+1].Lit == "(" {
				close := matchJSPair(toks, i+1)
				if close > i {
					for k := i + 2; k+2 < close; k++ {
						if toks[k].Kind == jsTokIdent && toks[k].Lit == "deep" && toks[k+1].Lit == ":" &&
							toks[k+2].Kind == jsTokIdent && toks[k+2].Lit == "true" {
							add(ruleID, u.rel, tok.Line+u.baseLine-1, tok.Col, jsEnclosingSymbol(u.js, i))
						}
					}
				}
			}
			if starts[tok.Lit] {
				if tok.Lit == "WebSocket" || tok.Lit == "EventSource" {
					if i > 0 && toks[i-1].Lit == "new" && !hasCleanup {
						add(ruleID, u.rel, tok.Line+u.baseLine-1, tok.Col, jsEnclosingSymbol(u.js, i))
					}
				} else if i+1 < len(toks) && toks[i+1].Kind == jsTokPunct && toks[i+1].Lit == "(" && !hasCleanup {
					if i == 0 || !(toks[i-1].Lit == "function" || toks[i-1].Lit == "async") {
						add(ruleID, u.rel, tok.Line+u.baseLine-1, tok.Col, jsEnclosingSymbol(u.js, i))
					}
				}
			}
		}
	}
}

// runNodeShellBuffer 实现 YF-NODE-001。
func runNodeShellBuffer(src *jsSource, rel string, baseLine int, ruleID string, res *engineResult) {
	tokens := src.Tokens
	hasChildProcess := false
	for i := 0; i+1 < len(tokens); i++ {
		if tokens[i].Kind == jsTokString && (tokens[i].Lit == "child_process" || tokens[i].Lit == "node:child_process") {
			hasChildProcess = true
			break
		}
	}
	calls := findJSCalls(tokens)
	for _, call := range calls {
		flag := false
		if hasChildProcess && (call.Name == "exec" || call.Name == "execSync") {
			flag = true
		}
		if hasChildProcess && (call.Name == "spawn" || call.Name == "spawnSync" || call.Name == "execFile" || call.Name == "execFileSync") {
			// 查找 shell: true 选项。
			for k := call.LParen; k < call.RParen; k++ {
				if tokens[k].Kind == jsTokIdent && tokens[k].Lit == "shell" && k+2 < call.RParen &&
					tokens[k+1].Lit == ":" && tokens[k+2].Kind == jsTokIdent && tokens[k+2].Lit == "true" {
					flag = true
				}
			}
		}
		if call.Name == "Buffer" && call.Receiver == "new" {
			flag = true
		}
		if call.Name == "Buffer" && call.RecvIdx >= 0 && call.RecvIdx+1 < len(tokens) && tokens[call.RecvIdx].Lit == "new" {
			flag = true
		}
		if call.Name == "allocUnsafe" && call.Receiver == "Buffer" {
			// 直接 chained .fill 时允许，否则暴露未初始化结果。
			next := call.RParen + 1
			chainedFill := next+1 < len(tokens) && tokens[next].Kind == jsTokPunct && tokens[next].Lit == "." &&
				tokens[next+1].Kind == jsTokIdent && tokens[next+1].Lit == "fill"
			if !chainedFill {
				flag = true
			}
		}
		if flag {
			t := tokens[call.NameIdx]
			res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: t.Line + baseLine - 1, Column: t.Col, Symbol: jsEnclosingSymbol(src, call.NameIdx)})
		}
	}
	// new Buffer(...) 单独处理：new 后紧跟 Buffer。
	for i := 0; i+1 < len(tokens); i++ {
		if tokens[i].Kind == jsTokIdent && tokens[i].Lit == "new" && tokens[i+1].Kind == jsTokIdent && tokens[i+1].Lit == "Buffer" &&
			i+2 < len(tokens) && tokens[i+2].Kind == jsTokPunct && tokens[i+2].Lit == "(" {
			t := tokens[i+1]
			res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: t.Line + baseLine - 1, Column: t.Col, Symbol: jsEnclosingSymbol(src, i)})
		}
	}
}

// isOfflineScriptPath 判断是否为允许同步 API 的离线构建脚本。
func isOfflineScriptPath(rel string) bool {
	lower := strings.ToLower(filepath.ToSlash(rel))
	parts := strings.Split(lower, "/")
	for _, p := range parts {
		switch p {
		case "scripts", "script", "tools", "build", "bin", "config", "configs":
			return true
		}
	}
	base := filepath.Base(lower)
	return strings.Contains(base, ".config.") || strings.HasSuffix(base, ".test.js")
}

// runNodeSyncAPI 实现 YF-NODE-002。
func runNodeSyncAPI(src *jsSource, rel string, baseLine int, ruleID string, res *engineResult) {
	if isOfflineScriptPath(rel) {
		return
	}
	syncNames := map[string]bool{
		"readFileSync": true, "writeFileSync": true, "appendFileSync": true, "readdirSync": true,
		"statSync": true, "lstatSync": true, "mkdirSync": true, "rmSync": true, "rmdirSync": true,
		"unlinkSync": true, "existsSync": true, "copyFileSync": true, "renameSync": true,
		"execSync": true, "spawnSync": true, "execFileSync": true,
	}
	for _, call := range findJSCalls(src.Tokens) {
		if syncNames[call.Name] {
			t := src.Tokens[call.NameIdx]
			res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: t.Line + baseLine - 1, Column: t.Col, Symbol: jsEnclosingSymbol(src, call.NameIdx)})
		}
	}
}

// runNodeLockfileInstall 实现 YF-NODE-003。
func runNodeLockfileInstall(root string, matched []config.File, pr planRule, res *engineResult) {
	ruleID := pr.Rule.ID
	data, exists, err := safeReadRootFile(root, "package.json")
	if err != nil {
		res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: "package.json", Message: err.Error()})
		return
	}
	if !exists {
		return
	}
	var pkg map[string]any
	if err := json.Unmarshal(data, &pkg); err != nil {
		res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: "package.json", Message: "package.json 解析失败: " + err.Error()})
		return
	}
	pm := ""
	if s, ok := pkg["packageManager"].(string); ok {
		if idx := strings.IndexByte(s, '@'); idx > 0 {
			pm = strings.ToLower(s[:idx])
		} else {
			pm = strings.ToLower(s)
		}
	}
	lockPresent := map[string]bool{}
	for _, lock := range []struct{ name, mgr string }{
		{"pnpm-lock.yaml", "pnpm"}, {"package-lock.json", "npm"}, {"yarn.lock", "yarn"}, {"bun.lockb", "bun"},
	} {
		if _, ok, _ := safeReadRootFile(root, lock.name); ok {
			lockPresent[lock.mgr] = true
		}
	}
	add := func(rel string, line, col int) {
		res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: line, Column: col})
	}
	var managers []string
	for m := range lockPresent {
		managers = append(managers, m)
	}
	sort.Strings(managers)
	if len(managers) > 1 {
		add("package.json", 1, 1)
	}
	effectivePM := pm
	if effectivePM == "" && len(managers) == 1 {
		effectivePM = managers[0]
	}
	hasDeps := false
	for _, sec := range []string{"dependencies", "devDependencies"} {
		if m, ok := pkg[sec].(map[string]any); ok && len(m) > 0 {
			hasDeps = true
		}
	}
	if hasDeps && effectivePM != "" && !lockPresent[effectivePM] {
		line, col := lineOfSubstring(data, "dependencies")
		add("package.json", line, col)
	}
	// 检查 scripts 中的安装命令。
	if scripts, ok := pkg["scripts"].(map[string]any); ok {
		names := make([]string, 0, len(scripts))
		for n := range scripts {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			cmd, _ := scripts[n].(string)
			if badInstallCommand(cmd, effectivePM) {
				line, col := lineOfSubstring(data, `"`+n+`"`)
				add("package.json", line, col)
			}
		}
	}
	// 检查 CI 与构建脚本中的安装命令。
	for _, f := range matched {
		lower := strings.ToLower(filepath.ToSlash(f.Rel))
		base := filepath.Base(lower)
		if !(strings.HasPrefix(lower, ".github/workflows/") || strings.HasPrefix(lower, ".gitea/workflows/") ||
			base == "dockerfile" || base == "makefile" || strings.HasPrefix(lower, "scripts/")) {
			continue
		}
		fdata, ok, rerr := safeReadRootFile(root, f.Rel)
		if rerr != nil || !ok {
			continue
		}
		for i, line := range strings.Split(string(fdata), "\n") {
			if badInstallCommand(line, effectivePM) {
				add(f.Rel, i+1, 1)
			}
		}
	}
}

// badInstallCommand 判断安装命令是否未使用冻结锁文件或混用包管理器。
func badInstallCommand(cmd, pm string) bool {
	lower := strings.ToLower(cmd)
	hasInstall := strings.Contains(lower, " install")
	if !hasInstall && !strings.Contains(lower, "pnpm i ") && !strings.Contains(lower, "npm i ") {
		return false
	}
	if strings.Contains(lower, "--frozen-lockfile") || strings.Contains(lower, "npm ci") || strings.Contains(lower, "pnpm install --frozen-lockfile") {
		return false
	}
	if pm == "pnpm" && (strings.Contains(lower, "npm install") || strings.Contains(lower, "yarn install")) {
		return true
	}
	if pm == "npm" && strings.Contains(lower, "pnpm install") {
		return true
	}
	return strings.Contains(lower, " install")
}

// ensure unused imports in incremental implementations are referenced.
var (
	_ = strconv.Itoa
	_ = os.ReadDir
)

// 仅匹配直接调用的词法名称，不推断别名或对象身份。
var directJSSymbol = regexp.MustCompile(`^[a-zA-Z_$][a-zA-Z0-9_$]*(\.[a-zA-Z_$][a-zA-Z0-9_$]*)?$`)
