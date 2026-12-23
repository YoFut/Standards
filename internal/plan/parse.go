// 本文件从词法单元重建函数、调用、导入与类型别名，供受限语义操作使用。
package plan

import (
	"strings"
)

var controlWords = map[string]bool{
	"if": true, "for": true, "while": true, "switch": true, "catch": true, "return": true,
	"func": true, "fn": true, "function": true, "sizeof": true, "typeof": true, "alignof": true,
	"select": true, "go": true, "defer": true, "range": true, "case": true, "else": true,
	"do": true, "try": true, "with": true, "new": true, "delete": true, "throw": true,
	"class": true, "struct": true, "enum": true, "union": true, "namespace": true, "match": true,
	"loop": true, "where": true, "impl": true, "trait": true, "macro_rules": true,
}

// matchParen 返回与 open 位置配对、深度归零后的索引；找不到返回 -1。
func matchParen(toks []Token, open int, openCh, closeCh string) int {
	if open < 0 || open >= len(toks) || toks[open].Text != openCh {
		return -1
	}
	depth := 0
	for i := open; i < len(toks); i++ {
		if toks[i].Text == openCh {
			depth++
		} else if toks[i].Text == closeCh {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// splitArgs 将参数括号内 token 按顶层逗号分割。
func splitArgs(toks []Token) [][]Token {
	var args [][]Token
	if len(toks) == 0 {
		return args
	}
	depth := 0
	start := 0
	for i, t := range toks {
		switch t.Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case ",":
			if depth == 0 {
				args = append(args, toks[start:i])
				start = i + 1
			}
		}
	}
	args = append(args, toks[start:])
	// 去掉末尾单空参
	if len(args) == 1 && len(args[0]) == 0 {
		return nil
	}
	return args
}

// parseCalls 扫描 token 序列中的调用表达式（排除声明、控制流与构造函数 new）。
func parseCalls(toks []Token) []Call {
	var calls []Call
	for i := 0; i < len(toks); i++ {
		if toks[i].Kind != 'I' {
			continue
		}
		name := toks[i].Text
		if controlWords[name] {
			continue
		}
		// 下一个 token 必须是 (
		if i+1 >= len(toks) || toks[i+1].Text != "(" {
			continue
		}
		start := i
		recv := ""
		recvType := ""
		if i >= 2 && (toks[i-1].Text == "." || toks[i-1].Text == "::" || toks[i-1].Text == "?.") {
			p := i - 2
			if toks[p].Text == ")" {
				// 构造表达式/调用表达式链：new Type(args).method(args)
				open := matchParenBackward(toks, p)
				if open >= 1 && toks[open-1].Kind == 'I' {
					if open >= 2 && toks[open-2].Text == "new" {
						recvType = toks[open-1].Text
						recv = "new " + recvType
						start = open - 2
					} else {
						recv = toks[open-1].Text + "()"
						start = open - 1
					}
				}
			} else {
				// 接收者标识符链：a.b.c / a::b
				j := i - 1
				var recvParts []string
				for j >= 1 && (toks[j].Text == "." || toks[j].Text == "::" || toks[j].Text == "?.") && toks[j-1].Kind == 'I' {
					sep := toks[j].Text
					if sep == "?." {
						sep = "."
					}
					if sep == "::" {
						recvParts = append([]string{toks[j-1].Text + "::"}, recvParts...)
					} else {
						recvParts = append([]string{toks[j-1].Text + "."}, recvParts...)
					}
					start = j - 1
					j -= 2
				}
				recv = strings.TrimSuffix(strings.Join(recvParts, ""), ".")
			}
		}
		prev := ""
		if start > 0 {
			prev = toks[start-1].Text
		}
		if prev == "func" || prev == "fn" || prev == "function" || prev == "def" || prev == "new" {
			continue
		}
		// 跳过函数/方法声明（name( ... ) { 或 name( ... ) 后跟类型与 {）
		close := matchParen(toks, i+1, "(", ")")
		if close < 0 {
			continue
		}
		if looksLikeDecl(toks, start, i+1, close) {
			continue
		}
		full := name
		if recv != "" {
			sep := "."
			if toks[i-1].Text == "::" {
				sep = "::"
			}
			full = recv + sep + name
		}
		args := splitArgs(toks[i+2 : close])
		calls = append(calls, Call{
			Name: full, Recv: recv, RecvType: recvType, Callee: name, Args: args, ArgCount: len(args),
			Line: toks[start].Line, Col: toks[start].Col, TokStart: start, TokEnd: close,
		})
	}
	return calls
}

// matchParenBackward 从闭合括号位置向前查找配对的开括号索引。
func matchParenBackward(toks []Token, close int) int {
	if close < 0 || close >= len(toks) || toks[close].Text != ")" {
		return -1
	}
	depth := 0
	for i := close; i >= 0; i-- {
		if toks[i].Text == ")" {
			depth++
		} else if toks[i].Text == "(" {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// looksLikeDecl 判断 name(...) 后是否紧跟函数体或声明修饰，从而不是调用。
func looksLikeDecl(toks []Token, start, open, close int) bool {
	if start > 0 {
		prev := toks[start-1].Text
		if prev == "func" || prev == "fn" || prev == "function" || prev == "def" || prev == "operator" {
			return true
		}
	}
	next := close + 1
	for next < len(toks) && (toks[next].Text == "const" || toks[next].Text == "noexcept" || toks[next].Text == "override" || toks[next].Text == "final" || toks[next].Text == "mutable" || toks[next].Text == "->" || toks[next].Kind == 'I' || toks[next].Text == "::" || toks[next].Text == "<" || toks[next].Text == ">" || toks[next].Text == "," || toks[next].Text == "*" || toks[next].Text == "&" || toks[next].Text == "[") {
		if toks[next].Text == "->" {
			next++
			continue
		}
		if toks[next].Text == "{" {
			return true
		}
		// Go 返回类型后直接 {
		next++
		if next < len(toks) && toks[next].Text == "{" {
			return true
		}
	}
	if next < len(toks) && toks[next].Text == "{" {
		return true
	}
	// 跳过 const/noexcept 后 {
	k := close + 1
	for k < len(toks) && (toks[k].Text == "const" || toks[k].Text == "noexcept" || toks[k].Text == "override" || toks[k].Text == "final") {
		k++
	}
	if k < len(toks) && toks[k].Text == "{" {
		return true
	}
	// Go: func name(...) (ret) { 或 func name(...) ret {
	if next < len(toks) && toks[next].Text == "(" {
		// 返回类型括号：检查是否很短的返回列表，且后面是 { 或另一个返回类型
		rc := matchParen(toks, next, "(", ")")
		if rc >= 0 && rc+1 < len(toks) && toks[rc+1].Text == "{" {
			return true
		}
	}
	return false
}

// ParseFunctions 提取文件中的函数/方法定义。
func ParseFunctions(f *SourceFile) []FuncNode {
	if f == nil || len(f.Tokens) == 0 {
		return nil
	}
	toks := f.Tokens
	var out []FuncNode
	switch f.Lang {
	case "go":
		out = parseGoFuncs(f, toks)
	case "js":
		out = parseJSFuncs(f, toks)
	case "rust":
		out = parseRustFuncs(f, toks)
	case "c", "cpp":
		out = parseCFuncs(f, toks)
	}
	for i := range out {
		out[i].Calls = parseCalls(out[i].Body)
	}
	return out
}

func parseGoFuncs(f *SourceFile, toks []Token) []FuncNode {
	var out []FuncNode
	for i := 0; i < len(toks); i++ {
		if toks[i].Text != "func" {
			continue
		}
		idx := i + 1
		recvType := ""
		if idx < len(toks) && toks[idx].Text == "(" {
			rc := matchParen(toks, idx, "(", ")")
			if rc < 0 {
				continue
			}
			for k := idx + 1; k < rc; k++ {
				if toks[k].Kind == 'I' && toks[k].Text != "func" {
					recvType = toks[k].Text
				}
			}
			idx = rc + 1
		}
		if idx >= len(toks) || toks[idx].Kind != 'I' {
			continue
		}
		name := toks[idx].Text
		if idx+1 >= len(toks) || toks[idx+1].Text != "(" {
			continue
		}
		pclose := matchParen(toks, idx+1, "(", ")")
		if pclose < 0 {
			continue
		}
		params := parseParamNames(toks[idx+2 : pclose])
		// 找函数体 {
		brace := findBodyBrace(toks, pclose+1, f.Lang)
		if brace < 0 {
			continue
		}
		end := matchParen(toks, brace, "{", "}")
		if end < 0 {
			continue
		}
		q := name
		if recvType != "" {
			q = recvType + "." + name
		}
		out = append(out, FuncNode{
			Name: name, RecvType: recvType, File: f, Start: i, End: end, Line: toks[i].Line, Col: toks[i].Col,
			Params: params, Body: toks[brace : end+1], IsMethod: recvType != "", Qualified: q,
		})
	}
	return out
}

func parseJSFuncs(f *SourceFile, toks []Token) []FuncNode {
	var out []FuncNode
	classStack := []string{}
	// 粗略识别 class 名称与作用域
	depthAtClass := []int{}
	depth := 0
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.Text == "{" {
			depth++
		} else if t.Text == "}" {
			depth--
			for len(depthAtClass) > 0 && depth < depthAtClass[len(depthAtClass)-1] {
				depthAtClass = depthAtClass[:len(depthAtClass)-1]
				classStack = classStack[:len(classStack)-1]
			}
		}
		if t.Text == "class" && i+1 < len(toks) && toks[i+1].Kind == 'I' {
			name := toks[i+1].Text
			// 找下一个 { 作为类体
			for j := i + 2; j < len(toks); j++ {
				if toks[j].Text == "{" {
					classStack = append(classStack, name)
					depthAtClass = append(depthAtClass, depth+1)
					break
				}
				if toks[j].Text == ";" {
					break
				}
			}
		}
		className := ""
		if len(classStack) > 0 {
			className = classStack[len(classStack)-1]
		}
		// function name(...)
		if t.Text == "function" && i+1 < len(toks) && toks[i+1].Kind == 'I' {
			name := toks[i+1].Text
			if i+2 < len(toks) && toks[i+2].Text == "(" {
				pc := matchParen(toks, i+2, "(", ")")
				if pc >= 0 {
					brace := findBodyBrace(toks, pc+1, "js")
					if brace >= 0 {
						end := matchParen(toks, brace, "{", "}")
						if end >= 0 {
							out = append(out, makeFunc(f, name, className, toks, i, brace, end, toks[i+2+1:pc]))
						}
					}
				}
			}
			continue
		}
		// const/let/var name = (...) => { / function
		if (t.Text == "const" || t.Text == "let" || t.Text == "var" || t.Text == "export") && i+1 < len(toks) && toks[i+1].Kind == 'I' {
			nameIdx := i + 1
			if t.Text == "export" {
				if i+2 < len(toks) && toks[i+2].Kind == 'I' {
					nameIdx = i + 2
				} else {
					continue
				}
			}
			name := toks[nameIdx].Text
			j := nameIdx + 1
			if j < len(toks) && toks[j].Text == ":" {
				// 跳过类型标注到 =
				for j < len(toks) && toks[j].Text != "=" && toks[j].Text != ";" && toks[j].Text != "{" {
					j++
				}
			}
			if j < len(toks) && toks[j].Text == "=" {
				j++
				if j < len(toks) && toks[j].Text == "async" {
					j++
				}
				if j < len(toks) && toks[j].Text == "function" {
					j++
					if j < len(toks) && toks[j].Kind == 'I' {
						j++
					}
				}
				paramsStart, paramsEnd := -1, -1
				if j < len(toks) && toks[j].Text == "(" {
					pc := matchParen(toks, j, "(", ")")
					if pc >= 0 {
						paramsStart, paramsEnd = j+1, pc
						j = pc + 1
					}
				} else if j+1 < len(toks) && toks[j].Kind == 'I' && toks[j+1].Text == "=>" {
					paramsStart, paramsEnd = j, j+1
					j++
				}
				if j < len(toks) && toks[j].Text == "=>" {
					j++
				}
				if j < len(toks) && toks[j].Text == "{" {
					end := matchParen(toks, j, "{", "}")
					if end >= 0 && paramsStart >= 0 {
						out = append(out, makeFunc(f, name, className, toks, i, j, end, toks[paramsStart:paramsEnd]))
					}
				}
			}
		}
		// 方法简写：name(...) {  (排除控制流与调用)
		if t.Kind == 'I' && !controlWords[t.Text] && i+1 < len(toks) && toks[i+1].Text == "(" {
			prev := ""
			if i > 0 {
				prev = toks[i-1].Text
			}
			if prev == "." || prev == "function" || prev == "new" || prev == "return" || prev == "=" || prev == ":" {
				continue
			}
			if i+2 < len(toks) && toks[i+2].Text == "function" {
				continue
			}
			pc := matchParen(toks, i+1, "(", ")")
			if pc < 0 {
				continue
			}
			brace := -1
			k := pc + 1
			if k < len(toks) && toks[k].Text == ":" {
				for k < len(toks) && toks[k].Text != "{" && toks[k].Text != ";" {
					k++
				}
			}
			if k < len(toks) && toks[k].Text == "{" {
				brace = k
			}
			if brace < 0 {
				continue
			}
			// 排除 return/if 等以及对象字面量中的普通调用（name(args) 后接 { 很少是调用）
			end := matchParen(toks, brace, "{", "}")
			if end < 0 {
				continue
			}
			out = append(out, makeFunc(f, t.Text, className, toks, i, brace, end, toks[i+2:pc]))
		}
	}
	return dedupeFuncs(out)
}

func parseRustFuncs(f *SourceFile, toks []Token) []FuncNode {
	var out []FuncNode
	for i := 0; i < len(toks); i++ {
		if toks[i].Text != "fn" || i+1 >= len(toks) || toks[i+1].Kind != 'I' {
			continue
		}
		name := toks[i+1].Text
		if i+2 >= len(toks) || toks[i+2].Text != "(" {
			continue
		}
		pc := matchParen(toks, i+2, "(", ")")
		if pc < 0 {
			continue
		}
		brace := findBodyBrace(toks, pc+1, "rust")
		if brace < 0 {
			continue
		}
		end := matchParen(toks, brace, "{", "}")
		if end < 0 {
			continue
		}
		out = append(out, makeFunc(f, name, "", toks, i, brace, end, toks[i+3:pc]))
	}
	return out
}

func parseCFuncs(f *SourceFile, toks []Token) []FuncNode {
	var out []FuncNode
	for i := 0; i < len(toks); i++ {
		if toks[i].Kind != 'I' || controlWords[toks[i].Text] {
			continue
		}
		name := toks[i].Text
		// 支持 Class::Method
		startIdx := i
		if i+2 < len(toks) && toks[i+1].Text == "::" && toks[i+2].Kind == 'I' {
			// 仅当后面是 ( 时视为定义
			if i+3 < len(toks) && toks[i+3].Text == "(" {
				name = toks[i].Text + "::" + toks[i+2].Text
				i += 2
			}
		}
		if i+1 >= len(toks) || toks[i+1].Text != "(" {
			continue
		}
		if startIdx > 0 {
			prev := toks[startIdx-1].Text
			if prev == "." || prev == "->" {
				continue
			}
		}
		pc := matchParen(toks, i+1, "(", ")")
		if pc < 0 {
			continue
		}
		// 跳过 const/noexcept/override/属性/尾置返回
		k := pc + 1
		for k < len(toks) && toks[k].Text != "{" && toks[k].Text != ";" && toks[k].Text != "=" {
			k++
		}
		if k >= len(toks) || toks[k].Text != "{" {
			continue
		}
		// 排除 if/for 等已排除；排除初始化列表与调用后接块（罕见）
		end := matchParen(toks, k, "{", "}")
		if end < 0 {
			continue
		}
		recv := ""
		baseName := name
		if idx := strings.Index(name, "::"); idx >= 0 {
			recv = name[:idx]
			baseName = name[idx+2:]
		}
		out = append(out, makeFunc(f, baseName, "", toks, startIdx, k, end, toks[i+2:pc]))
		out[len(out)-1].RecvType = recv
		out[len(out)-1].Qualified = name
	}
	return dedupeFuncs(out)
}

func makeFunc(f *SourceFile, name, class string, toks []Token, start, brace, end int, paramToks []Token) FuncNode {
	params := parseParamNames(paramToks)
	qual := name
	if class != "" {
		qual = class + "." + name
	}
	return FuncNode{
		Name: name, Class: class, File: f, Start: start, End: end, Line: toks[start].Line, Col: toks[start].Col,
		Params: params, Body: toks[brace : end+1], Qualified: qual,
		IsMethod: class != "",
	}
}

func dedupeFuncs(in []FuncNode) []FuncNode {
	seen := map[string]bool{}
	var out []FuncNode
	for _, fn := range in {
		key := fn.File.Rel + "|" + fn.Qualified + "|" + itoa(fn.Start)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, fn)
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func findBodyBrace(toks []Token, from int, lang string) int {
	for i := from; i < len(toks); i++ {
		switch toks[i].Text {
		case "{":
			return i
		case ";":
			if lang == "js" || lang == "go" {
				// Go 无函数体接口声明；JS 可能是箭头表达式
				if lang == "go" {
					return -1
				}
			}
			return -1
		case "=":
			if lang == "js" {
				return -1
			}
		case "func", "fn":
			return -1
		}
		if i-from > 80 {
			return -1
		}
	}
	return -1
}

// parseParamNames 粗略提取参数名（跳过类型）。
func parseParamNames(toks []Token) []string {
	var names []string
	for _, part := range splitArgs(toks) {
		if len(part) == 0 {
			continue
		}
		// JS 默认值 / 解构忽略
		nameIdx := -1
		for i := 0; i < len(part); i++ {
			t := part[i]
			if t.Kind != 'I' {
				continue
			}
			if t.Text == "const" || t.Text == "mut" || t.Text == "var" || t.Text == "final" || t.Text == "let" {
				continue
			}
			// Go: name Type -> 第一个标识符是名；C: Type name -> 最后连续标识符前可能是类型
			if i+1 < len(part) && (part[i+1].Text == ":" || part[i+1].Text == "=") {
				nameIdx = i
				break
			}
			nameIdx = i
			break
		}
		if nameIdx >= 0 {
			names = append(names, part[nameIdx].Text)
		}
	}
	return names
}

// Imports 返回文件的导入目标（Go import 路径、JS 模块路径、C include 路径、Rust use 路径）。
func Imports(f *SourceFile) []string {
	if f == nil {
		return nil
	}
	toks := f.Tokens
	var out []string
	switch f.Lang {
	case "go":
		for i := 0; i < len(toks); i++ {
			if toks[i].Text != "import" {
				continue
			}
			j := i + 1
			if j < len(toks) && toks[j].Text == "(" {
				end := matchParen(toks, j, "(", ")")
				if end < 0 {
					break
				}
				for k := j + 1; k < end; k++ {
					if toks[k].Kind == 'S' {
						out = append(out, unquote(toks[k].Text))
					}
				}
				i = end
				continue
			}
			for k := j; k < len(toks) && toks[k].Kind != 'S'; k++ {
				if toks[k].Text == ";" {
					break
				}
			}
			if j < len(toks) {
				for k := j; k < len(toks); k++ {
					if toks[k].Kind == 'S' {
						out = append(out, unquote(toks[k].Text))
						break
					}
					if toks[k].Text == "(" {
						break
					}
				}
			}
		}
	case "js":
		for i := 0; i < len(toks); i++ {
			if (toks[i].Text == "import" || toks[i].Text == "from") && i+1 < len(toks) && toks[i+1].Kind == 'S' {
				out = append(out, unquote(toks[i+1].Text))
				continue
			}
			if toks[i].Text == "require" && i+2 < len(toks) && toks[i+1].Text == "(" && toks[i+2].Kind == 'S' {
				out = append(out, unquote(toks[i+2].Text))
			}
			if toks[i].Text == "import" && i+2 < len(toks) && toks[i+1].Text == "(" && toks[i+2].Kind == 'S' {
				out = append(out, unquote(toks[i+2].Text))
			}
		}
	case "c", "cpp":
		for i := 0; i < len(toks); i++ {
			if toks[i].Text == "include" && i+1 < len(toks) && toks[i+1].Kind == 'S' {
				out = append(out, unquote(toks[i+1].Text))
			}
		}
	case "rust":
		for i := 0; i < len(toks); i++ {
			if toks[i].Text == "use" {
				var parts []string
				for k := i + 1; k < len(toks) && toks[k].Text != ";" && toks[k].Text != "\n"; k++ {
					if toks[k].Text == "{" {
						end := matchParen(toks, k, "{", "}")
						if end < 0 {
							break
						}
						k = end
						continue
					}
					parts = append(parts, toks[k].Text)
				}
				if len(parts) > 0 {
					out = append(out, strings.Join(parts, ""))
				}
			}
		}
	}
	return out
}

func unquote(s string) string {
	if len(s) >= 2 {
		return s[1 : len(s)-1]
	}
	return s
}

// FuncIndex 聚合全部文件中的函数并建立按名索引。
type FuncIndex struct {
	Funcs    []FuncNode
	BySimple map[string][]int
	ByQual   map[string][]int
}

// BuildFuncIndex 解析所有文件函数并建立索引。
func BuildFuncIndex(files []*SourceFile) *FuncIndex {
	idx := &FuncIndex{BySimple: map[string][]int{}, ByQual: map[string][]int{}}
	for _, f := range files {
		fns := ParseFunctions(f)
		for _, fn := range fns {
			n := len(idx.Funcs)
			idx.Funcs = append(idx.Funcs, fn)
			idx.BySimple[fn.Name] = append(idx.BySimple[fn.Name], n)
			idx.ByQual[fn.Qualified] = append(idx.ByQual[fn.Qualified], n)
		}
	}
	return idx
}

// MatchFuncName 按简单名或限定名匹配函数。
func (idx *FuncIndex) MatchFuncName(name string) []int {
	if ids, ok := idx.ByQual[name]; ok {
		return ids
	}
	if dot := strings.LastIndex(name, "."); dot >= 0 {
		if ids, ok := idx.BySimple[name[dot+1:]]; ok {
			return ids
		}
	}
	return idx.BySimple[name]
}
