// 本文件使用标准库 go/parser、go/ast、go/token 实现 Go 基础语法级分析。
//
// 基础分析不启动外部进程，不宣称具备完整类型语义；它定位直接调用、显式模式与
// 本地声明/导入别名范围，为 basic 模式与 auto/native 提供可保留的基础证据。
package runner

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/progress"
	"github.com/YoFut/Standards/internal/report"
)

// goBasicContext 保存基础 Go 分析过程状态。
type goBasicContext struct {
	root  string
	rules []planRule
	byChk map[string]planRule
	res   engineResult
	seen  map[string]bool
	errs  map[string]bool // 本地返回 error 的函数
}

// analyzeGoBasic 对生产 Go 文件执行基础语法级规则检查。
func analyzeGoBasic(ctx context.Context, root string, matched []config.File, rules []planRule, opt Options) engineResult {
	gd := &goBasicContext{root: root, rules: rules, byChk: map[string]planRule{}, seen: map[string]bool{}, errs: map[string]bool{}}
	for _, pr := range rules {
		gd.byChk[pr.Rule.Check] = pr
	}
	gd.res.Evidence = append(gd.res.Evidence, report.Evidence{
		Kind: "builtin", Level: "syntax", Source: "go/parser+go/ast",
		Detail: "基础 Go 语法与本地作用域/导入别名分析；不等同完整 go/types 语义",
	})
	var prodFiles []config.File
	for _, f := range matched {
		if strings.HasSuffix(strings.ToLower(f.Rel), "_test.go") || !strings.HasSuffix(strings.ToLower(f.Rel), ".go") {
			continue
		}
		prodFiles = append(prodFiles, f)
	}
	emitProgress(opt, progress.Event{Phase: "engine", Engine: "go.types", Message: "解析 Go 源码", LocalDone: 0, LocalTotal: len(prodFiles), Unit: "files"})
	for idx, f := range prodFiles {
		if ctx.Err() != nil {
			gd.res.Failures = append(gd.res.Failures, report.Failure{Kind: "tool", Path: f.Rel, Message: "Go 基础分析被取消: " + ctx.Err().Error()})
			break
		}
		emitProgress(opt, progress.Event{Phase: "engine", Engine: "go.types", Message: "解析 Go 源码", LocalDone: idx, LocalTotal: len(prodFiles), Unit: "files"})
		data, exists, err := safeReadRootFile(root, f.Rel)
		if err != nil {
			gd.res.Failures = append(gd.res.Failures, report.Failure{Kind: "config", Path: f.Rel, Message: err.Error()})
			continue
		}
		if !exists {
			continue
		}
		fset := token.NewFileSet()
		file, parseErr := parser.ParseFile(fset, f.Rel, data, parser.ParseComments)
		if parseErr != nil {
			gd.res.Failures = append(gd.res.Failures, report.Failure{
				Kind: "parse", Path: f.Rel, Message: "Go 源码解析失败: " + truncateText(parseErr.Error(), 300), ReasonCode: "parse_error",
			})
			continue
		}
		analyzeGoBasicFile(gd, fset, file, f.Rel)
	}
	if gd.res.DiagnosticsReady() && len(gd.res.Failures) > 0 {
		// 保留已发现诊断，故障由 report 退出码 2 表达。
	}
	return gd.res
}

// DiagnosticsReady 占位用于表达证据与诊断可同时存在，不丢弃已收集结果。
func (r *engineResult) DiagnosticsReady() bool { return true }

