// 本文件实现 YF-BASE 项目级与跨语言基础策略检查器。
package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/factsproto"
	"github.com/YoFut/Standards/internal/report"
)

// engineResult 表示单个引擎的诊断、故障与工具信息。
type engineResult struct {
	Diags         []rawEngineDiag
	Failures      []report.Failure
	Tools         []report.Tool
	NotApplicable map[string]string
	Evidence      []report.Evidence
	Capabilities  []report.Capability
	Resolution    []report.ResolutionEntry
	Executions    []report.Execution
	// Facts 是引擎产出的统一事实协议记录（如 Go 语义事实）。
	Facts *factsproto.Facts
}

// analyzeBase 执行 base.policy 引擎的基础策略规则。
func analyzeBase(ctx context.Context, root string, opt Options, matched []config.File, rules []planRule) engineResult {
	var res engineResult
	byCheck := map[string]planRule{}
	for _, pr := range rules {
		byCheck[pr.Rule.Check] = pr
	}
	addDiag := func(ruleID, rel string, line, col int, symbol string) {
		res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: line, Column: col, Symbol: symbol})
	}
	if pr, ok := byCheck["base.tool-lock"]; ok {
		runBaseToolLock(root, pr, &res)
	}
	if pr, ok := byCheck["base.suppression"]; ok {
		runBaseSuppression(root, matched, pr, &res)
	}
	if pr, ok := byCheck["base.test-reachable"]; ok {
		runBaseTestReachable(root, matched, pr, &res)
	}
	if pr, ok := byCheck["base.sensitive-output"]; ok {
		runBaseSensitiveOutput(root, matched, pr, &res)
	}
	if pr, ok := byCheck["base.tls-verification"]; ok {
		runBaseTLSVerification(root, matched, pr, &res)
	}
	_ = ctx
	_ = addDiag
	return res
}

// safeReadRootFile 读取项目根内固定文件，拒绝符号链接或目录。
func safeReadRootFile(root, rel string) ([]byte, bool, error) {
	path := filepath.Join(root, filepath.FromSlash(rel))
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("读取 %s 失败: %w", rel, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, false, fmt.Errorf("拒绝读取指向链接的文件: %s", rel)
	}
	if info.IsDir() {
		return nil, false, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false, fmt.Errorf("读取 %s 失败: %w", rel, err)
	}
	return data, true, nil
}

// lineOfSubstring 返回子串首次出现所在行号与列号（1 起始）。
func lineOfSubstring(data []byte, sub string) (int, int) {
	idx := strings.Index(string(data), sub)
	if idx < 0 {
		return 1, 1
	}
	line := 1 + strings.Count(string(data[:idx]), "\n")
	lineStart := strings.LastIndex(string(data[:idx]), "\n") + 1
	return line, idx - lineStart + 1
}

