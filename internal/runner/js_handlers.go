// 本文件实现 JS/TS/Web/React 规则在 jsengine.go 中引用的检测函数。
package runner

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/report"
)

// runTSPromiseRule 实现 YF-TS-006。
func runTSPromiseRule(src *jsSource, rel string, baseLine int, ruleID string, res *engineResult) {
	tokens := src.Tokens
	asyncFuncs := map[string]bool{}
	for i := 0; i < len(tokens); i++ {
		if tokens[i].Kind == jsTokIdent && tokens[i].Lit == "async" {
			if i+2 < len(tokens) && tokens[i+1].Kind == jsTokIdent && tokens[i+1].Lit == "function" && tokens[i+2].Kind == jsTokIdent {
				asyncFuncs[tokens[i+2].Lit] = true
			}
			if i+3 < len(tokens) && tokens[i+1].Kind == jsTokIdent && tokens[i+2].Kind == jsTokPunct && tokens[i+2].Lit == "=" &&
				tokens[i+3].Kind == jsTokIdent && tokens[i+3].Lit == "async" {
				asyncFuncs[tokens[i+1].Lit] = true
			}
			if i+2 < len(tokens) && tokens[i+1].Kind == jsTokIdent && tokens[i+2].Kind == jsTokPunct && tokens[i+2].Lit == "(" {
				asyncFuncs[tokens[i+1].Lit] = true
			}
		}
	}
	knownPromise := map[string]bool{"fetch": true}
	calls := findJSCalls(tokens)
	for _, call := range calls {
		isAsync := asyncFuncs[call.Name] || knownPromise[call.Name]
		if !isAsync {
			continue
		}
		if len(call.Args) > 0 {
			a := call.Args[0]
			if a.Start < a.End && tokens[a.Start].Kind == jsTokIdent && tokens[a.Start].Lit == "async" {
				switch call.Name {
				case "forEach", "map", "filter", "reduce", "some", "every", "sort", "find":
					t := tokens[call.NameIdx]
					res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: t.Line + baseLine - 1, Column: t.Col, Symbol: jsEnclosingSymbol(src, call.NameIdx)})
					continue
				}
			}
		}
		safe := false
		for k := call.NameIdx - 1; k >= 0 && k >= call.NameIdx-3; k-- {
			t := tokens[k]
			if t.Kind == jsTokIdent && (t.Lit == "await" || t.Lit == "return") {
				safe = true
				break
			}
			if t.Kind == jsTokPunct && (t.Lit == "=" || t.Lit == ":" || t.Lit == "," || t.Lit == "(" || t.Lit == "[" || t.Lit == "=>") {
				safe = true
				break
			}
		}
		next := call.RParen + 1
		if next < len(tokens) && tokens[next].Kind == jsTokPunct && tokens[next].Lit == "." {
			if next+1 < len(tokens) && tokens[next+1].Kind == jsTokIdent {
				switch tokens[next+1].Lit {
				case "then", "catch", "finally":
					safe = true
				}
			}
		}
		if !safe {
			t := tokens[call.NameIdx]
			res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: t.Line + baseLine - 1, Column: t.Col, Symbol: jsEnclosingSymbol(src, call.NameIdx)})
		}
	}
}

// runJSDynamicCode 实现 YF-JS-001。
func runJSDynamicCode(src *jsSource, rel string, baseLine int, ruleID string, res *engineResult) {
	tokens := src.Tokens
	calls := findJSCalls(tokens)
	for _, call := range calls {
		flag := false
		if call.Name == "eval" && call.Receiver == "" {
			flag = true
		}
		if call.Name == "Function" && call.Receiver == "" && len(call.Args) > 0 {
			first := tokens[call.Args[0].Start]
			if first.Kind == jsTokString || first.Kind == jsTokTemplate {
				flag = true
			}
		}
		if call.Name == "setTimeout" || call.Name == "setInterval" {
			if len(call.Args) > 0 {
				a := call.Args[0]
				if a.Start < a.End && (tokens[a.Start].Kind == jsTokString || tokens[a.Start].Kind == jsTokTemplate) {
					flag = true
				}
			}
		}
		if call.Name == "execScript" {
			flag = true
		}
		if flag {
			t := tokens[call.NameIdx]
			res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: t.Line + baseLine - 1, Column: t.Col, Symbol: jsEnclosingSymbol(src, call.NameIdx)})
		}
	}
}