func analyzeGoBasicFile(gd *goBasicContext, fset *token.FileSet, file *ast.File, rel string) {
	imports := map[string]string{}
	dotImports := map[string]bool{}
	for _, spec := range file.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		alias := ""
		if spec.Name != nil {
			alias = spec.Name.Name
		} else {
			parts := strings.Split(p, "/")
			alias = parts[len(parts)-1]
		}
		if alias == "_" {
			continue
		}
		if alias == "." {
			dotImports[p] = true
			continue
		}
		imports[alias] = p
	}
	posOf := func(pos token.Pos) (int, int) {
		p := fset.Position(pos)
		return p.Line, p.Column
	}
	add := func(ruleID string, pos token.Pos, symbol string) {
		line, col := posOf(pos)
		key := fmt.Sprintf("%s|%s|%d|%d|%s", ruleID, rel, line, col, symbol)
		if gd.seen[key] {
			return
		}
		gd.seen[key] = true
		gd.res.Diags = append(gd.res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: line, Column: col, Symbol: symbol, Origin: diagOriginSyntax})
	}
	// 预扫描本地函数是否返回 error。
	for _, decl := range file.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Recv != nil || fd.Type.Results == nil {
			continue
		}
		for _, field := range fd.Type.Results.List {
			if id, ok := field.Type.(*ast.Ident); ok && id.Name == "error" {
				gd.errs[fd.Name.Name] = true
			}
		}
	}
	// 预扫描本地类型：Entity 判定与 sync 值类型。
	entityTypes := map[string]bool{}
	syncTypes := map[string]bool{}
	for _, decl := range file.Decls {
		gd2, ok := decl.(*ast.GenDecl)
		if !ok || gd2.Tok != token.TYPE {
			continue
		}
		for _, sp := range gd2.Specs {
			ts, ok := sp.(*ast.TypeSpec)
			if !ok {
				continue
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				continue
			}
			hasMapAny := false
			hasSync := false
			for _, field := range st.Fields.List {
				if isBasicMapStringAny(field.Type) && strings.Contains(strings.ToLower(ts.Name.Name), "entity") {
					hasMapAny = true
				}
				if isSyncFieldType(field.Type) {
					hasSync = true
				}
			}
			if hasMapAny {
				entityTypes[ts.Name.Name] = true
				if pr, ok := gd.byChk["go.domain-entity-types"]; ok {
					add(pr.Rule.ID, ts.Name.Pos(), ts.Name.Name)
				}
			}
			if hasSync {
				syncTypes[ts.Name.Name] = true
			}
		}
	}
	for _, decl := range file.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if fd.Body == nil {
			continue
		}
		symbol := fd.Name.Name
		isMain := file.Name.Name == "main" && fd.Recv == nil && fd.Name.Name == "main"
		// 收集函数局部遮蔽别名与参数值类型。
		shadow := map[string]bool{}
		localTypes := map[string]string{}
		for _, field := range fd.Type.Params.List {
			if id, ok := field.Type.(*ast.Ident); ok && syncTypes[id.Name] {
				for _, nm := range field.Names {
					localTypes[nm.Name] = id.Name
					if pr, ok2 := gd.byChk["go.sync-copy"]; ok2 {
						add(pr.Rule.ID, nm.Pos(), symbol)
					}
				}
			}
			for _, nm := range field.Names {
				shadow[nm.Name] = true
			}
		}
		if fd.Recv != nil {
			for _, field := range fd.Recv.List {
				for _, nm := range field.Names {
					shadow[nm.Name] = true
				}
			}
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch st := n.(type) {
			case *ast.AssignStmt:
				if st.Tok == token.DEFINE {
					for _, lhs := range st.Lhs {
						if id, ok := lhs.(*ast.Ident); ok {
							shadow[id.Name] = true
						}
					}
				}
				if len(st.Lhs) == len(st.Rhs) {
					for i, lhs := range st.Lhs {
						id, ok := lhs.(*ast.Ident)
						if !ok || id.Name == "_" {
							continue
						}
						rhsID, ok := st.Rhs[i].(*ast.Ident)
						if !ok {
							continue
						}
						if typ, ok := localTypes[rhsID.Name]; ok {
							localTypes[id.Name] = typ
							if pr, ok2 := gd.byChk["go.sync-copy"]; ok2 {
								add(pr.Rule.ID, id.Pos(), symbol)
							}
						}
					}
				}
			case *ast.ValueSpec:
				for _, nm := range st.Names {
					shadow[nm.Name] = true
				}
			case *ast.RangeStmt:
				for _, e := range []ast.Expr{st.Key, st.Value} {
					if id, ok := e.(*ast.Ident); ok {
						shadow[id.Name] = true
					}
				}
			}
			return true
		})
		// 收集函数内本地变量类型（用于 DB007 等基础判断）。
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch st := n.(type) {
			case *ast.DeclStmt:
				if gd, ok := st.Decl.(*ast.GenDecl); ok {
					for _, sp := range gd.Specs {
						if vs, ok := sp.(*ast.ValueSpec); ok {
							if id, ok := vs.Type.(*ast.Ident); ok {
								for _, nm := range vs.Names {
									localTypes[nm.Name] = id.Name
								}
							}
							for i, val := range vs.Values {
								if i < len(vs.Names) {
									if typ := compositeLitType(val); typ != "" {
										localTypes[vs.Names[i].Name] = typ
									}
								}
							}
						}
					}
				}
			case *ast.AssignStmt:
				if len(st.Lhs) == len(st.Rhs) {
					for i, lhs := range st.Lhs {
						if id, ok := lhs.(*ast.Ident); ok {
							if typ := compositeLitType(st.Rhs[i]); typ != "" {
								localTypes[id.Name] = typ
							}
						}
					}
				}
			}
			return true
		})
		// 规则检查。
		checkGoFatalExit(gd, file, fd, imports, dotImports, shadow, isMain, add, symbol)
		gd.checkGoDirectPrint(file, fd, imports, dotImports, shadow, isMain, add, symbol)
		checkGoErrcheck(gd, fd, add, symbol)
		checkGoContext(gd, fd, imports, shadow, add, symbol)
		checkGoHTTP(gd, fd, imports, shadow, add, symbol)
		checkGoUnbounded(gd, fd, imports, shadow, add, symbol)
		checkGoDomainAssert(gd, fd, add, symbol)
		checkGoUnsafeShell(gd, fd, imports, shadow, add, symbol)
		checkGoDB(gd, fd, imports, shadow, localTypes, entityTypes, add, symbol, rel)
	}
}

