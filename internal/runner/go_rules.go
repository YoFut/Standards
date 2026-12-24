// 本文件实现 YF-GO-002 至 YF-GO-008 与 YF-DB-001 至 YF-DB-007 的 go/analysis 分析器。
package runner

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/tools/go/analysis"

	"github.com/YoFut/Standards/internal/catalog"
)

// newGoRuleAnalyzer 按规则检查器 ID 分派到具体 Go 语义分析器。
func newGoRuleAnalyzer(rule *catalog.Rule) (*analysis.Analyzer, error) {
	var run func(pass *analysis.Pass, rule *catalog.Rule)
	switch rule.Check {
	case "go.errcheck":
		run = runErrcheck
	case "go.context":
		run = runGoContext
	case "go.http-client":
		run = runHTTPClient
	case "go.unbounded-input":
		run = runUnboundedInput
	case "go.sync-copy":
		run = runSyncCopy
	case "go.domain-entity-types":
		run = runDomainEntityTypes
	case "go.unsafe-shell":
		run = runUnsafeShell
	case "db.sql-injection":
		run = runDBSQLInjection
	case "db.global-options":
		run = runDBGlobalOptions
	case "db.tx-external-write":
		run = runDBTxExternalWrite
	case "db.tx-network-wait":
		run = runDBTxNetworkWait
	case "db.rows-affected":
		run = runDBRowsAffected
	case "db.unbounded-query":
		run = runDBUnboundedQuery
	case "db.gin-bind-entity":
		run = runDBGinBindEntity
	default:
		return nil, fmt.Errorf("规则 %s 的检查器 %q 尚未实现", rule.ID, rule.Check)
	}
	title := rule.Title
	return &analysis.Analyzer{
		Name: "yofut_" + strings.ToLower(strings.ReplaceAll(rule.ID, "-", "_")),
		Doc:  title,
		Run: func(pass *analysis.Pass) (any, error) {
			run(pass, rule)
			return nil, nil
		},
	}, nil
}

// reportRule 以规则标题报告指定位置。
func reportRule(pass *analysis.Pass, rule *catalog.Rule, pos token.Pos) {
	pass.Report(analysis.Diagnostic{Pos: pos, Message: rule.Title})
}

// isTestFile 判断文件是否属于测试范围。
func isTestFile(pass *analysis.Pass, file *ast.File) bool {
	name := pass.Fset.Position(file.Pos()).Filename
	lower := strings.ToLower(filepath.ToSlash(name))
	return strings.HasSuffix(lower, "_test.go") || strings.Contains(lower, "/testdata/")
}

// walkProductionFiles 遍历非测试源码文件的声明。
func walkProductionFiles(pass *analysis.Pass, fn func(file *ast.File)) {
	for _, file := range pass.Files {
		if isTestFile(pass, file) {
			continue
		}
		fn(file)
	}
}

// callName 返回调用表达式的函数或方法名及接收者表达式。
func callName(call *ast.CallExpr) (string, ast.Expr, types.Object) {
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		return fun.Name, nil, nil
	case *ast.SelectorExpr:
		return fun.Sel.Name, fun.X, nil
	case *ast.IndexExpr:
		if sel, ok := fun.X.(*ast.SelectorExpr); ok {
			return sel.Sel.Name, sel.X, nil
		}
	}
	return "", nil, nil
}

// funcObject 返回调用目标的 *types.Func（若可解析）。
func funcObject(info *types.Info, call *ast.CallExpr) *types.Func {
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		if f, ok := info.Uses[fun].(*types.Func); ok {
			return f
		}
	case *ast.SelectorExpr:
		if f, ok := info.Uses[fun.Sel].(*types.Func); ok {
			return f
		}
	}
	return nil
}

// funcPkgName 返回函数所属包路径与名称。
func funcPkgName(fn *types.Func) (string, string) {
	if fn == nil || fn.Pkg() == nil {
		return "", ""
	}
	return fn.Pkg().Path(), fn.Name()
}

// callIsFunc 判断调用是否为指定包路径与函数名。
func callIsFunc(info *types.Info, call *ast.CallExpr, pkgPath, name string) bool {
	fn := funcObject(info, call)
	if fn == nil {
		return false
	}
	p, n := funcPkgName(fn)
	return p == pkgPath && n == name
}

// isMethodNamed 判断调用是否为指定方法名。
func isMethodNamed(call *ast.CallExpr, name string) bool {
	n, _, _ := callName(call)
	return n == name
}

// typeOfExpr 返回表达式类型，nil 安全。
func typeOfExpr(info *types.Info, expr ast.Expr) types.Type {
	if info == nil || expr == nil {
		return nil
	}
	return info.TypeOf(expr)
}

// derefType 递归去除指针类型。
func derefType(t types.Type) types.Type {
	for {
		ptr, ok := t.(*types.Pointer)
		if !ok {
			return t
		}
		t = ptr.Elem()
	}
}

// isContextType 判断是否为 context.Context 接口。
func isContextType(t types.Type) bool {
	if t == nil {
		return false
	}
	named, ok := t.(*types.Named)
	if !ok {
		return false
	}
	return named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "context" && named.Obj().Name() == "Context"
}