// runBaseToolLock 实现 YF-BASE-001：依赖清单锁文件与可疑版本检查。
func runBaseToolLock(root string, pr planRule, res *engineResult) {
	ruleID := pr.Rule.ID
	add := func(rel string, line, col int) {
		res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: line, Column: col})
	}
	if data, exists, err := safeReadRootFile(root, "go.mod"); err != nil {
		res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: "go.mod", Message: err.Error()})
	} else if exists {
		hasRequire := regexp.MustCompile(`(?m)^\s*require\b`).Match(data)
		if hasRequire {
			if _, sumExists, err := safeReadRootFile(root, "go.sum"); err != nil || !sumExists {
				line, col := lineOfSubstring(data, "require")
				add("go.mod", line, col)
			}
		}
	}
	if data, exists, err := safeReadRootFile(root, "package.json"); err != nil {
		res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: "package.json", Message: err.Error()})
	} else if exists {
		var pkg map[string]any
		if err := json.Unmarshal(data, &pkg); err != nil {
			res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: "package.json", Message: "package.json 解析失败: " + err.Error()})
		} else {
			deps := map[string]string{}
			for _, sec := range []string{"dependencies", "devDependencies"} {
				if raw, ok := pkg[sec].(map[string]any); ok {
					for name, v := range raw {
						if s, ok := v.(string); ok {
							deps[name] = s
						}
					}
				}
			}
			if len(deps) > 0 {
				hasLock := false
				for _, lock := range []string{"package-lock.json", "pnpm-lock.yaml", "yarn.lock", "bun.lockb"} {
					if _, ok, _ := safeReadRootFile(root, lock); ok {
						hasLock = true
						break
					}
				}
				if !hasLock {
					line, col := lineOfSubstring(data, "dependencies")
					add("package.json", line, col)
				}
				keys := make([]string, 0, len(deps))
				for k := range deps {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, name := range keys {
					v := strings.TrimSpace(deps[name])
					if v == "" || v == "*" || strings.EqualFold(v, "latest") {
						line, col := lineOfSubstring(data, `"`+name+`"`)
						add("package.json", line, col)
					}
				}
			}
		}
	}
	if data, exists, err := safeReadRootFile(root, "Cargo.toml"); err != nil {
		res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: "Cargo.toml", Message: err.Error()})
	} else if exists {
		lines := strings.Split(string(data), "\n")
		inDeps := false
		depLine := 0
		hasDeps := false
		for i, line := range lines {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, "[") {
				inDeps = t == "[dependencies]" || strings.HasSuffix(t, ".dependencies]")
				continue
			}
			if inDeps && t != "" && !strings.HasPrefix(t, "#") {
				hasDeps = true
				if depLine == 0 {
					depLine = i + 1
				}
				if strings.Contains(t, `"*"`) {
					add("Cargo.toml", i+1, 1)
				}
			}
		}
		if hasDeps {
			if _, lockExists, _ := safeReadRootFile(root, "Cargo.lock"); !lockExists {
				add("Cargo.toml", depLine, 1)
			}
		}
	}
	if data, exists, err := safeReadRootFile(root, "requirements.txt"); err != nil {
		res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: "requirements.txt", Message: err.Error()})
	} else if exists {
		for i, line := range strings.Split(string(data), "\n") {
			t := strings.TrimSpace(line)
			if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "-") {
				continue
			}
			if !strings.Contains(t, "==") && !strings.Contains(t, "@") {
				add("requirements.txt", i+1, 1)
			}
		}
	}
}

// ruleIDInText 判断文本是否含规则编号。
var inlineRuleIDPattern = regexp.MustCompile(`\b[A-Z]{2,16}-[A-Z]+-[0-9]{3}\b`)

// hasSuppressionReason 判断文本是否含规则编号与理由。
func hasSuppressionReason(text string) bool {
	if !inlineRuleIDPattern.MatchString(text) {
		return false
	}
	lower := strings.ToLower(text)
	return strings.Contains(lower, "reason") || strings.Contains(lower, "cause") ||
		strings.Contains(text, "原因") || strings.Contains(text, "理由") || strings.Contains(text, "因:")
}

// runBaseSuppression 实现 YF-BASE-002：无规则编号或无理由的全局禁用指令。
func runBaseSuppression(root string, matched []config.File, pr planRule, res *engineResult) {
	ruleID := pr.Rule.ID
	add := func(rel string, line, col int) {
		res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: line, Column: col})
	}
	// 编译参数与构建配置中的全局禁用。
	buildFiles := []string{"Makefile", "makefile", "GNUmakefile", "CMakeLists.txt"}
	for _, rel := range buildFiles {
		data, exists, err := safeReadRootFile(root, rel)
		if err != nil {
			res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: rel, Message: err.Error()})
			continue
		}
		if !exists {
			continue
		}
		for i, line := range strings.Split(string(data), "\n") {
			trim := strings.TrimSpace(line)
			if strings.HasPrefix(trim, "#") {
				continue
			}
			flag := regexp.MustCompile(`(^|\s)-w(\s|$)`).MatchString(line) || regexp.MustCompile(`(^|\s)-Wno-[A-Za-z0-9_-]+`).MatchString(line)
			if flag && !hasSuppressionReason(line) {
				add(filepath.ToSlash(rel), i+1, 1)
			}
		}
	}
	for _, f := range matched {
		ext := strings.ToLower(filepath.Ext(f.Rel))
		data, exists, err := safeReadRootFile(root, f.Rel)
		if err != nil {
			res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: f.Rel, Message: err.Error()})
			continue
		}
		if !exists {
			continue
		}
		switch ext {
		case ".go":
			fset := token.NewFileSet()
			file, perr := parser.ParseFile(fset, f.Rel, data, parser.ParseComments)
			if perr != nil {
				continue
			}
			for _, cg := range file.Comments {
				for _, c := range cg.List {
					if isSuppressionComment(c.Text) && !hasSuppressionReason(c.Text) {
						pos := fset.Position(c.Pos())
						add(f.Rel, pos.Line, pos.Column)
					}
				}
			}
		case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx":
			js := newJSSource(data)
			for _, c := range js.Comments {
				if isSuppressionComment(c.Text) && !hasSuppressionReason(c.Text) {
					add(f.Rel, c.Line, c.Col)
				}
			}
		case ".vue":
			for _, sec := range vueScriptSections(data) {
				js := newJSSource(sec.Content)
				baseLine := strings.Count(string(data[:sec.Start]), "\n")
				for _, c := range js.Comments {
					if isSuppressionComment(c.Text) && !hasSuppressionReason(c.Text) {
						add(f.Rel, c.Line+baseLine, c.Col)
					}
				}
			}
		case ".c", ".cc", ".cpp", ".cxx", ".h", ".hpp", ".rs":
			for i, line := range strings.Split(string(data), "\n") {
				trim := strings.TrimSpace(line)
				if isSuppressionLine(trim) && !hasSuppressionReason(line) {
					add(f.Rel, i+1, 1)
				}
			}
		}
	}
}