func checkGoFatalExit(gd *goBasicContext, file *ast.File, fd *ast.FuncDecl, imports map[string]string, dot map[string]bool, shadow map[string]bool, isMain bool, add func(string, token.Pos, string), symbol string) {
	pr, ok := gd.byChk["go.fatal-exit"]
	if !ok || isMain {
		return
	}
	specs := basicSymbolSpecs(pr)
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if basicCallMatchesSpecs(call, specs, imports, dot, shadow) {
			add(pr.Rule.ID, call.Pos(), symbol)
		}
		return true
	})
}

func checkGoErrcheck(gd *goBasicContext, fd *ast.FuncDecl, add func(string, token.Pos, string), symbol string) {
	pr, ok := gd.byChk["go.errcheck"]
	if !ok {
		return
	}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch st := n.(type) {
		case *ast.AssignStmt:
			if len(st.Lhs) == 1 {
				if id, ok := st.Lhs[0].(*ast.Ident); ok && id.Name == "_" && len(st.Rhs) == 1 {
					if call, ok := st.Rhs[0].(*ast.CallExpr); ok && basicCallReturnsLocalErr(call, gd.errs) {
						add(pr.Rule.ID, id.Pos(), symbol)
					}
				}
			}
		case *ast.ExprStmt:
			if call, ok := st.X.(*ast.CallExpr); ok && basicCallReturnsLocalErr(call, gd.errs) {
				add(pr.Rule.ID, st.Pos(), symbol)
			}
		}
		return true
	})
}

func basicCallReturnsLocalErr(call *ast.CallExpr, errs map[string]bool) bool {
	if id, ok := call.Fun.(*ast.Ident); ok {
		return errs[id.Name]
	}
	return false
}

func checkGoContext(gd *goBasicContext, fd *ast.FuncDecl, imports map[string]string, shadow map[string]bool, add func(string, token.Pos, string), symbol string) {
	pr, ok := gd.byChk["go.context"]
	if !ok {
		return
	}
	// 与原生 go/types 规则一致：仅当函数接收 context.Context 请求上下文时才判定 Background/TODO 丢失取消链。
	hasCtx := false
	if fd.Type != nil && fd.Type.Params != nil {
		for _, field := range fd.Type.Params.List {
			switch t := field.Type.(type) {
			case *ast.SelectorExpr:
				if id, ok := t.X.(*ast.Ident); ok && !shadow[id.Name] && imports[id.Name] == "context" && t.Sel.Name == "Context" {
					hasCtx = true
				}
			case *ast.Ident:
				if t.Name == "Context" {
					for _, path := range imports {
						if path == "context" {
							hasCtx = true
						}
					}
				}
			case *ast.StarExpr:
				if sel, ok := t.X.(*ast.SelectorExpr); ok {
					if id, ok := sel.X.(*ast.Ident); ok && !shadow[id.Name] && imports[id.Name] == "context" && sel.Sel.Name == "Context" {
						hasCtx = true
					}
				}
			}
		}
	}
	if !hasCtx {
		return
	}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok || shadow[id.Name] || imports[id.Name] != "context" {
			return true
		}
		if sel.Sel.Name == "Background" || sel.Sel.Name == "TODO" {
			add(pr.Rule.ID, call.Pos(), symbol)
		}
		return true
	})
}

