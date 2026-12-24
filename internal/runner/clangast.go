// 本文件实现 Clang AST/clang-tidy 部分语义适配：解析数组边界常量/运行时/未知事实，
// 并显式标记 frontend_equivalence=partial（Clang 与目标 GCC 等价性未证明）。
package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/factsproto"
	"github.com/YoFut/Standards/internal/report"
)

type clangLoc struct {
	File      string    `json:"file"`
	Line      int       `json:"line"`
	Col       int       `json:"col"`
	Spelling  *clangLoc `json:"spellingLoc"`
	Expansion *clangLoc `json:"expansionLoc"`
}

type clangType struct {
	QualType          string `json:"qualType"`
	DesugaredQualType string `json:"desugaredQualType"`
}

type clangNode struct {
	Kind  string   `json:"kind"`
	Name  string   `json:"name"`
	Value string   `json:"value"`
	Loc   clangLoc `json:"loc"`
	Range struct {
		Begin clangLoc `json:"begin"`
		End   clangLoc `json:"end"`
	} `json:"range"`
	Type  clangType   `json:"type"`
	Inner []clangNode `json:"inner"`
}

// clangEffectiveLoc 解析 loc 中展开/拼写位置，优先文件与行列完整者。
func clangEffectiveLoc(loc clangLoc, inheritedFile string) (file string, line, col int) {
	file = loc.File
	line, col = loc.Line, loc.Col
	if loc.Expansion != nil && (loc.Expansion.File != "" || loc.Expansion.Line > 0) {
		if loc.Expansion.File != "" {
			file = loc.Expansion.File
		}
		if loc.Expansion.Line > 0 {
			line, col = loc.Expansion.Line, loc.Expansion.Col
		}
	}
	if loc.Spelling != nil && (file == "" || line == 0) {
		if loc.Spelling.File != "" {
			file = loc.Spelling.File
		}
		if loc.Spelling.Line > 0 {
			line, col = loc.Spelling.Line, loc.Spelling.Col
		}
	}
	if file == "" {
		file = inheritedFile
	}
	return
}

// findArrayType 在 VarDecl 的类型子节点中查找第一个数组类型节点。
func findArrayType(nodes []clangNode) (kind, value string, found bool) {
	for _, n := range nodes {
		switch n.Kind {
		case "ConstantArrayType", "VariableArrayType", "IncompleteArrayType", "DependentSizedArrayType":
			return n.Kind, n.Value, true
		}
		if len(n.Inner) > 0 {
			if k, v, ok := findArrayType(n.Inner); ok {
				return k, v, true
			}
		}
	}
	return "", "", false
}