// isSuppressionComment 判断注释文本是否为全局禁用指令。
func isSuppressionComment(text string) bool {
	lower := strings.ToLower(text)
	for _, key := range []string{"nolint", "lint:ignore", "eslint-disable", "@ts-ignore", "@ts-nocheck", "oxlint-disable", "ts-expect-error"} {
		if strings.Contains(lower, key) {
			return true
		}
	}
	return false
}

// isSuppressionLine 判断单行是否为编译或源码禁用指令。
func isSuppressionLine(trimmed string) bool {
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "pragma gcc diagnostic ignored") {
		return true
	}
	if strings.Contains(lower, "nolint") || strings.Contains(lower, "#![allow") {
		return true
	}
	return false
}

// suspiciousRouteSegment 判断路径是否指向测试、实验或压测入口。
func suspiciousRoutePath(p string) bool {
	lower := strings.ToLower(p)
	parts := strings.FieldsFunc(lower, func(r rune) bool { return r == '/' || r == '-' || r == '_' })
	for _, seg := range parts {
		switch seg {
		case "test", "tests", "testing", "debug", "dev", "devlab", "acceptance", "stress", "loadtest", "bench", "benchmark", "experiment", "experimental", "probe":
			return true
		}
	}
	return false
}

// runBaseTestReachable 实现 YF-BASE-004：生产可达路由引入测试或实验入口。
func runBaseTestReachable(root string, matched []config.File, pr planRule, res *engineResult) {
	ruleID := pr.Rule.ID
	add := func(rel string, line, col int, symbol string) {
		res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: line, Column: col, Symbol: symbol})
	}
	routeFuncs := map[string]bool{
		"Handle": true, "HandleFunc": true, "GET": true, "POST": true, "PUT": true, "DELETE": true,
		"PATCH": true, "OPTIONS": true, "Any": true, "Group": true, "Route": true, "Get": true,
		"Post": true, "Put": true, "Delete": true, "Patch": true, "get": true, "post": true,
		"put": true, "del": true, "patch": true, "all": true, "use": true,
	}
	for _, f := range matched {
		lower := strings.ToLower(f.Rel)
		if strings.Contains(lower, ".test.") || strings.Contains(lower, ".spec.") || strings.HasSuffix(lower, "_test.go") {
			continue
		}
		data, exists, err := safeReadRootFile(root, f.Rel)
		if err != nil {
			res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: f.Rel, Message: err.Error()})
			continue
		}
		if !exists {
			continue
		}
		ext := strings.ToLower(filepath.Ext(f.Rel))
		switch ext {
		case ".go":
			fset := token.NewFileSet()
			file, perr := parser.ParseFile(fset, f.Rel, data, 0)
			if perr != nil {
				continue
			}
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				name, _, _ := callName(call)
				if !routeFuncs[name] {
					return true
				}
				for _, arg := range call.Args {
					if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						v := strings.Trim(lit.Value, "`\"")
						if suspiciousRoutePath(v) {
							pos := fset.Position(call.Pos())
							add(f.Rel, pos.Line, pos.Column, "")
							break
						}
					}
				}
				return true
			})
		case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".vue":
			sections := []vueScriptSection{{Content: data}}
			if ext == ".vue" {
				sections = vueScriptSections(data)
			}
			for _, sec := range sections {
				baseLine := 1
				if ext == ".vue" && sec.Start > 0 && sec.Start <= len(data) {
					baseLine = strings.Count(string(data[:sec.Start]), "\n") + 1
				}
				js := newJSSource(sec.Content)
				toks := js.Tokens
				for i := 0; i+2 < len(toks); i++ {
					if toks[i].Kind == jsTokIdent && routeFuncs[toks[i].Lit] && toks[i+1].Kind == jsTokPunct && toks[i+1].Lit == "(" {
						arg := toks[i+2]
						if (arg.Kind == jsTokString || arg.Kind == jsTokTemplate) && suspiciousRoutePath(arg.Lit) {
							line := arg.Line + baseLine - 1
							add(f.Rel, line, arg.Col, jsEnclosingSymbol(js, i))
						}
					}
				}
			}
		}
	}
}