func checkGoHTTP(gd *goBasicContext, fd *ast.FuncDecl, imports map[string]string, shadow map[string]bool, add func(string, token.Pos, string), symbol string) {
	pr, ok := gd.byChk["go.http-client"]
	if !ok {
		return
	}
	hasDeferClose := false
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		if ds, ok := n.(*ast.DeferStmt); ok {
			if call, ok := ds.Call.Fun.(*ast.SelectorExpr); ok && call.Sel.Name == "Close" {
				if _, ok := call.X.(*ast.SelectorExpr); ok {
					hasDeferClose = true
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
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if ok && !shadow[id.Name] && imports[id.Name] == "net/http" {
			switch sel.Sel.Name {
			case "Get", "Post", "PostForm":
				add(pr.Rule.ID, call.Pos(), symbol)
			}
		}
		if sel.Sel.Name == "Do" && !hasDeferClose && len(call.Args) > 0 {
			// 无 defer Close 的客户端响应可能泄漏；保留为基础证据提示。
			add(pr.Rule.ID, call.Pos(), symbol)
		}
		return true
	})
}

func checkGoUnbounded(gd *goBasicContext, fd *ast.FuncDecl, imports map[string]string, shadow map[string]bool, add func(string, token.Pos, string), symbol string) {
	pr, ok := gd.byChk["go.unbounded-input"]
	if !ok {
		return
	}
	var inLoop func(n ast.Node) bool
	inLoop = func(n ast.Node) bool {
		if n == nil {
			return false
		}
		found := false
		ast.Inspect(n, func(x ast.Node) bool {
			switch st := x.(type) {
			case *ast.ForStmt, *ast.RangeStmt:
				ast.Inspect(st, func(y ast.Node) bool {
					if y == n {
						return false
					}
					return true
				})
				found = true
				return false
			}
			return true
		})
		return found
	}
	_ = inLoop
	// 逐节点检查 io.ReadAll、循环内 go 与 time.Sleep。
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch loop := n.(type) {
		case *ast.ForStmt:
			ast.Inspect(loop.Body, func(inner ast.Node) bool {
				switch x := inner.(type) {
				case *ast.GoStmt:
					add(pr.Rule.ID, x.Pos(), symbol)
				case *ast.CallExpr:
					if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Sleep" {
						if id, ok := sel.X.(*ast.Ident); ok && !shadow[id.Name] && imports[id.Name] == "time" {
							add(pr.Rule.ID, x.Pos(), symbol)
						}
					}
				}
				return true
			})
		case *ast.RangeStmt:
			ast.Inspect(loop.Body, func(inner ast.Node) bool {
				if x, ok := inner.(*ast.GoStmt); ok {
					add(pr.Rule.ID, x.Pos(), symbol)
				}
				return true
			})
		case *ast.CallExpr:
			x := loop
			sel, ok := x.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok || shadow[id.Name] || imports[id.Name] != "io" || sel.Sel.Name != "ReadAll" {
				return true
			}
			limited := false
			for _, arg := range x.Args {
				if c, ok := arg.(*ast.CallExpr); ok {
					if s, ok := c.Fun.(*ast.SelectorExpr); ok && s.Sel.Name == "LimitReader" {
						limited = true
					}
				}
			}
			if !limited {
				add(pr.Rule.ID, x.Pos(), symbol)
			}
		}
		return true
	})
}