// parseClangASTTypes 从 clang -ast-dump=json 输出提取数组边界事实。
func parseClangASTTypes(data []byte, root string) ([]factsproto.TypeFact, error) {
	var top clangNode
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, fmt.Errorf("Clang AST JSON 解析失败: %w", err)
	}
	var out []factsproto.TypeFact
	var walk func(n clangNode, file string)
	walk = func(n clangNode, file string) {
		f, line, col := clangEffectiveLoc(n.Loc, file)
		if f != "" {
			file = f
		}
		if n.Kind == "VarDecl" || n.Kind == "FieldDecl" {
			qt := n.Type.QualType
			desugared := n.Type.DesugaredQualType
			arrayKind, value, found := findArrayType(n.Inner)
			hasArrayType := strings.Contains(qt, "[") || strings.Contains(desugared, "[")
			if found || hasArrayType {
				fileAbs := file
				if fileAbs != "" && !filepath.IsAbs(fileAbs) && !strings.HasPrefix(fileAbs, "/") && !strings.HasPrefix(fileAbs, `\`) {
					fileAbs = filepath.Join(root, filepath.FromSlash(fileAbs))
				}
				rel, ok := relToRoot(root, fileAbs)
				if !ok && f != "" {
					// 编译器内建或项目外文件不产出业务事实。
					for _, c := range n.Inner {
						walk(c, file)
					}
					return
				}
				if !ok {
					rel = filepath.ToSlash(file)
				}
				tf := factsproto.TypeFact{
					Path: rel, Line: line, Column: col, Expression: n.Name,
					Type: qt, Kind: "array_bound", ToolEvidence: "clang-ast",
				}
				switch arrayKind {
				case "ConstantArrayType":
					tf.BoundKind = "compile_time_constant"
					if v, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64); err == nil {
						tf.Value = &v
					}
				case "VariableArrayType":
					tf.BoundKind = "runtime_value"
				case "IncompleteArrayType", "DependentSizedArrayType":
					tf.BoundKind = "unknown"
				default:
					tf.BoundKind = "unknown"
				}
				out = append(out, tf)
			}
		}
		for _, c := range n.Inner {
			walk(c, file)
		}
	}
	walk(top, "")
	return out, nil
}

// clangSemanticRequired 判断规则是否需要 Clang AST 部分语义能力。
func clangSemanticRequired(rules []planRule) bool {
	for _, pr := range rules {
		if pr.Rule == nil {
			continue
		}
		for _, capID := range pr.Rule.RequiredCapabilities() {
			lang, base, ok := factsproto.ParseCapabilityID(capID)
			if !ok || (lang != "" && lang != "c" && lang != "cpp") {
				continue
			}
			switch base {
			case factsproto.CapArrayBoundKind, factsproto.CapConstantEvaluation, factsproto.CapReceiverType:
				return true
			}
		}
	}
	return false
}

// runClangASTAdapter 调用已批准 Clang 解析 AST；不可用时返回 skipped 执行记录而非伪造语义。
func runClangASTAdapter(ctx context.Context, root string, opt Options, matched []config.File) (*factsproto.Facts, report.Execution) {
	started := time.Now()
	exec := report.Execution{
		Tool: "clang", Operation: "ast-dump", RequestedMode: opt.analysisMode(), ActualMode: "native",
		StartedAt: started.UTC().Format(time.RFC3339Nano),
	}
	finish := func() report.Execution {
		exec.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		exec.DurationMs = time.Since(started).Milliseconds()
		return exec
	}
	clang, ok := resolveNativeTool(opt, "clang", "clang", []string{"--version"})
	if !ok || !clang.Available || clang.Path == "" {
		exec.ParseStatus = "skipped"
		exec.FailureCode = "tool_not_installed"
		reason := "未找到 Clang 编译器"
		if ok {
			reason = clang.Reason
		}
		exec.Reason = reason
		return nil, finish()
	}
	var sources []config.File
	for _, mf := range matched {
		switch strings.ToLower(filepath.Ext(mf.Rel)) {
		case ".c", ".cc", ".cpp", ".cxx":
			sources = append(sources, mf)
		}
	}
	if len(sources) == 0 {
		exec.ParseStatus = "skipped"
		exec.FailureCode = "no_matching_files"
		exec.Reason = "没有匹配的 C/C++ 翻译单元"
		return nil, finish()
	}
	lang := "c"
	for _, sf := range sources {
		ext := strings.ToLower(filepath.Ext(sf.Rel))
		if ext != ".c" {
			lang = "cpp"
			break
		}
	}
	f := factsproto.New(lang)
	f.Adapter = factsproto.Adapter{Name: "clang-ast", Version: "1.0.0", Protocol: factsproto.ProtocolName}
	digest := clang.Digest
	if !strings.HasPrefix(digest, "sha256:") || len(digest) != len("sha256:")+64 {
		digest = sha256Hex("clang:" + clang.Version)
	}
	f.Toolchain = factsproto.Toolchain{Name: "clang", Version: clang.Version, Digest: digest, Path: clang.Path, Source: clang.Source}
	ctxFacts := factsproto.Context{
		Root: ".", Compiler: "clang",
		ConfigDigest: hashFiles(filepath.Join(root, "compile_commands.json"), filepath.Join(root, "platformio.ini")),
		Ext:          map[string]any{"ext.cpp.frontendEquivalence": "partial"},
	}
	if opt.PIO != nil && opt.PIO.Primary != nil {
		ctxFacts.Environment = opt.PIO.Primary.Name
		ctxFacts.Target = opt.PIO.Primary.ToolchainPrefix
	}
	pol := executionPolicyFor(opt)
	timeout := time.Duration(pol.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = defaultToolTimeout()
	}
	analyzed := 0
	unknown := 0
	var reasons []string
	seen := map[string]bool{}
	parseFailed := false
	for _, sf := range sources {
		plan, planErr := buildCCompilePlan(root, sf.Rel, clang.Path, opt.WorkspaceRoot, opt.PIO)
		args := []string{}
		if planErr == nil && plan.SkipReason == "" {
			args = append(args, plan.Args...)
		}
		// 过滤 GCC 专属但 Clang 不支持的少量选项，保留宏/头/标准。
		filtered := make([]string, 0, len(args)+4)
		for _, a := range args {
			if strings.HasPrefix(a, "-m") || strings.HasPrefix(a, "-f") && strings.Contains(a, "stack") {
				continue
			}
			filtered = append(filtered, a)
		}
		filtered = append(filtered, "-fsyntax-only", "-Xclang", "-ast-dump=json", sf.Rel)
		if ctxFacts.Standard == "" {
			for _, a := range filtered {
				if strings.HasPrefix(a, "-std=") {
					ctxFacts.Standard = strings.TrimPrefix(a, "-std=")
				}
			}
		}
		er := runExternal(ctx, externalSpec{
			Path: clang.Path, Args: filtered, Dir: root, Env: envForPolicy(pol),
			Timeout: timeout, OutputLimit: pol.MaxOutputBytes, Policy: &pol,
		})
		if er.StartErr != nil || er.TimedOut || er.OutputExceeded || er.ExitCode != 0 {
			unknown++
			reasons = append(reasons, fmt.Sprintf("%s 未能完成 Clang AST 解析（退出码 %d）", sf.Rel, er.ExitCode))
			parseFailed = true
			continue
		}
		types, perr := parseClangASTTypes([]byte(er.Output), root)
		if perr != nil {
			unknown++
			reasons = append(reasons, fmt.Sprintf("%s: %v", sf.Rel, perr))
			parseFailed = true
			continue
		}
		analyzed++
		for _, t := range types {
			key := fmt.Sprintf("%s|%d|%d|%s", t.Path, t.Line, t.Column, t.Expression)
			if seen[key] {
				continue
			}
			seen[key] = true
			f.Types = append(f.Types, t)
		}
	}
	f.Context = ctxFacts
	f.Coverage = factsproto.Coverage{
		DiscoveredFiles: len(sources), AnalyzedFiles: analyzed, ExcludedFiles: 0, UnknownFiles: unknown,
		UnknownReasons: reasons,
	}
	syntax := string(factsproto.StatusPartial)
	arrayBound := string(factsproto.StatusPartial)
	if analyzed > 0 && unknown == 0 {
		syntax = string(factsproto.StatusComplete)
		arrayBound = string(factsproto.StatusComplete)
	}
	typeStatus := string(factsproto.StatusPartial)
	if analyzed == 0 {
		typeStatus = string(factsproto.StatusUnavailable)
	}
	// 前端等价性未证明：即使解析成功也保持 partial，避免当成目标 GCC 完整语义。
	constEval := string(factsproto.StatusPartial)
	if analyzed == 0 {
		constEval = string(factsproto.StatusUnavailable)
	}
	f.Capabilities = factsproto.Capabilities{
		Syntax:             syntax,
		NativeDiagnostics:  string(factsproto.StatusUnavailable),
		TypeInformation:    typeStatus,
		ResolvedSymbols:    string(factsproto.StatusUnavailable),
		ResolvedCalls:      string(factsproto.StatusUnavailable),
		CallGraph:          string(factsproto.StatusUnavailable),
		ConstantEvaluation: constEval,
		ArrayBoundKind:     arrayBound,
		Dataflow:           string(factsproto.StatusUnavailable),
	}
	if parseFailed || unknown > 0 {
		f.UnknownEdges = append(f.UnknownEdges, factsproto.UnknownEdge{
			Kind: "tool_limit", Site: factsproto.Location{Path: "."},
			Detail: "部分翻译单元 Clang AST 解析失败或未完成；frontend_equivalence=partial",
		})
	}
	exec.ToolVersion = clang.Version
	exec.ToolDigest = clang.Digest
	exec.Entry = clang.Path
	exec.Source = clang.Source
	exec.Files = len(sources)
	exec.Adapter = "clang-ast"
	exec.ParseStatus = "ok_json"
	if analyzed == 0 {
		exec.ParseStatus = "failed"
		exec.FailureCode = "tool_crashed"
		exec.Reason = "所有翻译单元 Clang AST 解析失败"
	}
	f.Normalize()
	exec.OutputDigest = f.Digest()
	exec.ContextDigests = factsContextDigests(f)
	exec.Capabilities = factsCapabilityMap(f)
	return f, finish()
}

// clangTypesSummary 统计边界类型数量，供测试与诊断使用。
func clangTypesSummary(f *factsproto.Facts) (constant, runtime, unknown int) {
	if f == nil {
		return
	}
	for _, t := range f.Types {
		switch t.BoundKind {
		case "compile_time_constant":
			constant++
		case "runtime_value":
			runtime++
		default:
			unknown++
		}
	}
	return
}

var _ = os.PathSeparator
var _ = sort.Strings
