// 本文件基于 go/analysis 与 go/types 实现 YF-GO-001、YF-GO-009 的调用目标解析。
package runner

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"regexp"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"

	"github.com/YoFut/Standards/internal/catalog"
)

// symbolSpec 表示从规则 params.symbols 解析出的调用目标。
type symbolSpec struct {
	raw      string
	builtin  string
	pkgPath  string
	recvType string
	name     string
}

var (
	methodSymbolPattern = regexp.MustCompile(`^(.+)\.\(\*([A-Za-z0-9_]+)\)\.([A-Za-z0-9_]+)$`)
	funcSymbolPattern   = regexp.MustCompile(`^(.+)\.([A-Za-z0-9_]+)$`)
)

// parseSymbolSpec 解析 builtin:名称、pkg.Func 或 pkg.(*Type).Method 形式的目标。
func parseSymbolSpec(raw string) (symbolSpec, error) {
	if strings.HasPrefix(raw, "builtin:") {
		name := strings.TrimPrefix(raw, "builtin:")
		if name == "" {
			return symbolSpec{}, fmt.Errorf("builtin 目标缺少函数名: %q", raw)
		}
		return symbolSpec{raw: raw, builtin: name}, nil
	}
	if m := methodSymbolPattern.FindStringSubmatch(raw); m != nil {
		return symbolSpec{raw: raw, pkgPath: m[1], recvType: m[2], name: m[3]}, nil
	}
	if m := funcSymbolPattern.FindStringSubmatch(raw); m != nil {
		return symbolSpec{raw: raw, pkgPath: m[1], name: m[2]}, nil
	}
	return symbolSpec{}, fmt.Errorf("无法解析符号目标: %q", raw)
}

// parseSymbolSpecs 解析全部符号目标。
func parseSymbolSpecs(raws []string) ([]symbolSpec, error) {
	out := make([]symbolSpec, 0, len(raws))
	for _, raw := range raws {
		spec, err := parseSymbolSpec(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, spec)
	}
	return out, nil
}

// newRuleAnalyzer 根据规则检查器 ID 构造对应 go/analysis 分析器。
func newRuleAnalyzer(rule *catalog.Rule) (*analysis.Analyzer, error) {
	switch rule.Check {
	case "go.fatal-exit", "go.direct-print", "local.go.deny-call":
		return newDirectCallAnalyzer(rule)
	default:
		return newGoRuleAnalyzer(rule)
	}
}

// newDirectCallAnalyzer 根据 params.symbols 构造直接调用检查分析器。
func newDirectCallAnalyzer(rule *catalog.Rule) (*analysis.Analyzer, error) {
	raws, err := rule.Symbols()
	if err != nil {
		return nil, fmt.Errorf("规则 %s 的 symbols 参数无效: %w", rule.ID, err)
	}
	if len(raws) == 0 {
		return nil, fmt.Errorf("规则 %s 缺少 symbols 参数", rule.ID)
	}
	specs, err := parseSymbolSpecs(raws)
	if err != nil {
		return nil, fmt.Errorf("规则 %s: %w", rule.ID, err)
	}
	title := rule.Title
	return &analysis.Analyzer{
		Name:     "yofut_" + strings.ToLower(strings.ReplaceAll(rule.ID, "-", "_")),
		Doc:      title,
		Requires: []*analysis.Analyzer{inspect.Analyzer},
		Run: func(pass *analysis.Pass) (any, error) {
			_ = pass.ResultOf[inspect.Analyzer]
			runDirectCallAnalyzer(pass, specs, title)
			return nil, nil
		},
	}, nil
}

// runDirectCallAnalyzer 按真实类型解析目标调用，跳过测试文件与 main.main。
func runDirectCallAnalyzer(pass *analysis.Pass, specs []symbolSpec, title string) {
	info := pass.TypesInfo
	if info == nil {
		return
	}
	pkgAliases := map[types.Object]bool{}
	for _, file := range pass.Files {
		filename := pass.Fset.Position(file.Pos()).Filename
		if strings.HasSuffix(strings.ToLower(filename), "_test.go") {
			continue
		}
		for _, decl := range file.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.VAR {
				continue
			}
			for _, spec := range gd.Specs {
				if vs, ok := spec.(*ast.ValueSpec); ok {
					updateAliasesFromValueSpec(vs, info, specs, pkgAliases)
				}
			}
		}
	}
	for _, file := range pass.Files {
		filename := pass.Fset.Position(file.Pos()).Filename
		if strings.HasSuffix(strings.ToLower(filename), "_test.go") {
			continue
		}
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok {
				analyzeNode(decl, info, specs, cloneAliases(pkgAliases), pass, title)
				continue
			}
			if fd.Body == nil {
				continue
			}
			if isStartupMain(pass.Pkg.Name(), fd) {
				continue
			}
			analyzeNode(fd.Body, info, specs, cloneAliases(pkgAliases), pass, title)
		}
	}
}

