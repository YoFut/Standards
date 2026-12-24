// 本文件使用 go/packages 与 go/analysis 加载真实 Go 包并执行规则分析器。
package runner

import (
	"context"
	"fmt"
	"go/ast"
	"go/token"
	"golang.org/x/tools/go/analysis"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/tools/go/packages"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/factsproto"
	"github.com/YoFut/Standards/internal/progress"
	"github.com/YoFut/Standards/internal/report"
)

// 诊断来源分级：只有原生诊断与语义事实可形成确认违规，词法回退只能作为候选。
const (
	diagOriginNative          = "native-diagnostic"
	diagOriginSemantic        = "semantic-fact"
	diagOriginSyntax          = "syntax-ast"
	diagOriginStructural      = "structural-fact"
	diagOriginLexicalFallback = "lexical-fallback"
)

// rawEngineDiag 表示尚未映射到报告模型的引擎诊断。
type rawEngineDiag struct {
	RuleID  string
	Path    string
	Line    int
	Column  int
	Symbol  string
	Verdict string
	Origin  string
}

// analyzeGo 对 matchedGo 中的生产 Go 文件加载包并执行已选规则分析器。
//
// 参数：
//   - ctx：调用上下文
//   - root：项目根目录
//   - matchedGo：include/exclude 命中的 Go 文件
//   - rules：待执行的已实现规则
//
// 返回：去重后的诊断与所有包加载、类型检查或分析器故障。
func analyzeGo(ctx context.Context, root string, matchedGo []config.File, rules []planRule) ([]rawEngineDiag, []report.Failure) {
	diags, failures, _ := analyzeGoAt(ctx, root, matchedGo, rules, goToolIdentity{}, Options{})
	return diags, failures
}