// hasContextParam 判断函数是否有 context.Context 参数。
func hasContextParam(info *types.Info, ft *ast.FuncType) bool {
	if ft == nil || ft.Params == nil {
		return false
	}
	for _, field := range ft.Params.List {
		t := typeOfExpr(info, field.Type)
		if t != nil && isContextType(t) {
			return true
		}
		if t != nil {
			if ptr, ok := t.(*types.Pointer); ok && isContextType(ptr.Elem()) {
				return true
			}
		}
	}
	return false
}

// callReturnsError 判断调用结果是否包含 error。
func callReturnsError(info *types.Info, call *ast.CallExpr) bool {
	t := typeOfExpr(info, call)
	if t == nil {
		return false
	}
	errorType := types.Universe.Lookup("error").Type()
	if types.Identical(t, errorType) {
		return true
	}
	if tuple, ok := t.(*types.Tuple); ok {
		for i := 0; i < tuple.Len(); i++ {
			if isErrorType(tuple.At(i).Type()) {
				return true
			}
		}
	}
	return false
}

// isErrorType 判断类型是否为 error 接口。
func isErrorType(t types.Type) bool {
	if t == nil {
		return false
	}
	errorType := types.Universe.Lookup("error").Type()
	return types.Identical(t, errorType)
}

// runErrcheck 实现 YF-GO-002：丢弃错误返回值。
func runErrcheck(pass *analysis.Pass, rule *catalog.Rule) {
	info := pass.TypesInfo
	if info == nil {
		return
	}
	walkProductionFiles(pass, func(file *ast.File) {
		ast.Inspect(file, func(n ast.Node) bool {
			switch st := n.(type) {
			case *ast.AssignStmt:
				if len(st.Lhs) != len(st.Rhs) {
					return true
				}
				for i, lhs := range st.Lhs {
					id, ok := unparen(lhs).(*ast.Ident)
					if !ok || id.Name != "_" {
						continue
					}
					call, ok := unparen(st.Rhs[i]).(*ast.CallExpr)
					if !ok {
						continue
					}
					if callReturnsError(info, call) {
						reportRule(pass, rule, call.Pos())
					}
				}
			case *ast.ExprStmt:
				call, ok := unparen(st.X).(*ast.CallExpr)
				if !ok || !callReturnsError(info, call) {
					return true
				}
				// 明确忽略常见清理关闭（显式处理例外），其余丢弃错误均报告。
				name, _, _ := callName(call)
				if name == "Close" || name == "stop" {
					return true
				}
				reportRule(pass, rule, call.Pos())
			}
			return true
		})
	})
}

// runGoContext 实现 YF-GO-003：请求链新建 Background/TODO 或未释放 cancel。
func runGoContext(pass *analysis.Pass, rule *catalog.Rule) {
	info := pass.TypesInfo
	if info == nil {
		return
	}
	walkProductionFiles(pass, func(file *ast.File) {
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			hasCtx := hasContextParam(info, fd.Type)
			cancelVars := map[types.Object]bool{}
			calledCancel := map[types.Object]bool{}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				switch st := n.(type) {
				case *ast.AssignStmt:
					if len(st.Rhs) == 1 && len(st.Lhs) >= 2 {
						if call, ok := unparen(st.Rhs[0]).(*ast.CallExpr); ok {
							name, _, _ := callName(call)
							if isFuncPkgCall(info, call, "context", "WithCancel") ||
								isFuncPkgCall(info, call, "context", "WithTimeout") ||
								isFuncPkgCall(info, call, "context", "WithDeadline") {
								_ = name
								if id, ok := unparen(st.Lhs[1]).(*ast.Ident); ok {
									if obj := info.Defs[id]; obj != nil {
										cancelVars[obj] = true
									} else if obj := info.Uses[id]; obj != nil {
										cancelVars[obj] = true
									}
								}
							}
						}
					}
				case *ast.ValueSpec:
					if len(st.Values) == 1 && len(st.Names) >= 2 {
						if call, ok := unparen(st.Values[0]).(*ast.CallExpr); ok {
							if isFuncPkgCall(info, call, "context", "WithCancel") ||
								isFuncPkgCall(info, call, "context", "WithTimeout") ||
								isFuncPkgCall(info, call, "context", "WithDeadline") {
								if obj := info.Defs[st.Names[1]]; obj != nil {
									cancelVars[obj] = true
								}
							}
						}
					}
				case *ast.CallExpr:
					if hasCtx && (isFuncPkgCall(info, st, "context", "Background") || isFuncPkgCall(info, st, "context", "TODO")) {
						reportRule(pass, rule, st.Pos())
					}
					if id, ok := unparen(st.Fun).(*ast.Ident); ok {
						if obj := info.Uses[id]; obj != nil && cancelVars[obj] {
							calledCancel[obj] = true
						}
					}
				}
				return true
			})
			for obj := range cancelVars {
				if !calledCancel[obj] && obj.Pos().IsValid() {
					reportRule(pass, rule, obj.Pos())
				}
			}
		}
	})
}

// isFuncPkgCall 判断调用是否为指定包路径的函数。
func isFuncPkgCall(info *types.Info, call *ast.CallExpr, pkgPath, name string) bool {
	fn := funcObject(info, call)
	if fn == nil {
		return false
	}
	p, n := funcPkgName(fn)
	return p == pkgPath && n == name
}