// cloneAliases 复制包级直接别名集合，避免函数内重赋值污染其他函数。
func cloneAliases(src map[types.Object]bool) map[types.Object]bool {
	out := make(map[types.Object]bool, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

// isStartupMain 判断是否为启动入口 main.main，仅此函数按作用域豁免。
func isStartupMain(pkgName string, fd *ast.FuncDecl) bool {
	return pkgName == "main" && fd.Recv == nil && fd.Name.Name == "main"
}

// analyzeNode 按源码顺序跟踪局部函数变量直接别名并报告目标调用。
func analyzeNode(node ast.Node, info *types.Info, specs []symbolSpec,
	aliases map[types.Object]bool, pass *analysis.Pass, title string) {
	ast.Inspect(node, func(n ast.Node) bool {
		switch st := n.(type) {
		case *ast.AssignStmt:
			updateAliasesFromAssign(st, info, specs, aliases)
		case *ast.ValueSpec:
			updateAliasesFromValueSpec(st, info, specs, aliases)
		case *ast.CallExpr:
			if callMatches(st, info, specs, aliases) {
				pass.Report(analysis.Diagnostic{Pos: st.Fun.Pos(), Message: title})
			}
		}
		return true
	})
}

// updateAliasesFromAssign 按赋值顺序更新局部函数变量别名状态。
func updateAliasesFromAssign(st *ast.AssignStmt, info *types.Info, specs []symbolSpec, aliases map[types.Object]bool) {
	if len(st.Lhs) != len(st.Rhs) {
		return
	}
	for i, lhs := range st.Lhs {
		id, ok := unparen(lhs).(*ast.Ident)
		if !ok {
			continue
		}
		obj := identObject(id, info)
		if obj == nil {
			continue
		}
		if rhsIsTarget(st.Rhs[i], info, specs, aliases) {
			aliases[obj] = true
		} else {
			delete(aliases, obj)
		}
	}
}

// updateAliasesFromValueSpec 处理 var p = fmt.Println 形式的直接别名。
func updateAliasesFromValueSpec(st *ast.ValueSpec, info *types.Info, specs []symbolSpec, aliases map[types.Object]bool) {
	for i, name := range st.Names {
		obj := info.Defs[name]
		if obj == nil {
			obj = info.Uses[name]
		}
		if obj == nil {
			continue
		}
		target := false
		if i < len(st.Values) && rhsIsTarget(st.Values[i], info, specs, aliases) {
			target = true
		}
		if target {
			aliases[obj] = true
		} else {
			delete(aliases, obj)
		}
	}
}

// identObject 返回标识符对应的定义或使用对象。
func identObject(id *ast.Ident, info *types.Info) types.Object {
	if id.Name == "_" {
		return nil
	}
	if obj := info.Defs[id]; obj != nil {
		return obj
	}
	return info.Uses[id]
}

// rhsIsTarget 判断右值是否为目标函数、方法或已有直接别名。
func rhsIsTarget(e ast.Expr, info *types.Info, specs []symbolSpec, aliases map[types.Object]bool) bool {
	switch x := unparen(e).(type) {
	case *ast.Ident:
		obj := info.Uses[x]
		if obj == nil {
			return false
		}
		if v, ok := obj.(*types.Var); ok && aliases[v] {
			return true
		}
		return matchesObject(obj, specs)
	case *ast.SelectorExpr:
		obj := info.Uses[x.Sel]
		return matchesObject(obj, specs)
	}
	return false
}

// callMatches 判断调用表达式的函数目标是否命中规则且不是局部同名函数。
func callMatches(call *ast.CallExpr, info *types.Info, specs []symbolSpec, aliases map[types.Object]bool) bool {
	switch x := unparen(call.Fun).(type) {
	case *ast.Ident:
		obj := info.Uses[x]
		if obj == nil {
			return false
		}
		if v, ok := obj.(*types.Var); ok && aliases[v] {
			return true
		}
		return matchesObject(obj, specs)
	case *ast.SelectorExpr:
		obj := info.Uses[x.Sel]
		if obj == nil {
			return false
		}
		if v, ok := obj.(*types.Var); ok && aliases[v] {
			return true
		}
		return matchesObject(obj, specs)
	}
	return false
}

// unparen 去除表达式外层括号。
func unparen(e ast.Expr) ast.Expr {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			return e
		}
		e = p.X
	}
}

// matchesObject 按 go/types 对象与规则目标列表匹配。
func matchesObject(obj types.Object, specs []symbolSpec) bool {
	switch o := obj.(type) {
	case *types.Builtin:
		for _, sp := range specs {
			if sp.builtin != "" && sp.builtin == o.Name() {
				return true
			}
		}
	case *types.Func:
		return matchesFunc(o, specs)
	}
	return false
}

// matchesFunc 匹配包级函数或指定接收者类型的方法。
func matchesFunc(fn *types.Func, specs []symbolSpec) bool {
	if fn.Pkg() == nil {
		return false
	}
	pkgPath := fn.Pkg().Path()
	for _, sp := range specs {
		if sp.builtin != "" || sp.pkgPath != pkgPath || sp.name != fn.Name() {
			continue
		}
		sig, ok := fn.Type().(*types.Signature)
		if !ok {
			continue
		}
		recv := sig.Recv()
		if sp.recvType == "" {
			if recv == nil {
				return true
			}
			continue
		}
		if recv == nil {
			continue
		}
		t := recv.Type()
		if ptr, ok := t.(*types.Pointer); ok {
			t = ptr.Elem()
		}
		named, ok := t.(*types.Named)
		if !ok {
			continue
		}
		if named.Obj().Name() == sp.recvType {
			return true
		}
	}
	return false
}
