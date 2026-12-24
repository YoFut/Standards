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
	"github.com/YoFut/Standards/internal/progress"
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

// cConstantIdents 收集文件内宏/枚举/const 声明的编译期常量名，避免基础模式把定长数组误判为 VLA。
func cConstantIdents(src []byte) map[string]bool {
	out := map[string]bool{}
	constRe := regexp.MustCompile(`\b(?:const|constexpr)\b[^;=]*\b([A-Za-z_][A-Za-z0-9_]*)\s*=\s*[^;]+;`)
	enumItemRe := regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(?:0[xX][0-9A-Fa-f]+|[0-9]+)`)
	for _, m := range constRe.FindAllStringSubmatch(string(src), -1) {
		out[m[1]] = true
	}
	for _, m := range enumItemRe.FindAllStringSubmatch(string(src), -1) {
		out[m[1]] = true
	}
	for _, line := range strings.Split(string(src), "\n") {
		trim := strings.TrimSpace(line)
		if !strings.HasPrefix(trim, "#define") {
			continue
		}
		fields := strings.Fields(trim)
		if len(fields) < 3 {
			continue
		}
		name := fields[1]
		if idx := strings.IndexByte(name, '('); idx > 0 {
			continue
		}
		val := fields[2]
		if regexp.MustCompile(`^(?:0[xX][0-9A-Fa-f]+|[0-9]+)[uUlL]*$`).MatchString(val) {
			out[name] = true
		}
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
	cSeen := map[string]bool{}
	cIndex := map[string]int{}
	add := func(ruleID, rel string, line, col int) {
		key := ruleID + "|" + rel + "|" + itoa(line)
		if cSeen[key] {
			return
		}
		cSeen[key] = true
		cIndex[key] = len(res.Diags)
		res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: line, Column: col, Origin: diagOriginLexicalFallback})
	}
	addStructural := func(ruleID, rel string, line, col int) {
		key := ruleID + "|" + rel + "|" + itoa(line)
		if cSeen[key] {
			return
		}
		cSeen[key] = true
		cIndex[key] = len(res.Diags)
		res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: line, Column: col, Origin: diagOriginStructural})
	}
	addNative := func(ruleID, rel string, line, col int) {
		key := ruleID + "|" + rel + "|" + itoa(line)
		diag := rawEngineDiag{RuleID: ruleID, Path: rel, Line: line, Column: col, Origin: diagOriginNative}
		if idx, ok := cIndex[key]; ok {
			if res.Diags[idx].Origin != diagOriginNative {
				res.Diags[idx] = diag
			}
			return
		}
		cSeen[key] = true
		cIndex[key] = len(res.Diags)
		res.Diags = append(res.Diags, diag)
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

	// GCC 诊断规则：C003/C004/C005。basic 模式不启动任何外部进程。
	mode := opt.analysisMode()
	gccRan := false
	res.Evidence = append(res.Evidence, report.Evidence{
		Engine: "c.ast", Kind: "builtin", Level: "syntax", Source: "内置 C/C++ 词法与结构分析",
		Detail: "基础词法/结构证据；不推断 ABI、栈深或链接布局",
	})
	needGCC := false
	var ok3 bool
	var ruleC3, ruleC4, ruleC5 planRule
	if pr, ok := need("c.dynamic-stack"); ok {
		needGCC, ruleC3, ok3 = true, pr, true
	}
	var ok4, ok5 bool
	if pr, ok := need("c.format-return"); ok {
		needGCC, ruleC4, ok4 = true, pr, true
	}
	if pr, ok := need("c.conversion"); ok {
		needGCC, ruleC5, ok5 = true, pr, true
	}
	if mode != "basic" && needGCC {
		gccPath, gccVersion, gccDigest, gccSource := "", "", "", ""
		unavailable := ""
		if ts, ok := opt.toolSelection("gcc"); ok {
			if ts.Available {
				gccPath, gccVersion, gccDigest, gccSource = ts.Path, ts.Version, ts.Digest, ts.Source
			} else {
				unavailable = ts.Reason
			}
		} else {
			tool, toolErr := ProbeTools(map[string]bool{"gcc": true})
			if toolErr != nil {
				unavailable = toolErr.Error()
			} else {
				gccPath, gccVersion, gccDigest, gccSource = tool[0].Path, tool[0].Version, tool[0].Digest, "PATH"
			}
		}
		if unavailable != "" {
			// 即使宿主 GCC 不可用，也先解析编译数据库/PlatformIO 以报告目标工具根因。
			targetMissing := map[string]int{}
			hostNeeded := 0
			for _, f := range gccFiles {
				plan, perr := buildCCompilePlan(root, f.Rel, "", opt.WorkspaceRoot, opt.PIO)
				if perr != nil {
					res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: f.Rel, Message: perr.Error(), ReasonCode: "config_error"})
					continue
				}
				if plan.SkipReason != "" || plan.Tool != "gcc" {
					toolName := plan.Tool
					if toolName == "" {
						toolName = "gcc"
					}
					targetMissing[toolName]++
				} else {
					hostNeeded++
				}
			}
			toolNames := make([]string, 0, len(targetMissing))
			for t := range targetMissing {
				toolNames = append(toolNames, t)
			}
			sort.Strings(toolNames)
			for _, t := range toolNames {
				msg := fmt.Sprintf("缺少目标编译工具 %s，影响 %d 个翻译单元；不以上述宿主 GCC 冒充交叉编译器", t, targetMissing[t])
				if opt.PIO != nil && opt.PIO.Primary != nil {
					msg = fmt.Sprintf("PlatformIO 环境 %s 缺少目标编译工具 %s，影响 %d 个翻译单元；不以上述宿主 GCC 冒充交叉编译器", opt.PIO.Primary.Name, t, targetMissing[t])
				}
				if mode == "native" {
					res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: msg, ReasonCode: "tool_not_installed"})
				} else {
					res.Capabilities = append(res.Capabilities, report.Capability{Tool: t, Name: "gcc/syntax-only", Installed: false, Available: false, Optional: true, Reason: msg})
				}
			}
			if hostNeeded > 0 || len(targetMissing) == 0 {
				res.Capabilities = append(res.Capabilities, report.Capability{
					Tool: "gcc", Name: "gcc/syntax-only", Installed: false, Available: false, Optional: mode != "native",
					Reason: unavailable,
				})
				if mode == "native" {
					res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: "原生 C/C++ 编译器不可用: " + unavailable, ReasonCode: "tool_not_installed"})
				}
			}
		} else {
			res.Tools = append(res.Tools, report.Tool{Name: "gcc", Version: gccVersion, Digest: gccDigest})
			res.Capabilities = append(res.Capabilities, report.Capability{
				Tool: "gcc", Name: "gcc/syntax-only", Installed: true, Available: true,
				Version: gccVersion, Digest: gccDigest, Source: gccSource,
			})
			gccRan = true
			missingTools := map[string]int{}
			nativeStart := time.Now()
			nativeValid := 0
			nativeExit := 0
			nativeParse := "ok"
			nativeFailure := ""
			nativeReason := ""
			var execArgs, execIncludes, execMacros []string
			emitProgress(opt, progress.Event{Phase: "engine", Engine: "c.ast", Message: "GCC 语法检查", LocalDone: 0, LocalTotal: len(gccFiles), Unit: "files"})
			for idx, f := range gccFiles {
				emitProgress(opt, progress.Event{Phase: "engine", Engine: "c.ast", Message: "GCC 语法检查", LocalDone: idx, LocalTotal: len(gccFiles), Unit: "files"})
				plan, planErr := buildCCompilePlan(root, f.Rel, gccPath, opt.WorkspaceRoot, opt.PIO)
				if planErr != nil {
					res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: f.Rel, Message: planErr.Error(), ReasonCode: "config_error"})
					continue
				}
				if plan.SkipReason != "" {
					res.Capabilities = append(res.Capabilities, report.Capability{
						Tool: plan.Tool, Name: "gcc/syntax-only", Installed: false, Available: false, Optional: mode != "native",
						Reason: plan.SkipReason,
					})
					missingTools[plan.Tool]++
					continue
				}
				if len(execArgs) == 0 {
					execArgs = append([]string{}, plan.Args...)
					for _, a := range plan.Args {
						if strings.HasPrefix(a, "-I") && len(a) > 2 {
							execIncludes = append(execIncludes, a[2:])
						}
						if strings.HasPrefix(a, "-D") || strings.HasPrefix(a, "-U") {
							execMacros = append(execMacros, a)
						}
					}
				}
				out, runErr := runCompilerPlan(ctx, plan.CompilerPath, root, append(plan.Args, f.Rel), envForPolicy(executionPolicyFor(opt)), 30*time.Second)
				diags := parseGCCDiagnostics(string(out), f.Rel)
				nativeValid += len(diags)
				for _, d := range diags {
					switch {
					case d.option == "-Wvla" || d.option == "-Walloca":
						if ok3 {
							addNative(ruleC3.Rule.ID, d.path, d.line, d.col)
						}
					case strings.HasPrefix(d.option, "-Wformat") || d.option == "-Wreturn-type" || d.option == "-Wreturn-local-addr":
						if ok4 {
							addNative(ruleC4.Rule.ID, d.path, d.line, d.col)
						}
					case d.option == "-Wconversion" || d.option == "-Wsign-conversion" || d.option == "-Wdouble-promotion":
						if ok5 {
							addNative(ruleC5.Rule.ID, d.path, d.line, d.col)
						}
					}
				}
				if runErr != nil {
					hasError := false
					for _, d := range diags {
						if d.severity == "error" || d.severity == "fatal error" {
							hasError = true
							if isMissingGeneratedHeader(d) {
								res.Failures = append(res.Failures, report.Failure{
									Kind: "coverage", Path: d.path,
									Message:    fmt.Sprintf("缺少生成头文件: %s:%d:%d: %s", d.path, d.line, d.col, d.message),
									ReasonCode: "missing_generated_header",
								})
								continue
							}
							res.Failures = append(res.Failures, report.Failure{Kind: "tool", Path: d.path, Message: fmt.Sprintf("原生编译失败 %s:%d:%d: %s", d.path, d.line, d.col, d.message)})
						}
					}
					if !hasError {
						nativeExit = 2
						nativeParse = "failed"
						nativeFailure = "tool_crashed"
						nativeReason = truncateText(string(out), 200)
						if nativeReason == "" && runErr != nil {
							nativeReason = truncateText(runErr.Error(), 200)
						}
						msg := "编译器执行失败: " + truncateText(string(out), 300)
						if strings.TrimSpace(string(out)) == "" && runErr != nil {
							msg = "编译器执行失败: " + truncateText(runErr.Error(), 300)
						}
						res.Failures = append(res.Failures, report.Failure{Kind: "tool", Path: f.Rel, Message: msg})
					} else {
						nativeExit = 1
						nativeParse = "diagnostics"
						nativeFailure = "compile_error"
						nativeReason = "存在编译诊断"
					}
				}
			}
			// 缺失目标工具按根因汇总并附受影响文件数。
			toolNames := make([]string, 0, len(missingTools))
			for t := range missingTools {
				toolNames = append(toolNames, t)
			}
			sort.Strings(toolNames)
			for _, t := range toolNames {
				msg := fmt.Sprintf("缺少目标编译工具 %s，影响 %d 个翻译单元；不以上述宿主 GCC 冒充交叉编译器", t, missingTools[t])
				if opt.PIO != nil && opt.PIO.Primary != nil {
					msg = fmt.Sprintf("PlatformIO 环境 %s 缺少目标编译工具 %s，影响 %d 个翻译单元；不以上述宿主 GCC 冒充交叉编译器", opt.PIO.Primary.Name, t, missingTools[t])
				}
				if mode == "native" {
					res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: msg, ReasonCode: "tool_not_installed"})
				} else {
					res.Capabilities = append(res.Capabilities, report.Capability{Tool: t, Name: "gcc/syntax-only", Installed: false, Available: false, Optional: true, Reason: msg})
				}
			}
			res.Evidence = append(res.Evidence, report.Evidence{
				Engine: "c.ast", Kind: "native", Level: "compiler-diagnostics", Source: "gcc/g++ -fsyntax-only", Native: true,
			})
			toolchainTarget := ""
			if opt.PIO != nil && opt.PIO.Primary != nil {
				toolchainTarget = opt.PIO.Primary.ToolchainPrefix
			}
			if dm := probeDumpMachine(gccPath); dm != "" {
				toolchainTarget = dm
			}
			res.Executions = append(res.Executions, report.Execution{
				Tool: "gcc", Operation: "syntax", RequestedMode: mode, ActualMode: "native",
				ToolVersion: gccVersion, ToolDigest: gccDigest, Entry: gccPath, Source: gccSource,
				ToolchainTarget: toolchainTarget, Args: execArgs, Includes: execIncludes, Macros: execMacros, Files: len(gccFiles),
				StartedAt: nativeStart.UTC().Format(time.RFC3339Nano), FinishedAt: time.Now().UTC().Format(time.RFC3339Nano),
				DurationMs: time.Since(nativeStart).Milliseconds(), ExitCode: nativeExit,
				ParseStatus: nativeParse, ValidDiagnostics: nativeValid, FailureCode: nativeFailure, Reason: nativeReason,
			})
		}
	}

	// 词法/结构规则。
	for idx, f := range cFiles {
		if !gccRan {
			emitProgress(opt, progress.Event{Phase: "engine", Engine: "c.ast", Message: "内置结构分析", LocalDone: idx, LocalTotal: len(cFiles), Unit: "files"})
		}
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
		// C003 alloca 调用（含编译器内建名；仅结构化调用名匹配，确认受门禁约束）。
		if pr, ok := need("c.dynamic-stack"); ok {
			for i := 0; i+1 < len(toks); i++ {
				name := toks[i].Lit
				if toks[i].Kind == "ident" && (name == "alloca" || name == "__builtin_alloca" || name == "__builtin_alloca_with_align") &&
					toks[i+1].Lit == "(" && !isMemberAccess(toks, i) && !declared[name] {
					addStructural(pr.Rule.ID, f.Rel, toks[i].Line, toks[i].Col)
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
		if !gccRan {
			// 基础模式 C003：动态变长数组声明（跳过已知编译期常量名）。
			if pr, ok := need("c.dynamic-stack"); ok {
				typeW := map[string]bool{"int": true, "char": true, "short": true, "long": true, "float": true, "double": true, "unsigned": true, "signed": true, "size_t": true, "uint8_t": true, "uint16_t": true, "uint32_t": true, "int8_t": true, "int16_t": true, "int32_t": true}
				constants := cConstantIdents(data)
				for i := 0; i+4 < len(toks); i++ {
					if toks[i].Kind == "ident" && typeW[toks[i].Lit] &&
						toks[i+1].Kind == "ident" && toks[i+2].Lit == "[" && toks[i+3].Kind == "ident" && toks[i+4].Lit == "]" &&
						!constants[toks[i+3].Lit] {
						add(pr.Rule.ID, f.Rel, toks[i].Line, toks[i].Col)
					}
				}
			}
			// 基础模式 C004：可变格式串。
			if pr, ok := need("c.format-return"); ok {
				formatArgIndex := map[string]int{"printf": 0, "vprintf": 0, "fprintf": 1, "sprintf": 1, "snprintf": 2, "vfprintf": 1, "vsprintf": 1, "vsnprintf": 2}
				for i := 0; i+1 < len(toks); i++ {
					if toks[i].Kind != "ident" {
						continue
					}
					idx, isFmt := formatArgIndex[toks[i].Lit]
					if !isFmt || toks[i+1].Lit != "(" || isMemberAccess(toks, i) || declared[toks[i].Lit] {
						continue
					}
					// 提取第 idx 个参数的首个记号。
					arg := 0
					j := i + 2
					for j < len(toks) && arg < idx {
						if toks[j].Lit == "," {
							arg++
						} else if toks[j].Lit == ")" {
							break
						}
						j++
					}
					if arg == idx && j < len(toks) && toks[j].Lit != ")" && toks[j].Lit != "," {
						if toks[j].Kind != "string" {
							add(pr.Rule.ID, f.Rel, toks[i].Line, toks[i].Col)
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

	// 未运行编译器时（basic 或工具缺失）提供 C005 的语法级基础证据。
	if !gccRan && ok5 {
		for _, f := range cFiles {
			ext := strings.ToLower(filepath.Ext(f.Rel))
			if ext != ".c" && ext != ".cc" && ext != ".cpp" && ext != ".cxx" {
				continue
			}
			data, exists, err := safeReadRootFile(root, f.Rel)
			if err != nil || !exists {
				continue
			}
			checkCNarrowingBasic(ruleC5.Rule.ID, f.Rel, data, add)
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

// isMissingGeneratedHeader 识别缺失生成头文件（生成头单独分类，不混入普通编译错误）。
func isMissingGeneratedHeader(d gccDiag) bool {
	msg := strings.ToLower(d.message)
	if !strings.Contains(msg, "no such file or directory") {
		return false
	}
	path := strings.ToLower(d.path)
	return strings.HasSuffix(path, ".h") || strings.HasSuffix(path, ".hpp") || strings.Contains(msg, ".h") || strings.Contains(msg, "generated")
}

// probeDumpMachine 执行编译器 -dumpmachine 获取真实目标三元组（超时与输出受限）。
func probeDumpMachine(compiler string) string {
	res := runExternal(context.Background(), externalSpec{
		Path: compiler, Args: []string{"-dumpmachine"}, Env: sanitizedToolEnv(),
		Timeout: 5 * time.Second, OutputLimit: 1024,
	})
	if res.StartErr != nil || res.TimedOut || res.OutputExceeded || res.ExitCode != 0 {
		return ""
	}
	line := strings.TrimSpace(strings.SplitN(res.Output, "\n", 2)[0])
	if len(line) > 128 {
		line = line[:128]
	}
	return line
}

// runCompilerPlan 在参数过长时使用内部生成的 GCC 响应文件执行编译检查。
// 响应文件位于系统临时目录，内容仅来自已校验的编译计划，不读取项目内响应文件。
func runCompilerPlan(ctx context.Context, compilerPath, dir string, args []string, env []string, timeout time.Duration) ([]byte, error) {
	runArgs := args
	if len(compilerPath)+1+commandArgsLength(args) > 16000 {
		rspPath, err := buildResponseFile(args)
		if err != nil {
			return nil, err
		}
		defer os.Remove(rspPath)
		runArgs = []string{"@" + filepath.ToSlash(rspPath)}
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, compilerPath, runArgs...)
	cmd.Dir = dir
	cmd.Env = env
	return cmd.CombinedOutput()
}

func commandArgsLength(args []string) int {
	n := 0
	for _, a := range args {
		n += len(a) + 1
	}
	return n
}

// buildResponseFile 把参数写入临时响应文件；拒绝含控制字符的参数。
func buildResponseFile(args []string) (string, error) {
	f, err := os.CreateTemp("", "yofut-gcc-*.rsp")
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, a := range args {
		if strings.ContainsAny(a, "\r\n\x00") {
			f.Close()
			os.Remove(f.Name())
			return "", fmt.Errorf("编译参数含非法控制字符，无法写入响应文件")
		}
		b.WriteByte('"')
		for _, r := range a {
			if r == '\\' || r == '"' {
				b.WriteByte('\\')
			}
			b.WriteRune(r)
		}
		b.WriteString("\"\n")
	}
	if _, err := f.WriteString(b.String()); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