// runHTTPClient 实现 YF-GO-004：默认 HTTP 客户端、无上下文外呼与响应体泄漏。
func runHTTPClient(pass *analysis.Pass, rule *catalog.Rule) {
	info := pass.TypesInfo
	if info == nil {
		return
	}
	walkProductionFiles(pass, func(file *ast.File) {
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			respVars := map[types.Object]bool{}
			closedVars := map[types.Object]bool{}
			var responseCalls []*ast.CallExpr
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				switch st := n.(type) {
				case *ast.CompositeLit:
					t := typeOfExpr(info, st)
					if t != nil {
						named, ok := derefType(t).(*types.Named)
						if ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "net/http" && named.Obj().Name() == "Client" {
							hasTimeout := false
							for _, elt := range st.Elts {
								if kv, ok := elt.(*ast.KeyValueExpr); ok {
									if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Timeout" {
										hasTimeout = true
									}
								}
							}
							if !hasTimeout {
								reportRule(pass, rule, st.Pos())
							}
						}
					}
				case *ast.AssignStmt:
					if len(st.Rhs) == 1 && len(st.Lhs) >= 1 {
						if call, ok := unparen(st.Rhs[0]).(*ast.CallExpr); ok && returnsHTTPResponse(info, call) {
							if id, ok := unparen(st.Lhs[0]).(*ast.Ident); ok && id.Name != "_" {
								if obj := identObj(info, id); obj != nil {
									respVars[obj] = true
									responseCalls = append(responseCalls, call)
								}
							}
						}
					}
				case *ast.ValueSpec:
					for i, val := range st.Values {
						if call, ok := unparen(val).(*ast.CallExpr); ok && returnsHTTPResponse(info, call) {
							if i < len(st.Names) && st.Names[i].Name != "_" {
								if obj := info.Defs[st.Names[i]]; obj != nil {
									respVars[obj] = true
									responseCalls = append(responseCalls, call)
								}
							}
						}
					}
				case *ast.CallExpr:
					name, _, _ := callName(st)
					if isFuncPkgCall(info, st, "net/http", "Get") || isFuncPkgCall(info, st, "net/http", "Post") ||
						isFuncPkgCall(info, st, "net/http", "PostForm") || isFuncPkgCall(info, st, "net/http", "Head") {
						reportRule(pass, rule, st.Pos())
					}
					if isFuncPkgCall(info, st, "net/http", "NewRequest") {
						reportRule(pass, rule, st.Pos())
					}
					if name == "Close" {
						if sel, ok := unparen(st.Fun).(*ast.SelectorExpr); ok {
							if bodySel, ok := sel.X.(*ast.SelectorExpr); ok && bodySel.Sel.Name == "Body" {
								if id, ok := bodySel.X.(*ast.Ident); ok {
									if obj := info.Uses[id]; obj != nil {
										closedVars[obj] = true
									}
								}
							}
						}
					}
				}
				return true
			})
			for obj := range respVars {
				if !closedVars[obj] && obj.Pos().IsValid() {
					reportRule(pass, rule, obj.Pos())
				}
			}
			for _, c := range responseCalls {
				// 直接丢弃响应对象（未赋值且调用后无 Close）时也要报告；通过赋值变量检查覆盖。
				_ = c
			}
		}
	})
}

// identObj 返回标识符的定义或使用对象。
func identObj(info *types.Info, id *ast.Ident) types.Object {
	if obj := info.Defs[id]; obj != nil {
		return obj
	}
	return info.Uses[id]
}

// returnsHTTPResponse 判断调用是否返回 *http.Response。
func returnsHTTPResponse(info *types.Info, call *ast.CallExpr) bool {
	t := typeOfExpr(info, call)
	if t == nil {
		return false
	}
	check := func(tt types.Type) bool {
		named, ok := derefType(tt).(*types.Named)
		return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "net/http" && named.Obj().Name() == "Response"
	}
	if check(t) {
		return true
	}
	if tuple, ok := t.(*types.Tuple); ok && tuple.Len() > 0 {
		return check(tuple.At(0).Type())
	}
	return false
}