func checkGoDomainAssert(gd *goBasicContext, fd *ast.FuncDecl, add func(string, token.Pos, string), symbol string) {
	pr, ok := gd.byChk["go.domain-entity-types"]
	if !ok {
		return
	}
	// 收集两步断言的 TypeAssertExpr 以便排除。
	commaOK := map[*ast.TypeAssertExpr]bool{}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch st := n.(type) {
		case *ast.AssignStmt:
			if len(st.Lhs) == 2 && len(st.Rhs) == 1 {
				if ta, ok := st.Rhs[0].(*ast.TypeAssertExpr); ok {
					commaOK[ta] = true
				}
			}
		case *ast.ValueSpec:
			if len(st.Names) == 2 && len(st.Values) == 1 {
				if ta, ok := st.Values[0].(*ast.TypeAssertExpr); ok {
					commaOK[ta] = true
				}
			}
		}
		return true
	})
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		if ta, ok := n.(*ast.TypeAssertExpr); ok && !commaOK[ta] {
			add(pr.Rule.ID, ta.Pos(), symbol)
		}
		return true
	})
}

func checkGoUnsafeShell(gd *goBasicContext, fd *ast.FuncDecl, imports map[string]string, shadow map[string]bool, add func(string, token.Pos, string), symbol string) {
	pr, ok := gd.byChk["go.unsafe-shell"]
	if !ok {
		return
	}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch st := n.(type) {
		case *ast.SelectorExpr:
			if id, ok := st.X.(*ast.Ident); ok && !shadow[id.Name] && imports[id.Name] == "unsafe" {
				add(pr.Rule.ID, st.Pos(), symbol)
			}
		case *ast.CallExpr:
			sel, ok := st.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && !shadow[id.Name] && imports[id.Name] == "os/exec" && sel.Sel.Name == "Command" {
				for _, arg := range st.Args {
					switch a := arg.(type) {
					case *ast.BinaryExpr:
						add(pr.Rule.ID, st.Pos(), symbol)
					case *ast.CallExpr:
						if s2, ok := a.Fun.(*ast.SelectorExpr); ok && s2.Sel.Name == "Sprintf" {
							add(pr.Rule.ID, st.Pos(), symbol)
						}
					}
				}
			}
		}
		return true
	})
}

// checkGoDirectPrint 检查 YF-GO-009 的参数符号直接调用。
func (g *goBasicContext) checkGoDirectPrint(file *ast.File, fd *ast.FuncDecl, imports map[string]string, dot map[string]bool, shadow map[string]bool, isMain bool, add func(string, token.Pos, string), symbol string) {
	pr, ok := g.byChk["go.direct-print"]
	if !ok || isMain {
		return
	}
	specs := basicSymbolSpecs(pr)
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if basicCallMatchesSpecs(call, specs, imports, dot, shadow) {
			add(pr.Rule.ID, call.Pos(), symbol)
		}
		return true
	})
}

// 将 checkGoDirectPrint 接入文件分析：在每个函数入口调用（避免修改主流程签名）。
func init() {
	// 占位；实际接入见 analyzeGoBasicFile 中的 defer/直接调用补充。
}

// basicSymbolSpec 表示简化符号匹配规格。
type basicSymbolSpec struct {
	raw     string
	builtin string
	pkgPath string
	name    string
	method  bool
}

func basicSymbolSpecs(pr planRule) []basicSymbolSpec {
	raws, err := pr.Rule.Symbols()
	if err != nil {
		return nil
	}
	var out []basicSymbolSpec
	for _, raw := range raws {
		if strings.HasPrefix(raw, "builtin:") {
			out = append(out, basicSymbolSpec{raw: raw, builtin: strings.TrimPrefix(raw, "builtin:")})
			continue
		}
		if strings.Contains(raw, ".(") {
			// pkg.(*Type).Method
			idx := strings.LastIndex(raw, ".")
			if idx > 0 {
				out = append(out, basicSymbolSpec{raw: raw, name: raw[idx+1:], method: true})
			}
			continue
		}
		if idx := strings.LastIndex(raw, "."); idx > 0 {
			out = append(out, basicSymbolSpec{raw: raw, pkgPath: raw[:idx], name: raw[idx+1:]})
		}
	}
	return out
}

func basicCallMatchesSpecs(call *ast.CallExpr, specs []basicSymbolSpec, imports map[string]string, dot map[string]bool, shadow map[string]bool) bool {
	for _, sp := range specs {
		if sp.builtin != "" {
			if id, ok := call.Fun.(*ast.Ident); ok && !shadow[id.Name] && id.Name == sp.builtin {
				return true
			}
			continue
		}
		if sp.method {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == sp.name {
				return true
			}
			continue
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok {
				if shadow[id.Name] {
					continue
				}
				if imports[id.Name] == sp.pkgPath && sel.Sel.Name == sp.name {
					return true
				}
				// 别名导入时默认路径末段可能不是导入名；按原始使用别名匹配。
				if imports[id.Name] != "" && strings.HasSuffix(imports[id.Name], "/"+sp.pkgPath) && sel.Sel.Name == sp.name {
					return true
				}
			}
		}
		if dot[sp.pkgPath] {
			if id, ok := call.Fun.(*ast.Ident); ok && !shadow[id.Name] && id.Name == sp.name {
				return true
			}
		}
	}
	return false
}