// sensitiveNamePattern 匹配敏感字段名。
var sensitiveNamePattern = regexp.MustCompile(`(?i)(token|password|passwd|secret|api[_-]?key|private[_-]?key|credential|authorization|session[_-]?id|cookie)`)

// runBaseSensitiveOutput 实现 YF-BASE-005：日志直接输出敏感对象。
func runBaseSensitiveOutput(root string, matched []config.File, pr planRule, res *engineResult) {
	ruleID := pr.Rule.ID
	add := func(rel string, line, col int, symbol string) {
		res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: line, Column: col, Symbol: symbol})
	}
	logFuncs := map[string]bool{
		"Print": true, "Printf": true, "Println": true, "Fprint": true, "Fprintf": true, "Fprintln": true,
		"Error": true, "Errorf": true, "Info": true, "Infof": true, "Warn": true, "Warnf": true,
		"Debug": true, "Debugf": true, "Fatal": true, "Fatalf": true,
		"printf": true, "log": true,
	}
	for _, f := range matched {
		if pr.Rule.Scope == "production" && productionTestFile(f.Rel) {
			continue
		}
		data, exists, err := safeReadRootFile(root, f.Rel)
		if err != nil {
			res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: f.Rel, Message: err.Error()})
			continue
		}
		if !exists {
			continue
		}
		ext := strings.ToLower(filepath.Ext(f.Rel))
		switch ext {
		case ".go":
			fset := token.NewFileSet()
			file, perr := parser.ParseFile(fset, f.Rel, data, 0)
			if perr != nil {
				continue
			}
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				name, _, _ := callName(call)
				if !logFuncs[name] {
					return true
				}
				if callHasSensitiveArg(call.Args) {
					pos := fset.Position(call.Pos())
					add(f.Rel, pos.Line, pos.Column, "")
				}
				return true
			})
		case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".vue":
			sections := []vueScriptSection{{Content: data}}
			if ext == ".vue" {
				sections = vueScriptSections(data)
			}
			for _, sec := range sections {
				baseLine := 1
				if ext == ".vue" && sec.Start > 0 && sec.Start <= len(data) {
					baseLine = strings.Count(string(data[:sec.Start]), "\n") + 1
				}
				js := newJSSource(sec.Content)
				toks := js.Tokens
				for i := 0; i < len(toks); i++ {
					if toks[i].Kind != jsTokIdent || !logFuncs[toks[i].Lit] {
						continue
					}
					// console.log / logger.info 等调用。
					if i+1 >= len(toks) || toks[i+1].Kind != jsTokPunct || toks[i+1].Lit != "(" {
						continue
					}
					close := matchJSPair(toks, i+1)
					if close < 0 {
						continue
					}
					for j := i + 2; j < close; j++ {
						if toks[j].Kind == jsTokIdent && sensitiveNamePattern.MatchString(toks[j].Lit) {
							// 排除 redact/mask/sanitize 包装调用后的参数（保守：仍按敏感名报告）。
							add(f.Rel, toks[j].Line+baseLine-1, toks[j].Col, jsEnclosingSymbol(js, i))
							break
						}
					}
				}
			}
		}
	}
}

// callHasSensitiveArg 判断调用参数是否包含敏感标识符或字段选择。
func callHasSensitiveArg(args []ast.Expr) bool {
	for _, arg := range args {
		found := false
		ast.Inspect(arg, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Ident:
				if sensitiveNamePattern.MatchString(x.Name) {
					found = true
				}
			case *ast.SelectorExpr:
				if sensitiveNamePattern.MatchString(x.Sel.Name) {
					found = true
				}
			case *ast.BasicLit:
				if x.Kind == token.STRING && sensitiveNamePattern.MatchString(strings.Trim(x.Value, `"`)) {
					// 格式串仅含字段名时仍属于敏感输出提示。
					if strings.Contains(strings.ToLower(x.Value), "%") {
						found = true
					}
				}
			}
			return !found
		})
		if found {
			return true
		}
	}
	return false
}