// runUnboundedInput 实现 YF-GO-005：无界 ReadAll、循环 go 与循环 Sleep。
func runUnboundedInput(pass *analysis.Pass, rule *catalog.Rule) {
	info := pass.TypesInfo
	if info == nil {
		return
	}
	walkProductionFiles(pass, func(file *ast.File) {
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			bounded := map[types.Object]bool{}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if as, ok := n.(*ast.AssignStmt); ok && len(as.Lhs) == len(as.Rhs) {
					for i, lhs := range as.Lhs {
						if id, ok := unparen(lhs).(*ast.Ident); ok {
							if obj := identObj(info, id); obj != nil {
								if isBoundedExpr(info, as.Rhs[i], bounded) {
									bounded[obj] = true
								}
							}
						}
					}
				}
				return true
			})
			var visit func(node ast.Node, loopDepth int)
			visit = func(node ast.Node, loopDepth int) {
				if node == nil {
					return
				}
				switch st := node.(type) {
				case *ast.ForStmt:
					if st.Body != nil {
						visit(st.Body, loopDepth+1)
					}
					if st.Init != nil {
						visit(st.Init, loopDepth)
					}
					return
				case *ast.RangeStmt:
					if st.Body != nil {
						visit(st.Body, loopDepth+1)
					}
					return
				case *ast.CallExpr:
					if isFuncPkgCall(info, st, "io", "ReadAll") || isFuncPkgCall(info, st, "io/ioutil", "ReadAll") {
						if len(st.Args) > 0 && !isBoundedExpr(info, st.Args[0], bounded) {
							reportRule(pass, rule, st.Pos())
						}
					}
					if loopDepth > 0 && isFuncPkgCall(info, st, "time", "Sleep") {
						reportRule(pass, rule, st.Pos())
					}
				case *ast.GoStmt:
					if loopDepth > 0 {
						reportRule(pass, rule, st.Pos())
					}
				}
				ast.Inspect(node, func(child ast.Node) bool {
					if child == node {
						return true
					}
					switch child.(type) {
					case *ast.ForStmt, *ast.RangeStmt:
						visit(child, loopDepth)
						return false
					}
					visit(child, loopDepth)
					return false
				})
			}
			_ = visit
			// 简化遍历：使用栈式深度统计。
			var walk func(n ast.Node, depth int)
			walk = func(n ast.Node, depth int) {
				ast.Inspect(n, func(x ast.Node) bool {
					if x == nil {
						return false
					}
					switch st := x.(type) {
					case *ast.ForStmt:
						if st.Body != nil {
							walk(st.Body, depth+1)
						}
						return false
					case *ast.RangeStmt:
						if st.Body != nil {
							walk(st.Body, depth+1)
						}
						return false
					case *ast.GoStmt:
						if depth > 0 {
							reportRule(pass, rule, st.Pos())
						}
					case *ast.CallExpr:
						if isFuncPkgCall(info, st, "io", "ReadAll") || isFuncPkgCall(info, st, "io/ioutil", "ReadAll") {
							if len(st.Args) > 0 && !isBoundedExpr(info, st.Args[0], bounded) {
								reportRule(pass, rule, st.Pos())
							}
						}
						if depth > 0 && isFuncPkgCall(info, st, "time", "Sleep") {
							reportRule(pass, rule, st.Pos())
						}
					}
					return true
				})
			}
			walk(fd.Body, 0)
		}
	})
}

// isBoundedExpr 判断表达式是否为显式有界读取包装。
func isBoundedExpr(info *types.Info, expr ast.Expr, bounded map[types.Object]bool) bool {
	switch e := unparen(expr).(type) {
	case *ast.Ident:
		if obj := info.Uses[e]; obj != nil && bounded[obj] {
			return true
		}
		return false
	case *ast.CallExpr:
		name, _, _ := callName(e)
		switch name {
		case "LimitReader", "MaxBytesReader", "NewReader", "NewSectionReader":
			return true
		}
		return false
	}
	return false
}

// runSyncCopy 实现 YF-GO-006：复制包含同步原语的值。
func runSyncCopy(pass *analysis.Pass, rule *catalog.Rule) {
	info := pass.TypesInfo
	if info == nil {
		return
	}
	walkProductionFiles(pass, func(file *ast.File) {
		ast.Inspect(file, func(n ast.Node) bool {
			switch st := n.(type) {
			case *ast.AssignStmt:
				if len(st.Lhs) == len(st.Rhs) {
					for i, rhs := range st.Rhs {
						if isCompositeLit(rhs) {
							continue
						}
						if t := typeOfExpr(info, rhs); t != nil && typeContainsSync(t) {
							reportRule(pass, rule, rhs.Pos())
						}
						_ = i
					}
				}
			case *ast.ValueSpec:
				for i, val := range st.Values {
					if i < len(st.Values) && !isCompositeLit(val) {
						if t := typeOfExpr(info, val); t != nil && typeContainsSync(t) {
							reportRule(pass, rule, val.Pos())
						}
					}
				}
			case *ast.RangeStmt:
				if st.Value != nil {
					if t := typeOfExpr(info, st.Value); t != nil && typeContainsSync(t) {
						reportRule(pass, rule, st.Value.Pos())
					}
				}
			case *ast.CallExpr:
				for _, arg := range st.Args {
					if isCompositeLit(arg) {
						continue
					}
					if t := typeOfExpr(info, arg); t != nil && typeContainsSync(t) {
						reportRule(pass, rule, arg.Pos())
					}
				}
			}
			return true
		})
	})
}

// isCompositeLit 判断表达式是否为复合字面量或取地址复合字面量。
func isCompositeLit(e ast.Expr) bool {
	e = unparen(e)
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.AND {
		e = unparen(u.X)
	}
	_, ok := e.(*ast.CompositeLit)
	return ok
}

// typeContainsSync 判断类型值本身是否包含 sync.Mutex 等同步原语。
func typeContainsSync(t types.Type) bool {
	visited := map[types.Type]bool{}
	var check func(tt types.Type) bool
	check = func(tt types.Type) bool {
		if tt == nil || visited[tt] {
			return false
		}
		visited[tt] = true
		switch x := tt.(type) {
		case *types.Pointer:
			return false
		case *types.Named:
			if x.Obj().Pkg() != nil && x.Obj().Pkg().Path() == "sync" {
				switch x.Obj().Name() {
				case "Mutex", "RWMutex", "WaitGroup", "Once", "Cond":
					return true
				}
			}
			return check(x.Underlying())
		case *types.Struct:
			for i := 0; i < x.NumFields(); i++ {
				if check(x.Field(i).Type()) {
					return true
				}
			}
		case *types.Array:
			return check(x.Elem())
		}
		return false
	}
	return check(t)
}