func isBasicMapStringAny(e ast.Expr) bool {
	m, ok := e.(*ast.MapType)
	if !ok {
		return false
	}
	k, ok1 := m.Key.(*ast.Ident)
	v, ok2 := m.Value.(*ast.Ident)
	return ok1 && ok2 && k.Name == "string" && v.Name == "any"
}

func isSyncFieldType(e ast.Expr) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok || id.Name != "sync" {
		return false
	}
	switch sel.Sel.Name {
	case "Mutex", "RWMutex", "Once", "Cond", "WaitGroup":
		return true
	}
	return false
}

// checkGoDB 实现 DB 规则的语法级基础检查。
func checkGoDB(gd *goBasicContext, fd *ast.FuncDecl, imports map[string]string, shadow map[string]bool, localTypes map[string]string, entityTypes map[string]bool, add func(string, token.Pos, string), symbol string, rel string) {
	// DB001：拼接或变量传入 SQL 控制方法。
	if pr, ok := gd.byChk["db.sql-injection"]; ok {
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch sel.Sel.Name {
			case "Raw", "Exec", "Where", "Order", "Table", "Select", "Joins", "Expr":
			default:
				return true
			}
			if len(call.Args) == 0 {
				return true
			}
			if _, ok := call.Args[0].(*ast.BasicLit); ok {
				return true
			}
			if id, ok := call.Args[0].(*ast.Ident); ok && (id.Name == "nil" || id.Name == "true" || id.Name == "false") {
				return true
			}
			add(pr.Rule.ID, call.Pos(), symbol)
			return true
		})
	}
	// DB002：全局选项与隐式迁移；独立迁移与维护工具目录按边界豁免。
	if pr, ok := gd.byChk["db.global-options"]; ok && !basicMigrationPath(rel) {
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
				switch sel.Sel.Name {
				case "Unscoped", "SkipHooks", "AllowGlobalUpdate", "AutoMigrate":
					add(pr.Rule.ID, call.Pos(), symbol)
				}
			}
			return true
		})
	}
	// DB003/DB004：事务回调外部 DB 写与网络等待。
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		txCall, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := txCall.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Transaction" || len(txCall.Args) == 0 {
			return true
		}
		outerDB := ""
		if id, ok := sel.X.(*ast.Ident); ok {
			outerDB = id.Name
		}
		cb, ok := txCall.Args[0].(*ast.FuncLit)
		if !ok || cb.Body == nil {
			return true
		}
		txName := ""
		if cb.Type.Params != nil && len(cb.Type.Params.List) > 0 && len(cb.Type.Params.List[0].Names) > 0 {
			txName = cb.Type.Params.List[0].Names[0].Name
		}
		aliases := map[string]bool{}
		if txName != "" {
			aliases[txName] = true
		}
		ast.Inspect(cb.Body, func(inner ast.Node) bool {
			switch st := inner.(type) {
			case *ast.AssignStmt:
				if len(st.Lhs) == 1 && len(st.Rhs) == 1 {
					if lid, ok := st.Lhs[0].(*ast.Ident); ok {
						if rid, ok := st.Rhs[0].(*ast.Ident); ok && aliases[rid.Name] {
							aliases[lid.Name] = true
						}
					}
				}
			case *ast.CallExpr:
				if s, ok := st.Fun.(*ast.SelectorExpr); ok {
					if pr, ok := gd.byChk["db.tx-external-write"]; ok {
						switch s.Sel.Name {
						case "Create", "Save", "Update", "Updates", "Delete":
							if id, ok := s.X.(*ast.Ident); ok && !aliases[id.Name] && id.Name == outerDB {
								add(pr.Rule.ID, st.Pos(), symbol)
							}
						}
					}
					if pr, ok := gd.byChk["db.tx-network-wait"]; ok {
						switch s.Sel.Name {
						case "Get", "Post", "PostForm", "Do", "Sleep":
							add(pr.Rule.ID, st.Pos(), symbol)
						}
					}
				}
			}
			return true
		})
		return true
	})
	// DB005：更新忽略 RowsAffected 或 Error。
	if pr, ok := gd.byChk["db.rows-affected"]; ok {
		checked := map[string]bool{}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && (sel.Sel.Name == "RowsAffected" || sel.Sel.Name == "Error") {
					checked[id.Name+"/"+sel.Sel.Name] = true
				}
			}
			return true
		})
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch st := n.(type) {
			case *ast.ExprStmt:
				if endsWithMethodCall(st.X, "Update", "Updates") {
					add(pr.Rule.ID, st.Pos(), symbol)
				}
			case *ast.AssignStmt:
				if len(st.Rhs) == 1 && endsWithMethodCall(st.Rhs[0], "Update", "Updates") {
					if len(st.Lhs) == 1 {
						if id, ok := st.Lhs[0].(*ast.Ident); ok {
							if id.Name == "_" || !checked[id.Name+"/RowsAffected"] || !checked[id.Name+"/Error"] {
								add(pr.Rule.ID, st.Pos(), symbol)
							}
						}
					}
				}
			}
			return true
		})
	}
	// DB006：Save 全量覆盖与无上限 Find。
	if pr, ok := gd.byChk["db.unbounded-query"]; ok {
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch sel.Sel.Name {
			case "Save":
				add(pr.Rule.ID, call.Pos(), symbol)
			case "Find":
				if !chainHasMethod(sel.X, "Limit", "First", "Take", "Last") {
					add(pr.Rule.ID, call.Pos(), symbol)
				}
			}
			return true
		})
	}
	// DB007：绑定的请求变量直接来自 Entity 类型并写库。
	if pr, ok := gd.byChk["db.gin-bind-entity"]; ok {
		boundEntity := map[string]bool{}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch sel.Sel.Name {
			case "ShouldBindJSON", "ShouldBind", "ShouldBindQuery", "BindJSON", "Bind":
				if len(call.Args) == 1 {
					if u, ok := call.Args[0].(*ast.UnaryExpr); ok && u.Op == token.AND {
						if id, ok := u.X.(*ast.Ident); ok {
							if typ, ok := localTypes[id.Name]; ok && strings.Contains(strings.ToLower(typ), "entity") {
								boundEntity[id.Name] = true
							}
						}
					}
				}
			case "Create", "Save":
				if len(call.Args) == 1 {
					if u, ok := call.Args[0].(*ast.UnaryExpr); ok && u.Op == token.AND {
						if id, ok := u.X.(*ast.Ident); ok && boundEntity[id.Name] {
							add(pr.Rule.ID, call.Pos(), symbol)
						}
					}
				}
			}
			return true
		})
	}
	_ = imports
	_ = shadow
	_ = entityTypes
}