// analyzeGoAt 使用指定 go 可执行文件所在目录执行包加载，避免依赖不明确的 PATH 顺序。
func analyzeGoAt(ctx context.Context, root string, matchedGo []config.File, rules []planRule, tool goToolIdentity, opt Options) ([]rawEngineDiag, []report.Failure, *factsproto.Facts) {
	var failures []report.Failure
	failSeen := map[string]bool{}
	addFailure := func(kind, ruleID, p, msg string) {
		key := kind + "|" + ruleID + "|" + p + "|" + msg
		if failSeen[key] {
			return
		}
		failSeen[key] = true
		failures = append(failures, report.Failure{Kind: kind, Rule: ruleID, Path: p, Message: msg})
	}

	matchedRel := map[string]bool{}
	patternSet := map[string]bool{}
	for _, f := range matchedGo {
		if strings.HasSuffix(strings.ToLower(f.Rel), "_test.go") {
			continue
		}
		matchedRel[f.Rel] = true
		dir := path.Dir(f.Rel)
		if dir == "." {
			patternSet["."] = true
		} else {
			patternSet["./"+dir] = true
		}
	}
	if len(matchedRel) == 0 {
		addFailure("coverage", "", "", "无匹配源码文件：未找到符合 include/exclude 的生产 Go 文件")
		return nil, failures, nil
	}
	patterns := make([]string, 0, len(patternSet))
	for p := range patternSet {
		patterns = append(patterns, p)
	}
	sort.Strings(patterns)

	env := goLoadEnv(opt, root, tool.Path)
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles |
			packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo |
			packages.NeedTypesSizes | packages.NeedImports | packages.NeedModule,
		Dir:     root,
		Env:     env,
		Tests:   true,
		Context: ctx,
	}
	emitProgress(opt, progress.Event{Phase: "engine", Engine: "go.types", Message: "加载并类型检查 Go 包", LocalDone: 0, LocalTotal: 1, Unit: "steps"})
	pkgs, err := loadGoPackages(tool.Path, cfg, patterns)
	if err != nil {
		addFailure("package", "", "", "加载 Go 包失败: "+truncateText(err.Error(), 400))
		if len(pkgs) == 0 {
			return nil, failures, extractGoFacts(ctx, root, matchedGo, nil, tool, env, err)
		}
	}

	pkgFailed := map[string]bool{}
	for _, p := range pkgs {
		if len(p.Errors) > 0 {
			pkgFailed[p.ID] = true
			for i, e := range p.Errors {
				if i >= 8 {
					break
				}
				// 目录内 Go 文件均被构建标签排除属于覆盖缺口，不是包加载故障。
				if strings.Contains(e.Msg, "build constraints exclude all Go files") {
					continue
				}
				kind := "package"
				if e.Kind == packages.TypeError || e.Kind == packages.ParseError {
					kind = "compile"
				}
				if kind == "compile" {
					if rel, line, col, ok := parsePkgErrPos(root, e.Pos); ok {
						addFailure("compile", p.PkgPath, rel, fmt.Sprintf("Go 包加载或类型检查失败: %s:%d:%d: %s", rel, line, col, truncateText(e.Msg, 200)))
						continue
					}
				}
				addFailure(kind, p.PkgPath, "", "Go 包加载或类型检查失败: "+truncateText(e.Error(), 240))
			}
			continue
		}
		if p.IllTyped {
			pkgFailed[p.ID] = true
			addFailure("compile", p.PkgPath, "", "Go 包类型信息不完整")
		}
	}

	analyzers := make([]*analysis.Analyzer, 0, len(rules))
	analyzerRule := map[string]*catalogRuleRef{}
	for _, pr := range rules {
		an, err := newRuleAnalyzer(pr.Rule)
		if err != nil {
			addFailure("config", pr.Rule.ID, "", err.Error())
			continue
		}
		analyzers = append(analyzers, an)
		analyzerRule[an.Name] = &catalogRuleRef{id: pr.Rule.ID}
	}

	var out []rawEngineDiag
	seenDiag := map[string]bool{}
	eligible := make([]*packages.Package, 0, len(pkgs))
	for _, p := range pkgs {
		if !isBasePackage(p) || pkgFailed[p.ID] || p.TypesInfo == nil || p.Fset == nil || p.Types == nil {
			continue
		}
		eligible = append(eligible, p)
	}
	emitProgress(opt, progress.Event{Phase: "engine", Engine: "go.types", Message: "执行 Go 规则分析", LocalDone: 1, LocalTotal: 1 + len(eligible), Unit: "packages"})
	baseAnalyzed := 0
	for _, p := range eligible {
		baseAnalyzed++
		for _, an := range analyzers {
			ref := analyzerRule[an.Name]
			findings, runErr := runRuleAnalyzer(p, an)
			if runErr != nil {
				addFailure("tool", ref.id, "", "分析器执行失败: "+runErr.Error())
				continue
			}
			for _, f := range findings {
				if !f.pos.IsValid() {
					continue
				}
				tpos := p.Fset.Position(f.pos)
				if !tpos.IsValid() {
					continue
				}
				abs, err := filepath.Abs(tpos.Filename)
				if err != nil {
					continue
				}
				rel, err := filepath.Rel(root, abs)
				if err != nil {
					continue
				}
				rel = filepath.ToSlash(rel)
				if !matchedRel[rel] {
					continue
				}
				symbol := enclosingFuncName(p, f.pos)
				key := fmt.Sprintf("%s|%s|%d|%d|%s", ref.id, rel, tpos.Line, tpos.Column, symbol)
				if seenDiag[key] {
					continue
				}
				seenDiag[key] = true
				out = append(out, rawEngineDiag{
					RuleID: ref.id,
					Path:   rel,
					Line:   tpos.Line,
					Column: tpos.Column,
					Symbol: symbol,
					Origin: diagOriginSemantic,
				})
			}
		}
		emitProgress(opt, progress.Event{Phase: "engine", Engine: "go.types", Message: "执行 Go 规则分析", LocalDone: 1 + baseAnalyzed, LocalTotal: 1 + len(eligible), Unit: "packages"})
	}
	if baseAnalyzed == 0 {
		addFailure("package", "", "", "未加载到任何可分析的目标 Go 包：请确认模块 go.mod 与包解析完整")
	}
	facts := extractGoFacts(ctx, root, matchedGo, pkgs, tool, env, err)
	return out, failures, facts
}

// catalogRuleRef 保存分析器名称到规则 ID 的映射。
type catalogRuleRef struct {
	id string
}

// offlineEnv 构造默认离线环境，禁止工具链下载与工作区干扰。
func offlineEnv() []string {
	return offlineEnvFor("")
}

// offlineEnvFor 在隔离环境中固定 Go 可执行文件目录并禁止下载、工作区与外部代理。
func offlineEnvFor(goBin string) []string {
	env := os.Environ()
	env = setEnv(env, "GOPROXY", "off")
	env = setEnv(env, "GOTOOLCHAIN", "local")
	env = setEnv(env, "GOWORK", "off")
	env = setEnv(env, "GOFLAGS", "-mod=readonly")
	if goBin != "" {
		dir := filepath.Dir(goBin)
		cur := ""
		for _, kv := range env {
			if strings.HasPrefix(kv, "PATH=") || strings.HasPrefix(kv, "Path=") {
				cur = kv[strings.IndexByte(kv, '=')+1:]
				break
			}
		}
		if cur != "" {
			env = setEnv(env, "PATH", dir+string(os.PathListSeparator)+cur)
		}
	}
	return env
}