// isEntityStruct 判断结构体是否为领域实体（名称后缀或带 gorm 标签）。
func isEntityStruct(t types.Type) bool {
	named, ok := derefType(t).(*types.Named)
	if !ok {
		return false
	}
	name := named.Obj().Name()
	for _, suffix := range []string{"Entity", "Model", "Record", "Persistent"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	st, ok := named.Underlying().(*types.Struct)
	if !ok {
		return false
	}
	for i := 0; i < st.NumFields(); i++ {
		if strings.Contains(st.Tag(i), "gorm:") {
			return true
		}
	}
	return false
}

// runDomainEntityTypes 实现 YF-GO-007：实体弱类型映射与未校验类型断言。
func runDomainEntityTypes(pass *analysis.Pass, rule *catalog.Rule) {
	info := pass.TypesInfo
	if info == nil {
		return
	}
	walkProductionFiles(pass, func(file *ast.File) {
		// 领域结构体 map[string]any 字段。
		for _, decl := range file.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok {
					continue
				}
				// 通过 AST 结构体标签与类型名判定领域实体。
				entity := strings.HasSuffix(ts.Name.Name, "Entity") || strings.HasSuffix(ts.Name.Name, "Model") || strings.HasSuffix(ts.Name.Name, "Record")
				for _, field := range st.Fields.List {
					if field.Tag != nil && strings.Contains(field.Tag.Value, "gorm:") {
						entity = true
					}
				}
				if !entity {
					continue
				}
				for _, field := range st.Fields.List {
					if isMapStringAny(info, field.Type) {
						reportRule(pass, rule, field.Pos())
					}
				}
			}
		}
		// 未校验的单返回类型断言：找出逗号 ok 形式的位置集合。
		checked := map[*ast.TypeAssertExpr]bool{}
		ast.Inspect(file, func(n ast.Node) bool {
			switch st := n.(type) {
			case *ast.AssignStmt:
				if len(st.Lhs) == 2 && len(st.Rhs) == 1 {
					if ta, ok := unparen(st.Rhs[0]).(*ast.TypeAssertExpr); ok && ta.Type != nil {
						checked[ta] = true
					}
				}
			case *ast.ValueSpec:
				if len(st.Names) == 2 && len(st.Values) == 1 {
					if ta, ok := unparen(st.Values[0]).(*ast.TypeAssertExpr); ok && ta.Type != nil {
						checked[ta] = true
					}
				}
			}
			return true
		})
		ast.Inspect(file, func(n ast.Node) bool {
			ta, ok := n.(*ast.TypeAssertExpr)
			if !ok || ta.Type == nil {
				return true
			}
			if !checked[ta] {
				reportRule(pass, rule, ta.Pos())
			}
			return true
		})
	})
}

// isMapStringAny 判断类型是否为 map[string]any/interface{}。
func isMapStringAny(info *types.Info, expr ast.Expr) bool {
	t := typeOfExpr(info, expr)
	if t == nil {
		return false
	}
	t = types.Unalias(t)
	for {
		named, ok := t.(*types.Named)
		if !ok {
			break
		}
		t = named.Underlying()
	}
	m, ok := t.Underlying().(*types.Map)
	if !ok {
		return false
	}
	if b, ok := m.Key().(*types.Basic); !ok || b.Kind() != types.String {
		return false
	}
	iface, ok := m.Elem().Underlying().(*types.Interface)
	return ok && iface.Empty()
}

// runUnsafeShell 实现 YF-GO-008：unsafe 使用与 shell 字符串拼接。
func runUnsafeShell(pass *analysis.Pass, rule *catalog.Rule) {
	info := pass.TypesInfo
	if info == nil {
		return
	}
	walkProductionFiles(pass, func(file *ast.File) {
		unsafeImported := false
		for _, imp := range file.Imports {
			if imp.Path != nil && strings.Trim(imp.Path.Value, `"`) == "unsafe" {
				unsafeImported = true
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch st := n.(type) {
			case *ast.SelectorExpr:
				if unsafeImported {
					if id, ok := st.X.(*ast.Ident); ok && id.Name == "unsafe" {
						reportRule(pass, rule, st.Pos())
					}
				}
			case *ast.CallExpr:
				if isFuncPkgCall(info, st, "os/exec", "Command") && len(st.Args) > 0 {
					shellCmd := false
					if lit, ok := unparen(st.Args[0]).(*ast.BasicLit); ok && lit.Kind == token.STRING {
						v := strings.ToLower(strings.Trim(lit.Value, `"`))
						switch v {
						case "sh", "bash", "cmd", "cmd.exe", "powershell", "powershell.exe", "/bin/sh":
							shellCmd = true
						}
					}
					dynamic := false
					for _, arg := range st.Args[1:] {
						if isDynamicStringExpr(info, arg) {
							dynamic = true
						}
					}
					if shellCmd && (dynamic || len(st.Args) >= 3) {
						reportRule(pass, rule, st.Pos())
					} else if dynamic && len(st.Args) > 1 {
						// 参数中包含拼接/格式化字符串也视为拼接外部输入。
						reportRule(pass, rule, st.Pos())
					}
				}
			}
			return true
		})
	})
}

