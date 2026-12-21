// 本文件实现 YF-C 与 YF-CPP 规则的词法/结构分析及 GCC 诊断适配。
package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/report"
)

// cToken 表示 C/C++ 词法单元。
type cToken struct {
	Kind string // ident/number/string/punct
	Lit  string
	Line int
	Col  int
}

// lexC 扫描 C/C++ 源码，跳过注释、字符串与字符字面量。
func lexC(src []byte) []cToken {
	var out []cToken
	n := len(src)
	line, col := 1, 1
	i := 0
	advance := func(b byte) {
		if b == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	for i < n {
		b := src[i]
		if b == ' ' || b == '\t' || b == '\r' || b == '\n' || b == '\f' || b == '\v' {
			advance(b)
			i++
			continue
		}
		if b == '/' && i+1 < n && src[i+1] == '/' {
			for i < n && src[i] != '\n' {
				advance(src[i])
				i++
			}
			continue
		}
		if b == '/' && i+1 < n && src[i+1] == '*' {
			advance('/')
			advance('*')
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				advance(src[i])
				i++
			}
			if i+1 < n {
				advance('*')
				advance('/')
				i += 2
			}
			continue
		}
		if b == '"' || b == '\'' {
			quote := b
			startLine, startCol := line, col
			advance(b)
			i++
			var sb strings.Builder
			for i < n {
				c := src[i]
				if c == '\\' && i+1 < n {
					sb.WriteByte(src[i+1])
					advance(c)
					advance(src[i+1])
					i += 2
					continue
				}
				if c == quote {
					advance(c)
					i++
					break
				}
				if c == '\n' {
					break
				}
				sb.WriteByte(c)
				advance(c)
				i++
			}
			out = append(out, cToken{Kind: "string", Lit: sb.String(), Line: startLine, Col: startCol})
			continue
		}
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' {
			startLine, startCol := line, col
			start := i
			for i < n && (isJSIdentPart(src[i])) {
				advance(src[i])
				i++
			}
			out = append(out, cToken{Kind: "ident", Lit: string(src[start:i]), Line: startLine, Col: startCol})
			continue
		}
		if b >= '0' && b <= '9' {
			startLine, startCol := line, col
			start := i
			for i < n && (isJSIdentPart(src[i]) || src[i] == '.') {
				advance(src[i])
				i++
			}
			out = append(out, cToken{Kind: "number", Lit: string(src[start:i]), Line: startLine, Col: startCol})
			continue
		}
		startLine, startCol := line, col
		// 三字符/二字符运算符保持整体（-> :: << >> == != <= >= && || ++ --）。
		matched := ""
		for _, op := range []string{"::", "->", "==", "!=", "<=", ">=", "&&", "||", "++", "--", "<<", ">>", "<<=", ">>=", "+=", "-=", "*=", "/="} {
			if strings.HasPrefix(string(src[i:]), op) {
				matched = op
				break
			}
		}
		if matched != "" {
			for k := 0; k < len(matched); k++ {
				advance(matched[k])
			}
			i += len(matched)
			out = append(out, cToken{Kind: "punct", Lit: matched, Line: startLine, Col: startCol})
			continue
		}
		advance(b)
		i++
		out = append(out, cToken{Kind: "punct", Lit: string(b), Line: startLine, Col: startCol})
	}
	return out
}

// cDeclaredFuncs 返回文件中本地声明的函数与宏名，用于区分标准库同名用户函数。
func cDeclaredFuncs(src []byte, toks []cToken) map[string]bool {
	out := map[string]bool{}
	for i, line := range strings.Split(string(src), "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "#define") {
			fields := strings.Fields(trim)
			if len(fields) >= 2 {
				name := fields[1]
				if idx := strings.IndexByte(name, '('); idx > 0 {
					name = name[:idx]
				}
				if name != "" {
					out[name] = true
				}
			}
		}
		_ = i
	}
	typeKw := map[string]bool{"void": true, "char": true, "int": true, "short": true, "long": true, "float": true, "double": true, "unsigned": true, "signed": true, "size_t": true, "ssize_t": true, "bool": true, "auto": true}
	for i := 0; i+1 < len(toks); i++ {
		if toks[i].Kind != "ident" || toks[i+1].Lit != "(" {
			continue
		}
		// 向前查看声明类型标记。
		decl := false
		for j := i - 1; j >= 0 && j >= i-6; j-- {
			if toks[j].Kind == "ident" && typeKw[toks[j].Lit] {
				decl = true
				break
			}
			if toks[j].Kind == "punct" && (toks[j].Lit == ";" || toks[j].Lit == "{" || toks[j].Lit == "}") {
				break
			}
		}
		if decl {
			out[toks[i].Lit] = true
		}
	}
	return out
}