// isBasePackage 判断是否为需要执行分析的基础包，排除测试变体与测试入口二进制。
func isBasePackage(p *packages.Package) bool {
	if p == nil || p.ID == "" {
		return false
	}
	if strings.Contains(p.ID, " [") {
		return false
	}
	if strings.HasSuffix(p.ID, ".test") {
		return false
	}
	return p.ID == p.PkgPath
}

// rawFinding 保存单次分析器运行产生的原始诊断。
type rawFinding struct {
	pos     token.Pos
	message string
}

// runRuleAnalyzer 构造 analysis.Pass 并按依赖顺序执行一个分析器。
func runRuleAnalyzer(pkg *packages.Package, an *analysis.Analyzer) ([]rawFinding, error) {
	var findings []rawFinding
	base := &analysis.Pass{
		Analyzer:     an,
		Fset:         pkg.Fset,
		Files:        pkg.Syntax,
		OtherFiles:   pkg.OtherFiles,
		IgnoredFiles: pkg.IgnoredFiles,
		Pkg:          pkg.Types,
		TypesInfo:    pkg.TypesInfo,
		TypesSizes:   pkg.TypesSizes,
		Report: func(d analysis.Diagnostic) {
			findings = append(findings, rawFinding{pos: d.Pos, message: d.Message})
		},
		ResultOf: map[*analysis.Analyzer]any{},
	}
	results := map[*analysis.Analyzer]any{}
	if _, err := execAnalyzer(an, base, results); err != nil {
		return findings, err
	}
	return findings, nil
}

// execAnalyzer 递归执行前置分析器并运行目标分析器，捕获内部 panic。
func execAnalyzer(a *analysis.Analyzer, base *analysis.Pass, results map[*analysis.Analyzer]any) (any, error) {
	if res, ok := results[a]; ok {
		return res, nil
	}
	p := *base
	p.Analyzer = a
	p.ResultOf = map[*analysis.Analyzer]any{}
	for _, req := range a.Requires {
		res, err := execAnalyzer(req, base, results)
		if err != nil {
			return nil, err
		}
		p.ResultOf[req] = res
	}
	res, err := runAnalyzerSafe(a, &p)
	if err != nil {
		return nil, err
	}
	results[a] = res
	return res, nil
}

// runAnalyzerSafe 在捕获 panic 的情况下执行分析器。
func runAnalyzerSafe(a *analysis.Analyzer, p *analysis.Pass) (res any, err error) {
	defer func() {
		if r := recover(); r != nil {
			res = nil
			err = fmt.Errorf("分析器 %s 内部异常: %v", a.Name, r)
		}
	}()
	return a.Run(p)
}

// enclosingFuncName 查找包含指定位置的最内层函数声明名称。
func enclosingFuncName(pkg *packages.Package, pos token.Pos) string {
	var bestName string
	var bestSpan token.Pos
	for _, file := range pkg.Syntax {
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if fd.Pos() <= pos && pos <= fd.End() {
				span := fd.End() - fd.Pos()
				if bestName == "" || span < bestSpan {
					bestSpan = span
					bestName = fd.Name.Name
				}
			}
		}
	}
	return bestName
}

// parsePkgErrPos 从 packages.Error.Pos 中解析工作区内相对路径与行列。
func parsePkgErrPos(root, pos string) (rel string, line, col int, ok bool) {
	pos = strings.TrimSpace(pos)
	if pos == "" {
		return "", 0, 0, false
	}
	parts := strings.Split(pos, ":")
	if len(parts) < 3 {
		return "", 0, 0, false
	}
	colNum, err1 := strconv.Atoi(parts[len(parts)-1])
	lineNum, err2 := strconv.Atoi(parts[len(parts)-2])
	if err1 != nil || err2 != nil || lineNum <= 0 || colNum <= 0 {
		return "", 0, 0, false
	}
	file := strings.Join(parts[:len(parts)-2], ":")
	if file == "" {
		return "", 0, 0, false
	}
	if !filepath.IsAbs(file) {
		file = filepath.Join(root, file)
	}
	relPath, err := filepath.Rel(root, file)
	if err != nil {
		return "", 0, 0, false
	}
	relPath = filepath.ToSlash(relPath)
	if relPath == ".." || strings.HasPrefix(relPath, "../") {
		return "", 0, 0, false
	}
	return relPath, lineNum, colNum, true
}