// runBaseTLSVerification 实现 YF-BASE-006：正式构建关闭证书链或主机名校验。
func runBaseTLSVerification(root string, matched []config.File, pr planRule, res *engineResult) {
	ruleID := pr.Rule.ID
	add := func(rel string, line, col int) {
		res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: line, Column: col})
	}
	for _, f := range matched {
		data, exists, err := safeReadRootFile(root, f.Rel)
		if err != nil {
			res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: f.Rel, Message: err.Error()})
			continue
		}
		if !exists {
			continue
		}
		ext := strings.ToLower(filepath.Ext(f.Rel))
		switch ext {
		case ".go":
			fset := token.NewFileSet()
			file, perr := parser.ParseFile(fset, f.Rel, data, 0)
			if perr != nil {
				continue
			}
			ast.Inspect(file, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.KeyValueExpr:
					if id, ok := x.Key.(*ast.Ident); ok && id.Name == "InsecureSkipVerify" {
						if lit, ok := x.Value.(*ast.Ident); ok && lit.Name == "true" {
							pos := fset.Position(x.Pos())
							add(f.Rel, pos.Line, pos.Column)
						}
					}
				case *ast.AssignStmt:
					for i, lhs := range x.Lhs {
						if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == "InsecureSkipVerify" && i < len(x.Rhs) {
							if lit, ok := x.Rhs[i].(*ast.Ident); ok && lit.Name == "true" {
								pos := fset.Position(x.Pos())
								add(f.Rel, pos.Line, pos.Column)
							}
						}
					}
				}
				return true
			})
		case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".vue":
			sections := []vueScriptSection{{Content: data}}
			if ext == ".vue" {
				sections = vueScriptSections(data)
			}
			for _, sec := range sections {
				baseLine := 1
				if ext == ".vue" && sec.Start > 0 && sec.Start <= len(data) {
					baseLine = strings.Count(string(data[:sec.Start]), "\n") + 1
				}
				js := newJSSource(sec.Content)
				toks := js.Tokens
				for i := 0; i+2 < len(toks); i++ {
					if toks[i].Kind == jsTokIdent && toks[i].Lit == "rejectUnauthorized" {
						if (toks[i+1].Lit == ":" || toks[i+1].Lit == "=") && toks[i+2].Kind == jsTokIdent && toks[i+2].Lit == "false" {
							add(f.Rel, toks[i].Line+baseLine-1, toks[i].Col)
						}
					}
				}
			}
		default:
			if !isConfigLikeFile(f.Rel) {
				continue
			}
			for i, line := range strings.Split(string(data), "\n") {
				trim := strings.TrimSpace(line)
				if trim == "" || strings.HasPrefix(trim, "#") || strings.HasPrefix(trim, "//") {
					continue
				}
				lower := strings.ToLower(line)
				if strings.Contains(lower, "insecureskipverify: true") || strings.Contains(lower, "insecureskipverify=true") ||
					strings.Contains(lower, "insecureskipverify = true") || strings.Contains(lower, `rejectunauthorized: false`) ||
					strings.Contains(lower, "rejectunauthorized=false") || strings.Contains(lower, "node_tls_reject_unauthorized=0") ||
					strings.Contains(lower, "verify=false") || strings.Contains(lower, "cert_none") || strings.Contains(lower, "--insecure") {
					add(f.Rel, i+1, 1)
				}
			}
		}
	}
}

// isConfigLikeFile 判断是否为配置文件或脚本。
func isConfigLikeFile(rel string) bool {
	lower := strings.ToLower(rel)
	for _, ext := range []string{".py", ".yaml", ".yml", ".json", ".toml", ".ini", ".conf", ".env", ".sh", ".ps1", ".cfg"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	base := filepath.Base(lower)
	return strings.HasPrefix(base, ".env") || base == "dockerfile" || base == "makefile"
}

// 仅匹配工具链约定的测试文件名，不按目录中的 test 子串排除。
func productionTestFile(rel string) bool {
	name := filepath.Base(rel)
	if strings.HasSuffix(name, "_test.go") {
		return true
	}
	switch filepath.Ext(name) {
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".vue":
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		return strings.HasSuffix(stem, ".spec") || strings.HasSuffix(stem, ".test")
	}
	return false
}