// runWebSecretExposure 实现 YF-WEB-002。
func runWebSecretExposure(root string, matched []config.File, pr planRule, res *engineResult) {
	ruleID := pr.Rule.ID
	sensitive := regexp.MustCompile(`(?i)(secret|token|password|passwd|private|credential|api[_-]?key)`)
	clientPrefix := regexp.MustCompile(`^(VITE_|NEXT_PUBLIC_|REACT_APP_|PUBLIC_|NUXT_PUBLIC_|EXPO_PUBLIC_)`)
	scanEnv := func(rel string, data []byte) {
		for i, line := range strings.Split(string(data), "\n") {
			t := strings.TrimSpace(line)
			if t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			key := t
			if eq := strings.IndexByte(t, '='); eq >= 0 {
				key = strings.TrimSpace(t[:eq])
			}
			if clientPrefix.MatchString(key) && sensitive.MatchString(key) {
				res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: i + 1, Column: 1})
			}
		}
	}
	if entries, err := os.ReadDir(root); err == nil {
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasPrefix(name, ".env") {
				continue
			}
			data, exists, rerr := safeReadRootFile(root, name)
			if rerr != nil {
				res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: name, Message: rerr.Error()})
				continue
			}
			if exists {
				scanEnv(name, data)
			}
		}
	}
	for _, f := range matched {
		ext := strings.ToLower(filepath.Ext(f.Rel))
		isEnv := strings.HasPrefix(filepath.Base(f.Rel), ".env")
		if !isEnv && ext != ".js" && ext != ".jsx" && ext != ".mjs" && ext != ".cjs" && ext != ".ts" && ext != ".tsx" && ext != ".vue" {
			continue
		}
		data, exists, rerr := safeReadRootFile(root, f.Rel)
		if rerr != nil || !exists {
			continue
		}
		if isEnv {
			scanEnv(f.Rel, data)
			continue
		}
		sections := []vueScriptSection{{Content: data}}
		if ext == ".vue" {
			sections = vueScriptSections(data)
		}
		for _, sec := range sections {
			js := newJSSource(sec.Content)
			for _, tok := range js.Tokens {
				if tok.Kind == jsTokIdent && clientPrefix.MatchString(tok.Lit) && sensitive.MatchString(tok.Lit) {
					line := tok.Line
					if sec.Start > 0 {
						line += strings.Count(string(data[:sec.Start]), "\n")
					}
					res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: f.Rel, Line: line, Column: tok.Col})
				}
			}
		}
	}
}

// runLifecycleRule 实现 YF-WEB-003 资源清理检查。
func runLifecycleRule(src *jsSource, rel string, baseLine int, ruleID string, res *engineResult) {
	tokens := src.Tokens
	starts := map[string]bool{"addEventListener": true, "setInterval": true, "setTimeout": true, "subscribe": true, "WebSocket": true, "EventSource": true}
	cleanupNames := map[string]bool{"removeEventListener": true, "clearInterval": true, "clearTimeout": true, "unsubscribe": true, "close": true, "disconnect": true, "onUnmounted": true, "onBeforeUnmount": true}
	hasCleanup := false
	var startIdx []int
	for i, tok := range tokens {
		if tok.Kind != jsTokIdent {
			continue
		}
		if cleanupNames[tok.Lit] {
			hasCleanup = true
		}
		if starts[tok.Lit] {
			if tok.Lit == "WebSocket" || tok.Lit == "EventSource" {
				if i > 0 && tokens[i-1].Kind == jsTokIdent && tokens[i-1].Lit == "new" {
					startIdx = append(startIdx, i)
				}
				continue
			}
			if i+1 < len(tokens) && tokens[i+1].Kind == jsTokPunct && tokens[i+1].Lit == "(" {
				if i > 0 && tokens[i-1].Kind == jsTokIdent && (tokens[i-1].Lit == "function" || tokens[i-1].Lit == "async") {
					continue
				}
				startIdx = append(startIdx, i)
			}
		}
	}
	if hasCleanup {
		return
	}
	for _, idx := range startIdx {
		t := tokens[idx]
		res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: t.Line + baseLine - 1, Column: t.Col, Symbol: jsEnclosingSymbol(src, idx)})
	}
}