// isDynamicStringExpr 判断表达式是否包含非常量字符串拼接或格式化。
func isDynamicStringExpr(info *types.Info, expr ast.Expr) bool {
	switch e := unparen(expr).(type) {
	case *ast.BasicLit:
		return false
	case *ast.Ident:
		if obj := info.Uses[e]; obj != nil {
			if _, ok := obj.(*types.Const); ok {
				return false
			}
		}
		return true
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			return !isConstantString(info, e.X) || !isConstantString(info, e.Y)
		}
		return true
	case *ast.CallExpr:
		name, _, _ := callName(e)
		if name == "Sprintf" || name == "Sprint" || name == "Sprintln" || name == "Join" {
			return true
		}
		return true
	}
	return false
}

// isConstantString 判断表达式是否可静态确定为常量字符串。
func isConstantString(info *types.Info, expr ast.Expr) bool {
	switch e := unparen(expr).(type) {
	case *ast.BasicLit:
		return e.Kind == token.STRING
	case *ast.Ident:
		if obj := info.Uses[e]; obj != nil {
			if c, ok := obj.(*types.Const); ok {
				return c.Val().Kind() == constant.String
			}
		}
	}
	return false
}

// ---- GORM 规则公共辅助 ----

// isGormDBType 判断是否为 *gorm.io/gorm.DB。
func isGormDBType(t types.Type) bool {
	named, ok := derefType(t).(*types.Named)
	if !ok || named.Obj().Pkg() == nil {
		return false
	}
	return named.Obj().Pkg().Path() == "gorm.io/gorm" && named.Obj().Name() == "DB"
}

// exprIsGormDB 判断表达式类型是否为 gorm DB。
func exprIsGormDB(info *types.Info, expr ast.Expr) bool {
	t := typeOfExpr(info, expr)
	return t != nil && isGormDBType(t)
}

// gormMethodCall 判断调用是否为 gorm DB 上的指定方法之一。
func gormMethodCall(info *types.Info, call *ast.CallExpr, methods ...string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	name := sel.Sel.Name
	want := false
	for _, m := range methods {
		if m == name {
			want = true
			break
		}
	}
	if !want {
		return false
	}
	return exprIsGormDB(info, sel.X)
}

// isConstSQLArg 判断参数是否为常量字符串（不含拼接/格式化）。
func isConstSQLArg(info *types.Info, expr ast.Expr) bool {
	return isConstantString(info, expr)
}

// runDBSQLInjection 实现 YF-DB-001。
func runDBSQLInjection(pass *analysis.Pass, rule *catalog.Rule) {
	info := pass.TypesInfo
	if info == nil {
		return
	}
	walkProductionFiles(pass, func(file *ast.File) {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if gormMethodCall(info, call, "Raw", "Exec") && len(call.Args) > 0 {
				if !isConstSQLArg(info, call.Args[0]) {
					reportRule(pass, rule, call.Pos())
				}
			}
			if gormMethodCall(info, call, "Where", "Order", "Select", "Joins", "Table", "Expr", "Not", "Or") && len(call.Args) > 0 {
				if !isConstSQLArg(info, call.Args[0]) {
					reportRule(pass, rule, call.Pos())
				}
			}
			// database/sql 直接拼接或格式化查询。
			name, _, _ := callName(call)
			if name == "Query" || name == "QueryContext" || name == "Exec" || name == "ExecContext" || name == "QueryRow" || name == "QueryRowContext" {
				if len(call.Args) > 0 {
					idx := 0
					if strings.HasSuffix(name, "Context") && len(call.Args) > 1 {
						idx = 1
					}
					if idx < len(call.Args) && !isConstSQLArg(info, call.Args[idx]) && !gormMethodCall(info, call, "Raw", "Exec") {
						if sel, ok := call.Fun.(*ast.SelectorExpr); ok && exprIsGormDB(info, sel.X) {
							// 已由 GORM 分支处理
						} else {
							reportRule(pass, rule, call.Pos())
						}
					}
				}
			}
			return true
		})
	})
}

// isMigrationPath 判断是否位于独立迁移或维护工具目录。
func isMigrationPath(pass *analysis.Pass, pos token.Pos) bool {
	name := strings.ToLower(filepath.ToSlash(pass.Fset.Position(pos).Filename))
	parts := strings.Split(name, "/")
	for _, p := range parts {
		switch p {
		case "migration", "migrations", "migrate", "tools", "maintenance":
			return true
		}
	}
	return false
}

// runDBGlobalOptions 实现 YF-DB-002。
func runDBGlobalOptions(pass *analysis.Pass, rule *catalog.Rule) {
	info := pass.TypesInfo
	if info == nil {
		return
	}
	walkProductionFiles(pass, func(file *ast.File) {
		if isMigrationPath(pass, file.Pos()) {
			return
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if gormMethodCall(info, call, "AllowGlobalUpdate", "Unscoped", "SkipHooks", "AutoMigrate") {
				reportRule(pass, rule, call.Pos())
			}
			// db.AutoMigrate 形如 db.AutoMigrate(&X{}) 也匹配 gormMethodCall。
			return true
		})
	})
}

// txCallbackInfo 描述 GORM Transaction 回调参数与别名。
type txCallbackInfo struct {
	allowed map[types.Object]bool
	lit     *ast.FuncLit
}