// isMemberAccess 判断指定标识符前是否为成员访问（. 或 ->）。
func isMemberAccess(toks []cToken, i int) bool {
	if i <= 0 {
		return false
	}
	return toks[i-1].Kind == "punct" && (toks[i-1].Lit == "." || toks[i-1].Lit == "->")
}

// analyzeC 执行 c.ast 引擎的 C/C++ 规则。
func analyzeC(ctx context.Context, root string, opt Options, matched []config.File, rules []planRule) engineResult {
	var res engineResult
	byCheck := map[string]planRule{}
	for _, pr := range rules {
		byCheck[pr.Rule.Check] = pr
	}
	add := func(ruleID, rel string, line, col int) {
		res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: line, Column: col})
	}
	need := func(check string) (planRule, bool) {
		pr, ok := byCheck[check]
		return pr, ok
	}
	var cFiles []config.File
	for _, f := range matched {
		ext := strings.ToLower(filepath.Ext(f.Rel))
		switch ext {
		case ".c", ".cc", ".cpp", ".cxx", ".h", ".hpp", ".hh":
			cFiles = append(cFiles, f)
		}
	}
	var gccFiles []config.File
	for _, f := range cFiles {
		ext := strings.ToLower(filepath.Ext(f.Rel))
		if ext == ".c" || ext == ".cc" || ext == ".cpp" || ext == ".cxx" {
			data, exists, err := safeReadRootFile(root, f.Rel)
			if err != nil || !exists {
				continue
			}
			_ = data
			gccFiles = append(gccFiles, f)
		}
	}

	// GCC 诊断规则：C003/C004/C005。
	if _, ok3 := need("c.dynamic-stack"); ok3 || func() bool { _, ok4 := need("c.format-return"); _, ok5 := need("c.conversion"); return ok4 || ok5 }() {
		ruleC3, _ := need("c.dynamic-stack")
		ruleC4, ok4 := need("c.format-return")
		ruleC5, ok5 := need("c.conversion")
		tool, toolErr := ProbeTools(map[string]bool{"gcc": true})
		if toolErr != nil {
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: toolErr.Error()})
		} else {
			res.Tools = append(res.Tools, report.Tool{Name: "gcc", Version: tool[0].Version, Digest: tool[0].Digest})
			for _, f := range gccFiles {
				args := []string{"-fsyntax-only", "-Wvla", "-Wformat=2", "-Wformat-security", "-Wreturn-type", "-Wreturn-local-addr",
					"-Wconversion", "-Wsign-conversion", "-Wdouble-promotion"}
				ext := strings.ToLower(filepath.Ext(f.Rel))
				compiler := "gcc"
				if ext == ".cc" || ext == ".cpp" || ext == ".cxx" {
					compiler = "g++"
				}
				if compiler == "g++" {
					// 记录 g++ 作为同一工具链时的版本。
					if info, err := probeExternalTool("gcc"); err == nil {
						_ = info
					}
				}
				runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
				cmd := exec.CommandContext(runCtx, compiler, append(args, f.Rel)...)
				cmd.Dir = root
				out, runErr := cmd.CombinedOutput()
				cancel()
				diags := parseGCCDiagnostics(string(out), f.Rel)
				for _, d := range diags {
					switch {
					case d.option == "-Wvla":
						if ok3 {
							add(ruleC3.Rule.ID, d.path, d.line, d.col)
						}
					case strings.HasPrefix(d.option, "-Wformat") || d.option == "-Wreturn-type" || d.option == "-Wreturn-local-addr":
						if ok4 {
							add(ruleC4.Rule.ID, d.path, d.line, d.col)
						}
					case d.option == "-Wconversion" || d.option == "-Wsign-conversion" || d.option == "-Wdouble-promotion":
						if ok5 {
							add(ruleC5.Rule.ID, d.path, d.line, d.col)
						}
					}
				}
				if runErr != nil {
					// 只有真实 error 级别编译失败才构成工具/编译故障；warnings 不触发。
					hasError := false
					for _, d := range diags {
						if d.severity == "error" {
							hasError = true
							res.Failures = append(res.Failures, report.Failure{Kind: "tool", Path: d.path, Message: fmt.Sprintf("原生编译失败 %s:%d:%d: %s", d.path, d.line, d.col, d.message)})
						}
					}
					if !hasError {
						res.Failures = append(res.Failures, report.Failure{Kind: "tool", Path: f.Rel, Message: "编译器执行失败: " + truncateText(string(out), 300)})
					}
				}
			}
		}
	}

	// 词法/结构规则。
	for _, f := range cFiles {
		data, exists, err := safeReadRootFile(root, f.Rel)
		if err != nil {
			res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: f.Rel, Message: err.Error()})
			continue
		}
		if !exists {
			continue
		}
		toks := lexC(data)
		declared := cDeclaredFuncs(data, toks)
		ext := strings.ToLower(filepath.Ext(f.Rel))
		isCpp := ext == ".cc" || ext == ".cpp" || ext == ".cxx" || ext == ".hpp" || ext == ".hh"
		// C001 / C002 调用检查。
		unsafeSet := map[string]bool{"gets": true, "strcpy": true, "strcat": true, "sprintf": true, "vsprintf": true}
		parseSet := map[string]bool{"atoi": true, "atol": true, "atoll": true, "atof": true, "strtok": true}
		for i := 0; i+1 < len(toks); i++ {
			if toks[i].Kind != "ident" || toks[i+1].Lit != "(" || isMemberAccess(toks, i) || declared[toks[i].Lit] {
				continue
			}
			if pr, ok := need("c.unsafe-stdlib"); ok && unsafeSet[toks[i].Lit] {
				add(pr.Rule.ID, f.Rel, toks[i].Line, toks[i].Col)
			}
			if pr, ok := need("c.protocol-parse"); ok && parseSet[toks[i].Lit] {
				add(pr.Rule.ID, f.Rel, toks[i].Line, toks[i].Col)
			}
		}
		// C003 alloca 调用。
		if pr, ok := need("c.dynamic-stack"); ok {
			for i := 0; i+1 < len(toks); i++ {
				if toks[i].Kind == "ident" && toks[i].Lit == "alloca" && toks[i+1].Lit == "(" && !isMemberAccess(toks, i) && !declared["alloca"] {
					add(pr.Rule.ID, f.Rel, toks[i].Line, toks[i].Col)
				}
			}
		}
		// C006 冻结协议结构位域/平台宽度。
		if pr, ok := need("c.frozen-protocol-wire"); ok {
			protoRe := regexp.MustCompile(`(?i)(frame|packet|message|wire|protocol|record)`)
			for i := 0; i+2 < len(toks); i++ {
				if toks[i].Kind == "ident" && (toks[i].Lit == "struct" || toks[i].Lit == "class") &&
					toks[i+1].Kind == "ident" && protoRe.MatchString(toks[i+1].Lit) {
					brace := -1
					for j := i + 2; j < len(toks) && j < i+6; j++ {
						if toks[j].Lit == "{" {
							brace = j
							break
						}
					}
					if brace < 0 {
						continue
					}
					depth := 0
					end := -1
					for j := brace; j < len(toks); j++ {
						if toks[j].Lit == "{" {
							depth++
						} else if toks[j].Lit == "}" {
							depth--
							if depth == 0 {
								end = j
								break
							}
						}
					}
					if end < 0 {
						continue
					}
					depth = 0
					for j := brace + 1; j < end; j++ {
						if toks[j].Lit == "{" {
							depth++
							continue
						}
						if toks[j].Lit == "}" {
							depth--
							continue
						}
						if depth != 0 {
							continue
						}
						if toks[j].Kind == "ident" && (toks[j].Lit == "int" || toks[j].Lit == "long" || toks[j].Lit == "short" || toks[j].Lit == "unsigned") {
							// 排除宽化限定组合中后续仍含 int 的简单判断：直接报告平台宽度字段。
							add(pr.Rule.ID, f.Rel, toks[j].Line, toks[j].Col)
						}
						if toks[j].Lit == ":" && toks[j+1].Kind == "number" {
							add(pr.Rule.ID, f.Rel, toks[j].Line, toks[j].Col)
						}
					}
				}
			}
		}
		if isCpp {
			// CPP001 异常与 RTTI。
			if pr, ok := need("cpp.exceptions-rtti"); ok {
				for i, t := range toks {
					if t.Kind == "ident" && (t.Lit == "throw" || t.Lit == "try" || t.Lit == "catch" || t.Lit == "typeid" || t.Lit == "dynamic_cast") {
						if isMemberAccess(toks, i) {
							continue
						}
						add(pr.Rule.ID, f.Rel, t.Line, t.Col)
					}
				}
			}
			// CPP002 危险转换（适配层豁免）。
			if pr, ok := need("cpp.unchecked-cast"); ok {
				lowerPath := strings.ToLower(filepath.ToSlash(f.Rel))
				adapter := false
				for _, seg := range strings.Split(lowerPath, "/") {
					switch seg {
					case "adapter", "adapters", "ffi", "hal", "port", "ports", "platform":
						adapter = true
					}
				}
				if !adapter {
					for i, t := range toks {
						if t.Kind == "ident" && t.Lit == "reinterpret_cast" {
							add(pr.Rule.ID, f.Rel, t.Line, t.Col)
						}
						if t.Kind == "ident" && t.Lit == "new" {
							// placement new 原地构造不等同堆分配。
							if i+1 >= len(toks) || toks[i+1].Lit != "(" {
								add(pr.Rule.ID, f.Rel, t.Line, t.Col)
							}
						}
						if t.Kind == "punct" && t.Lit == "(" {
							// C 风格指针转换：(Type*)expr
							hasStar := false
							closing := -1
							for j := i + 1; j < len(toks) && j < i+12; j++ {
								if toks[j].Lit == "*" {
									hasStar = true
								}
								if toks[j].Lit == ")" {
									closing = j
									break
								}
								if toks[j].Kind == "punct" && (toks[j].Lit == ";" || toks[j].Lit == "{" || toks[j].Lit == "}") {
									break
								}
							}
							if hasStar && closing > 0 && closing+1 < len(toks) {
								next := toks[closing+1]
								if next.Kind == "ident" || next.Lit == "(" || next.Lit == "*" {
									// 跳过函数指针声明形态 `(*fp)(...)`。
									if i+1 < closing && toks[i+1].Lit == "*" && toks[i+2].Kind == "ident" && toks[i+3].Lit == ")" {
										continue
									}
									add(pr.Rule.ID, f.Rel, t.Line, t.Col)
								}
							}
						}
					}
				}
			}
			// CPP003 memcpy/memset 非平凡对象。
			if pr, ok := need("cpp.nontrivial-memop"); ok {
				nontrivial := cNontrivialTypes(toks)
				if len(nontrivial) > 0 {
					vars := map[string]bool{}
					for i := 0; i+1 < len(toks); i++ {
						if nontrivial[toks[i].Lit] && toks[i+1].Kind == "ident" {
							vars[toks[i+1].Lit] = true
						}
					}
					for i := 0; i+2 < len(toks); i++ {
						if toks[i].Kind == "ident" && (toks[i].Lit == "memcpy" || toks[i].Lit == "memset" || toks[i].Lit == "memmove") &&
							toks[i+1].Lit == "(" && !isMemberAccess(toks, i) {
							// 首个参数 &var 或 var。
							j := i + 2
							if j < len(toks) && toks[j].Lit == "&" {
								j++
							}
							if j < len(toks) && vars[toks[j].Lit] {
								add(pr.Rule.ID, f.Rel, toks[i].Line, toks[i].Col)
							}
						}
					}
				}
			}
		}
	}

	// C007 栈用量报告。
	if pr, ok := need("c.stack-usage"); ok {
		files, err := findStackUsageFiles(root, opt.Config)
		if err != nil {
			res.Failures = append(res.Failures, report.Failure{Kind: "config", Message: err.Error()})
		} else if len(files) == 0 {
			if res.NotApplicable == nil {
				res.NotApplicable = map[string]string{}
			}
			res.NotApplicable[pr.Rule.ID] = "未找到 .su 栈用量文件"
		} else {
			budget := stackBudget(pr.Rule)
			for _, rel := range files {
				data, exists, err := safeReadRootFile(root, rel)
				if err != nil || !exists {
					continue
				}
				for i, line := range strings.Split(string(data), "\n") {
					line = strings.TrimSpace(line)
					if line == "" {
						continue
					}
					fields := strings.Split(line, "\t")
					if len(fields) < 2 {
						continue
					}
					kind := strings.ToLower(strings.Join(fields[1:], " "))
					if strings.Contains(kind, "dynamic") || strings.Contains(kind, "unbounded") {
						add(pr.Rule.ID, rel, i+1, 1)
						continue
					}
					bytesVal, perr := strconv.ParseInt(strings.TrimSpace(fields[1]), 10, 64)
					if perr != nil {
						add(pr.Rule.ID, rel, i+1, 1)
						continue
					}
					if bytesVal > int64(budget) {
						add(pr.Rule.ID, rel, i+1, 1)
					}
				}
			}
		}
	}
	return res
}