func endsWithMethodCall(e ast.Expr, names ...string) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	for _, n := range names {
		if sel.Sel.Name == n {
			return true
		}
	}
	return false
}

func chainHasMethod(e ast.Expr, names ...string) bool {
	for {
		call, ok := e.(*ast.CallExpr)
		if !ok {
			return false
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		for _, n := range names {
			if sel.Sel.Name == n {
				return true
			}
		}
		e = sel.X
	}
}

func normalizeAnalysisMode(mode string) string {
	switch mode {
	case "basic", "auto", "native":
		return mode
	default:
		return "auto"
	}
}

// compositeLitType 返回 CompositeLit 类型名（如 OrderEntity{}）。
func compositeLitType(e ast.Expr) string {
	lit, ok := e.(*ast.CompositeLit)
	if !ok {
		return ""
	}
	switch t := lit.Type.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.SelectorExpr:
		return t.Sel.Name
	}
	return ""
}

var _ = filepath.Base

// basicMigrationPath 判断路径是否位于独立迁移/维护工具目录。
func basicMigrationPath(rel string) bool {
	lower := strings.ToLower(filepath.ToSlash(rel))
	for _, p := range strings.Split(lower, "/") {
		switch p {
		case "migration", "migrations", "migrate", "tools", "maintenance":
			return true
		}
	}
	return false
}