// collectTxCallbacks 查找文件中的 Transaction 回调及允许的事务句柄对象集合。
func collectTxCallbacks(info *types.Info, file *ast.File) []txCallbackInfo {
	var out []txCallbackInfo
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || !gormMethodCall(info, call, "Transaction") || len(call.Args) == 0 {
			return true
		}
		lit, ok := unparen(call.Args[0]).(*ast.FuncLit)
		if !ok {
			return true
		}
		allowed := map[types.Object]bool{}
		if lit.Type != nil && lit.Type.Params != nil {
			for _, field := range lit.Type.Params.List {
				for _, name := range field.Names {
					if obj := info.Defs[name]; obj != nil {
						allowed[obj] = true
					}
				}
			}
		}
		// 解析回调内事务句柄别名（如 t := tx）。
		if lit.Body != nil {
			ast.Inspect(lit.Body, func(x ast.Node) bool {
				as, ok := x.(*ast.AssignStmt)
				if !ok || len(as.Lhs) != len(as.Rhs) {
					return true
				}
				for i, rhs := range as.Rhs {
					id, ok := unparen(rhs).(*ast.Ident)
					if !ok {
						continue
					}
					obj := info.Uses[id]
					if obj != nil && allowed[obj] {
						if lhs, ok := unparen(as.Lhs[i]).(*ast.Ident); ok {
							if def := identObj(info, lhs); def != nil {
								allowed[def] = true
							}
						}
					}
				}
				return true
			})
		}
		out = append(out, txCallbackInfo{allowed: allowed, lit: lit})
		return true
	})
	return out
}

// rootReceiverObject 查找调用链接收者表达式的根变量对象。
func rootReceiverObject(info *types.Info, expr ast.Expr) types.Object {
	switch e := expr.(type) {
	case *ast.Ident:
		return info.Uses[e]
	case *ast.SelectorExpr:
		return rootReceiverObject(info, e.X)
	case *ast.CallExpr:
		if sel, ok := e.Fun.(*ast.SelectorExpr); ok {
			return rootReceiverObject(info, sel.X)
		}
	}
	return nil
}

// runDBTxExternalWrite 实现 YF-DB-003：事务回调中使用外部 DB 写入。
func runDBTxExternalWrite(pass *analysis.Pass, rule *catalog.Rule) {
	info := pass.TypesInfo
	if info == nil {
		return
	}
	walkProductionFiles(pass, func(file *ast.File) {
		for _, cb := range collectTxCallbacks(info, file) {
			if cb.lit.Body == nil {
				continue
			}
			ast.Inspect(cb.lit.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if !gormMethodCall(info, call, "Create", "CreateInBatches", "Save", "Update", "Updates", "Delete", "Exec", "FirstOrCreate") {
					return true
				}
				sel, _ := call.Fun.(*ast.SelectorExpr)
				if sel == nil {
					return true
				}
				root := rootReceiverObject(info, sel.X)
				if root != nil && !cb.allowed[root] {
					reportRule(pass, rule, call.Pos())
				}
				return true
			})
		}
	})
}

// runDBTxNetworkWait 实现 YF-DB-004：事务内等待网络或设备回执。
func runDBTxNetworkWait(pass *analysis.Pass, rule *catalog.Rule) {
	info := pass.TypesInfo
	if info == nil {
		return
	}
	waitName := regexp.MustCompile(`(?i)(mqtt|publish|wait.*(ack|receipt)|receipt|device.*ack)`)
	walkProductionFiles(pass, func(file *ast.File) {
		for _, cb := range collectTxCallbacks(info, file) {
			if cb.lit.Body == nil {
				continue
			}
			ast.Inspect(cb.lit.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if isFuncPkgCall(info, call, "net/http", "Get") || isFuncPkgCall(info, call, "net/http", "Post") ||
					isFuncPkgCall(info, call, "time", "Sleep") {
					reportRule(pass, rule, call.Pos())
					return true
				}
				name, _, _ := callName(call)
				if name == "Do" || waitName.MatchString(name) {
					// HTTP Client.Do 或等待回执名称。
					if name == "Do" {
						if sel, ok := call.Fun.(*ast.SelectorExpr); ok && exprIsHTTPClient(sel.X) {
							reportRule(pass, rule, call.Pos())
						}
					} else {
						reportRule(pass, rule, call.Pos())
					}
				}
				if fn := funcObject(info, call); fn != nil && fn.Pkg() != nil {
					if strings.Contains(strings.ToLower(fn.Pkg().Path()), "mqtt") || waitName.MatchString(fn.Name()) {
						reportRule(pass, rule, call.Pos())
					}
				}
				return true
			})
		}
	})
}

// exprIsHTTPClient 判断表达式类型是否为 http.Client 或其指针。
func exprIsHTTPClient(expr ast.Expr) bool {
	if sel, ok := expr.(*ast.SelectorExpr); ok {
		if id, ok := sel.X.(*ast.Ident); ok && id.Name == "http" && sel.Sel.Name == "Client" {
			return true
		}
	}
	return false
}

// chainMethods 收集调用链上的方法名，从外到内。
func chainMethods(call *ast.CallExpr) []string {
	var out []string
	cur := ast.Expr(call)
	for {
		switch e := cur.(type) {
		case *ast.CallExpr:
			if sel, ok := e.Fun.(*ast.SelectorExpr); ok {
				out = append(out, sel.Sel.Name)
				cur = sel.X
			} else {
				return out
			}
		case *ast.SelectorExpr:
			out = append(out, e.Sel.Name)
			cur = e.X
		default:
			return out
		}
	}
}