// stackBudget 从规则参数读取栈预算字节数，默认 512。
func stackBudget(r *catalog.Rule) int {
	if r == nil || r.Params == nil {
		return 512
	}
	v, ok := r.Params["budget_bytes"]
	if !ok {
		return 512
	}
	switch n := v.(type) {
	case int64:
		return int(n)
	case int:
		return n
	case float64:
		return int(n)
	}
	return 512
}

// cNontrivialTypes 扫描类/结构体定义，识别带构造函数、析构函数或虚函数的非平凡类型。
func cNontrivialTypes(toks []cToken) map[string]bool {
	out := map[string]bool{}
	for i := 0; i+2 < len(toks); i++ {
		if toks[i].Kind != "ident" || (toks[i].Lit != "struct" && toks[i].Lit != "class") {
			continue
		}
		if toks[i+1].Kind != "ident" {
			continue
		}
		name := toks[i+1].Lit
		brace := -1
		for j := i + 2; j < len(toks) && j < i+8; j++ {
			if toks[j].Lit == "{" {
				brace = j
				break
			}
			if toks[j].Lit == ";" {
				break
			}
		}
		if brace < 0 {
			continue
		}
		depth := 0
		end := -1
		for j := brace; j < len(toks); j++ {
			if toks[j].Lit == "{" {
				depth++
			} else if toks[j].Lit == "}" {
				depth--
				if depth == 0 {
					end = j
					break
				}
			}
		}
		if end < 0 {
			continue
		}
		depth = 0
		for j := brace + 1; j < end; j++ {
			if toks[j].Lit == "{" {
				depth++
			} else if toks[j].Lit == "}" {
				depth--
			}
			if depth != 0 {
				continue
			}
			if toks[j].Kind == "ident" && toks[j].Lit == "virtual" {
				out[name] = true
			}
			if toks[j].Lit == "~" && j+2 < end && toks[j+1].Lit == name && toks[j+2].Lit == "(" {
				out[name] = true
			}
			if toks[j].Kind == "ident" && toks[j].Lit == name && j+1 < end && toks[j+1].Lit == "(" {
				out[name] = true
			}
		}
	}
	return out
}