// runReactHooksRule 实现 YF-REACT-001。
func runReactHooksRule(src *jsSource, rel string, baseLine int, ruleID string, res *engineResult) {
	tokens := src.Tokens
	hookRe := regexp.MustCompile(`^use[A-Z]`)
	type blockRange struct{ open, close int }
	var conditional []blockRange
	for i := 0; i+1 < len(tokens); i++ {
		if tokens[i].Kind == jsTokIdent {
			switch tokens[i].Lit {
			case "if", "for", "while", "switch", "catch":
				j := i + 1
				for j < len(tokens) && !(tokens[j].Kind == jsTokPunct && tokens[j].Lit == "{") {
					if tokens[j].Kind == jsTokPunct && tokens[j].Lit == ";" {
						break
					}
					j++
				}
				if j < len(tokens) && tokens[j].Kind == jsTokPunct && tokens[j].Lit == "{" {
					close := matchJSPair(tokens, j)
					if close > j {
						conditional = append(conditional, blockRange{j, close})
					}
				}
			}
		}
	}
	inConditional := func(idx int) bool {
		for _, r := range conditional {
			if r.open < idx && idx < r.close {
				return true
			}
		}
		return false
	}
	for _, call := range findJSCalls(tokens) {
		if hookRe.MatchString(call.Name) && inConditional(call.NameIdx) {
			t := tokens[call.NameIdx]
			res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: t.Line + baseLine - 1, Column: t.Col, Symbol: jsEnclosingSymbol(src, call.NameIdx)})
		}
		if call.Name == "useEffect" {
			report := false
			if len(call.Args) == 0 {
				report = true
			} else {
				first := call.Args[0]
				if first.Start < first.End && tokens[first.Start].Kind == jsTokIdent && tokens[first.Start].Lit == "async" {
					report = true
				}
				if len(call.Args) < 2 {
					report = true
				}
			}
			if report {
				t := tokens[call.NameIdx]
				res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: t.Line + baseLine - 1, Column: t.Col, Symbol: jsEnclosingSymbol(src, call.NameIdx)})
			}
		}
	}
}

// runReactKeysRule 实现 YF-REACT-003。
func runReactKeysRule(src *jsSource, rel string, baseLine int, ruleID string, res *engineResult) {
	tokens := src.Tokens
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		if t.Kind != jsTokIdent || t.Lit != "key" {
			continue
		}
		j := i + 1
		if j >= len(tokens) || tokens[j].Kind != jsTokPunct || (tokens[j].Lit != "=" && tokens[j].Lit != ":") {
			continue
		}
		end := j + 1
		startExpr := end
		if startExpr < len(tokens) && tokens[startExpr].Kind == jsTokPunct && tokens[startExpr].Lit == "{" {
			close := matchJSPair(tokens, startExpr)
			if close > startExpr {
				end = close
				startExpr++
			}
		}
		bad := false
		for k := startExpr; k < end && k < len(tokens); k++ {
			if tokens[k].Kind == jsTokIdent {
				switch tokens[k].Lit {
				case "index", "idx", "i":
					bad = true
				case "Math":
					if k+2 < len(tokens) && tokens[k+1].Lit == "." && tokens[k+2].Lit == "random" {
						bad = true
					}
				case "random":
					if k >= 2 && tokens[k-1].Lit == "." && tokens[k-2].Lit == "Math" {
						bad = true
					}
				}
			}
		}
		if bad {
			res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: t.Line + baseLine - 1, Column: t.Col, Symbol: jsEnclosingSymbol(src, i)})
		}
	}
	for _, call := range findJSCalls(tokens) {
		if call.Name != "useEffect" || len(call.Args) == 0 {
			continue
		}
		a := call.Args[0]
		bodyOpen := -1
		for k := a.Start; k < a.End; k++ {
			if tokens[k].Kind == jsTokPunct && tokens[k].Lit == "{" {
				bodyOpen = k
				break
			}
		}
		if bodyOpen < 0 {
			continue
		}
		bodyClose := matchJSPair(tokens, bodyOpen)
		if bodyClose < 0 {
			continue
		}
		innerCalls := findJSCalls(tokens[bodyOpen : bodyClose+1])
		for _, ic := range innerCalls {
			if !regexp.MustCompile(`^set[A-Z]`).MatchString(ic.Name) {
				continue
			}
			absIdx := bodyOpen + ic.NameIdx
			nested := false
			for k := bodyOpen + 1; k < absIdx; k++ {
				if tokens[k].Kind == jsTokIdent && tokens[k].Lit == "function" {
					nested = true
					break
				}
				if tokens[k].Kind == jsTokPunct && tokens[k].Lit == "=>" {
					nested = true
					break
				}
			}
			if nested {
				continue
			}
			t := tokens[absIdx]
			res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: t.Line + baseLine - 1, Column: t.Col, Symbol: jsEnclosingSymbol(src, absIdx)})
		}
	}
}