// runDBRowsAffected 实现 YF-DB-005：条件更新忽略 RowsAffected 或 Error。
func runDBRowsAffected(pass *analysis.Pass, rule *catalog.Rule) {
	info := pass.TypesInfo
	if info == nil {
		return
	}
	walkProductionFiles(pass, func(file *ast.File) {
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			parents := map[ast.Node]ast.Node{}
			var stack []ast.Node
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if n == nil {
					if len(stack) > 0 {
						stack = stack[:len(stack)-1]
					}
					return true
				}
				if len(stack) > 0 {
					parents[n] = stack[len(stack)-1]
				}
				stack = append(stack, n)
				return true
			})
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				methods := chainMethods(call)
				if !containsString(methods, "Update") && !containsString(methods, "Updates") &&
					!containsString(methods, "UpdateColumn") && !containsString(methods, "UpdateColumns") {
					return true
				}
				if !containsString(methods, "Where") && !containsString(methods, "Model") {
					return true
				}
				if !exprIsGormDB(info, call) {
					return true
				}
				// 查找父语句。
				var assign *ast.AssignStmt
				var stmt ast.Node
				for cur := ast.Node(call); cur != nil; cur = parents[cur] {
					if stmt == nil {
						if _, ok := cur.(*ast.ExprStmt); ok {
							stmt = cur
						}
					}
					if as, ok := cur.(*ast.AssignStmt); ok {
						assign = as
						break
					}
					if _, ok := cur.(*ast.ExprStmt); ok {
						break
					}
				}
				if assign == nil {
					// 结果被丢弃、仅链式访问 Error 等：未核对 RowsAffected。
					reportRule(pass, rule, call.Pos())
					return true
				}
				// 找到接收结果的变量并检查函数内是否同时使用 RowsAffected 与 Error。
				var obj types.Object
				for i, rhs := range assign.Rhs {
					if rhs == call && i < len(assign.Lhs) {
						if id, ok := unparen(assign.Lhs[i]).(*ast.Ident); ok {
							obj = identObj(info, id)
						}
					}
				}
				if obj == nil {
					reportRule(pass, rule, call.Pos())
					return true
				}
				usesRows, usesErr := false, false
				ast.Inspect(fd.Body, func(x ast.Node) bool {
					sel, ok := x.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					if id, ok := sel.X.(*ast.Ident); ok && identObj(info, id) == obj {
						switch sel.Sel.Name {
						case "RowsAffected":
							usesRows = true
						case "Error":
							usesErr = true
						}
					}
					return true
				})
				if !usesRows || !usesErr {
					reportRule(pass, rule, call.Pos())
				}
				return true
			})
		}
	})
}

// containsString 判断切片是否包含字符串。
func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// runDBUnboundedQuery 实现 YF-DB-006：Save 全字段覆盖与无上限 Find。
func runDBUnboundedQuery(pass *analysis.Pass, rule *catalog.Rule) {
	info := pass.TypesInfo
	if info == nil {
		return
	}
	walkProductionFiles(pass, func(file *ast.File) {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if gormMethodCall(info, call, "Save") {
				reportRule(pass, rule, call.Pos())
				return true
			}
			if gormMethodCall(info, call, "Find") {
				methods := chainMethods(call)
				bounded := false
				for _, m := range methods {
					switch m {
					case "Limit", "First", "Take", "Offset", "Scan":
						bounded = true
					}
				}
				if !bounded {
					reportRule(pass, rule, call.Pos())
				}
			}
			return true
		})
	})
}

// runDBGinBindEntity 实现 YF-DB-007：Gin 直接绑定持久化实体后写库。
func runDBGinBindEntity(pass *analysis.Pass, rule *catalog.Rule) {
	info := pass.TypesInfo
	if info == nil {
		return
	}
	walkProductionFiles(pass, func(file *ast.File) {
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			// 收集函数内写库的目标变量对象。
			writeVars := map[types.Object]bool{}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || !gormMethodCall(info, call, "Create", "Save", "Update", "Updates") {
					return true
				}
				for _, arg := range call.Args {
					arg = unparen(arg)
					if u, ok := arg.(*ast.UnaryExpr); ok && u.Op == token.AND {
						arg = unparen(u.X)
					}
					if id, ok := arg.(*ast.Ident); ok {
						if obj := info.Uses[id]; obj != nil {
							writeVars[obj] = true
						}
					}
				}
				return true
			})
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				name, _, _ := callName(call)
				if name != "ShouldBindJSON" && name != "BindJSON" && name != "ShouldBind" && name != "MustBindWith" {
					return true
				}
				if len(call.Args) == 0 {
					return true
				}
				arg := unparen(call.Args[0])
				if u, ok := arg.(*ast.UnaryExpr); ok && u.Op == token.AND {
					arg = unparen(u.X)
				}
				id, ok := arg.(*ast.Ident)
				if !ok {
					return true
				}
				obj := info.Uses[id]
				if obj == nil || !writeVars[obj] {
					return true
				}
				t := obj.Type()
				if t != nil && isEntityStruct(t) {
					reportRule(pass, rule, call.Pos())
				}
				return true
			})
		}
	})
}