// gccDiag 表示解析后的 GCC 诊断行。
type gccDiag struct {
	path     string
	line     int
	col      int
	severity string
	message  string
	option   string
}

var gccDiagRe = regexp.MustCompile(`^(.+?):(\d+):(\d+):\s+(warning|error|fatal error):\s+(.*)$`)

// parseGCCDiagnostics 解析 GCC 文本诊断输出。
func parseGCCDiagnostics(out, fallbackPath string) []gccDiag {
	var diags []gccDiag
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		m := gccDiagRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		lineNo, _ := strconv.Atoi(m[2])
		colNo, _ := strconv.Atoi(m[3])
		msg := m[5]
		opt := ""
		if idx := strings.LastIndex(msg, "[-W"); idx >= 0 {
			if end := strings.IndexByte(msg[idx:], ']'); end > 0 {
				opt = msg[idx+1 : idx+end]
				msg = strings.TrimSpace(msg[:idx])
			}
		}
		diags = append(diags, gccDiag{path: filepath.ToSlash(m[1]), line: lineNo, col: colNo, severity: m[4], message: msg, option: opt})
	}
	return diags
}

// findStackUsageFiles 在项目内查找 .su 栈用量报告，不跟随链接或策略目录。
func findStackUsageFiles(root string, cfg *config.Config) ([]string, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	skipDirs := map[string]bool{".git": true}
	for _, d := range cfg.Policy.Directories {
		skipDirs[filepath.ToSlash(d)] = true
	}
	var out []string
	err = filepath.WalkDir(rootAbs, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == rootAbs {
			return nil
		}
		rel, _ := filepath.Rel(rootAbs, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if skipDirs[d.Name()] || skipDirs[rel] {
				return filepath.SkipDir
			}
			return nil
		}
		info, lerr := os.Lstat(p)
		if lerr != nil {
			return lerr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		if strings.HasSuffix(strings.ToLower(rel), ".su") {
			out = append(out, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}
