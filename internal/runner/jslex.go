// 本文件实现不依赖外部工具的 JavaScript/TypeScript 词法分析，跳过注释并识别字符串、模板与正则。
package runner

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// jsTokenKind 表示 JS/TS 词法单元类型。
type jsTokenKind int

const (
	jsTokEOF jsTokenKind = iota
	jsTokIdent
	jsTokString
	jsTokTemplate
	jsTokRegex
	jsTokNumber
	jsTokPunct
)

// jsToken 表示一个词法单元，位置使用 UTF-8 字节列（1 起始）。
type jsToken struct {
	Kind  jsTokenKind
	Lit   string
	Start int
	End   int
	Line  int
	Col   int
}

// jsComment 表示被跳过的注释及其位置。
type jsComment struct {
	Text string
	Line int
	Col  int
}

// jsSource 保存一次词法分析结果与行索引。
type jsSource struct {
	Src      []byte
	Tokens   []jsToken
	Comments []jsComment
	LineOffs []int
}

// newJSSource 解析源码并返回词法单元、注释与行位置索引。
func newJSSource(src []byte) *jsSource {
	js := &jsSource{Src: src}
	js.LineOffs = []int{0}
	for i, b := range src {
		if b == '\n' {
			js.LineOffs = append(js.LineOffs, i+1)
		}
	}
	js.lex()
	return js
}

// position 将字节偏移转换为行列（列按 UTF-8 字节计）。
func (js *jsSource) position(off int) (int, int) {
	if off < 0 {
		off = 0
	}
	if off > len(js.Src) {
		off = len(js.Src)
	}
	idx := sort.Search(len(js.LineOffs), func(i int) bool { return js.LineOffs[i] > off }) - 1
	if idx < 0 {
		idx = 0
	}
	return idx + 1, off - js.LineOffs[idx] + 1
}

// lex 扫描源码生成词法单元并跳过注释。
func (js *jsSource) lex() {
	src := js.Src
	n := len(src)
	i := 0
	add := func(kind jsTokenKind, lit string, start, end int) {
		line, col := js.position(start)
		js.Tokens = append(js.Tokens, jsToken{Kind: kind, Lit: lit, Start: start, End: end, Line: line, Col: col})
	}
	regexAllowed := func() bool {
		if len(js.Tokens) == 0 {
			return true
		}
		last := js.Tokens[len(js.Tokens)-1]
		if last.Kind == jsTokPunct {
			switch last.Lit {
			case ")", "]", "}":
				return false
			}
			return true
		}
		if last.Kind == jsTokIdent {
			switch last.Lit {
			case "return", "typeof", "instanceof", "in", "of", "new", "case", "throw", "void", "delete", "await", "yield":
				return true
			}
			return false
		}
		return false
	}
	for i < n {
		b := src[i]
		if b == ' ' || b == '\t' || b == '\r' || b == '\n' || b == '\f' || b == '\v' {
			i++
			continue
		}
		// 行注释
		if b == '/' && i+1 < n && src[i+1] == '/' {
			start := i
			i += 2
			for i < n && src[i] != '\n' {
				i++
			}
			line, col := js.position(start)
			js.Comments = append(js.Comments, jsComment{Text: string(src[start:i]), Line: line, Col: col})
			continue
		}
		// 块注释
		if b == '/' && i+1 < n && src[i+1] == '*' {
			start := i
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
			line, col := js.position(start)
			js.Comments = append(js.Comments, jsComment{Text: string(src[start:i]), Line: line, Col: col})
			continue
		}
		// 字符串
		if b == '\'' || b == '"' {
			start := i
			quote := b
			i++
			var sb strings.Builder
			closed := false
			for i < n {
				c := src[i]
				if c == '\n' {
					break
				}
				if c == '\\' && i+1 < n {
					sb.WriteByte(src[i+1])
					i += 2
					continue
				}
				if c == quote {
					i++
					closed = true
					break
				}
				sb.WriteByte(c)
				i++
			}
			if closed {
				add(jsTokString, sb.String(), start, i)
			} else {
				// 未闭合（常见于 JSX 文本中的撇号）：按单个标点处理，避免吞掉后续代码。
				add(jsTokPunct, string(b), start, start+1)
				i = start + 1
			}
			continue
		}
		// 模板字符串
		if b == '`' {
			start := i
			i++
			depth := 0
			var sb strings.Builder
			for i < n {
				c := src[i]
				if c == '\\' && i+1 < n {
					sb.WriteByte(src[i+1])
					i += 2
					continue
				}
				if c == '$' && i+1 < n && src[i+1] == '{' {
					depth++
					sb.WriteString("${")
					i += 2
					continue
				}
				if c == '}' && depth > 0 {
					depth--
					sb.WriteByte(c)
					i++
					continue
				}
				if c == '`' && depth == 0 {
					i++
					break
				}
				sb.WriteByte(c)
				i++
			}
			add(jsTokTemplate, sb.String(), start, i)
			continue
		}
		// 正则字面量
		if b == '/' && regexAllowed() {
			start := i
			i++
			inClass := false
			valid := false
			for i < n {
				c := src[i]
				if c == '\n' {
					break
				}
				if c == '\\' && i+1 < n {
					i += 2
					continue
				}
				if c == '[' {
					inClass = true
				} else if c == ']' {
					inClass = false
				} else if c == '/' && !inClass {
					i++
					valid = true
					break
				}
				i++
			}
			if valid {
				for i < n && isJSIdentPart(src[i]) {
					i++
				}
				add(jsTokRegex, string(src[start:i]), start, i)
				continue
			}
			i = start + 1
			add(jsTokPunct, "/", start, i)
			continue
		}
		// 数字
		if b >= '0' && b <= '9' {
			start := i
			i++
			for i < n && (isJSIdentPart(src[i]) || src[i] == '.') {
				i++
			}
			add(jsTokNumber, string(src[start:i]), start, i)
			continue
		}
		// 标识符（允许 Unicode）
		if isJSIdentStart(b) || b >= 0x80 {
			start := i
			_, size := utf8.DecodeRune(src[i:])
			if size <= 0 {
				size = 1
			}
			i += size
			for i < n {
				if src[i] >= 0x80 {
					_, sz := utf8.DecodeRune(src[i:])
					if sz <= 0 {
						break
					}
					i += sz
					continue
				}
				if !isJSIdentPart(src[i]) {
					break
				}
				i++
			}
			add(jsTokIdent, string(src[start:i]), start, i)
			continue
		}
		// 多字符标点
		start := i
		matched := ""
		for _, op := range jsMultiOps {
			if strings.HasPrefix(string(src[i:]), op) {
				matched = op
				break
			}
		}
		if matched != "" {
			i += len(matched)
			add(jsTokPunct, matched, start, i)
			continue
		}
		i++
		add(jsTokPunct, string(b), start, i)
	}
	eofLine, eofCol := js.position(n)
	js.Tokens = append(js.Tokens, jsToken{Kind: jsTokEOF, Start: n, End: n, Line: eofLine, Col: eofCol})
}

var jsMultiOps = []string{
	">>>=", "===", "!==", ">>>", "<<=", ">>=", "**=", "&&=", "||=", "??=", "...",
	"=>", "==", "!=", "<=", ">=", "&&", "||", "??", "?.", "++", "--", "+=", "-=",
	"*=", "/=", "%=", "&=", "|=", "^=", "<<", ">>", "**", "::",
}

// isJSIdentStart 判断是否为 JS 标识符起始字节。
func isJSIdentStart(b byte) bool {
	return b == '_' || b == '$' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// isJSIdentPart 判断是否为 JS 标识符组成字节。
func isJSIdentPart(b byte) bool {
	return isJSIdentStart(b) || (b >= '0' && b <= '9')
}

// matchJSPair 从开括号下标找到匹配的闭括号下标，未找到返回 -1。
func matchJSPair(tokens []jsToken, i int) int {
	if i < 0 || i >= len(tokens) || tokens[i].Kind != jsTokPunct {
		return -1
	}
	var open, close string
	switch tokens[i].Lit {
	case "(":
		open, close = "(", ")"
	case "{":
		open, close = "{", "}"
	case "[":
		open, close = "[", "]"
	default:
		return -1
	}
	depth := 0
	for j := i; j < len(tokens); j++ {
		if tokens[j].Kind != jsTokPunct {
			continue
		}
		if tokens[j].Lit == open {
			depth++
		} else if tokens[j].Lit == close {
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

// matchJSPairBack 从闭括号下标反向找到匹配的开括号下标。
func matchJSPairBack(tokens []jsToken, i int) int {
	if i < 0 || i >= len(tokens) || tokens[i].Kind != jsTokPunct {
		return -1
	}
	var open, close string
	switch tokens[i].Lit {
	case ")":
		open, close = "(", ")"
	case "}":
		open, close = "{", "}"
	case "]":
		open, close = "[", "]"
	default:
		return -1
	}
	depth := 0
	for j := i; j >= 0; j-- {
		if tokens[j].Kind != jsTokPunct {
			continue
		}
		if tokens[j].Lit == close {
			depth++
		} else if tokens[j].Lit == open {
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

// jsTokAt 安全获取词法单元。
func jsTokAt(tokens []jsToken, i int) jsToken {
	if i < 0 || i >= len(tokens) {
		return jsToken{Kind: jsTokEOF}
	}
	return tokens[i]
}

// jsIsPunct 判断词法单元是否为指定标点或标识符文本。
func jsIsTok(tokens []jsToken, i int, kind jsTokenKind, lit string) bool {
	t := jsTokAt(tokens, i)
	return t.Kind == kind && t.Lit == lit
}

// jsCallInfo 描述一个调用表达式：callee 标识符/选择器与参数括号范围。
type jsCallInfo struct {
	Name     string
	NameIdx  int
	LParen   int
	RParen   int
	Args     []jsArgRange
	Receiver string
}

// jsArgRange 描述调用参数在 token 中的起止下标。
type jsArgRange struct {
	Start int
	End   int
}

// splitJSArgs 切分括号内参数范围。
func splitJSArgs(tokens []jsToken, open, close int) []jsArgRange {
	if open < 0 || close <= open {
		return nil
	}
	var out []jsArgRange
	start := open + 1
	depth := 0
	for i := open + 1; i < close; i++ {
		if tokens[i].Kind == jsTokPunct {
			switch tokens[i].Lit {
			case "(", "{", "[":
				depth++
			case ")", "}", "]":
				depth--
			case ",":
				if depth == 0 {
					out = append(out, jsArgRange{Start: start, End: i})
					start = i + 1
				}
			}
		}
	}
	if start < close {
		out = append(out, jsArgRange{Start: start, End: close})
	}
	return out
}

// jsEnclosingSymbol 查找包含指定词法单元下标的最内层函数名，用于诊断符号定位。
func jsEnclosingSymbol(js *jsSource, idx int) string {
	tokens := js.Tokens
	best := ""
	bestSpan := len(tokens) + 1
	for i := 0; i < len(tokens); i++ {
		if tokens[i].Kind == jsTokIdent && tokens[i].Lit == "function" {
			name := ""
			j := i + 1
			if j < len(tokens) && tokens[j].Kind == jsTokIdent {
				name = tokens[j].Lit
				j++
			}
			for j < len(tokens) && !jsIsTok(tokens, j, jsTokPunct, "(") {
				j++
			}
			if j >= len(tokens) {
				continue
			}
			closeParen := matchJSPair(tokens, j)
			if closeParen < 0 {
				continue
			}
			k := closeParen + 1
			for k < len(tokens) && !jsIsTok(tokens, k, jsTokPunct, "{") {
				k++
			}
			if k >= len(tokens) {
				continue
			}
			closeBrace := matchJSPair(tokens, k)
			if closeBrace < 0 {
				continue
			}
			if k <= idx && idx <= closeBrace {
				span := closeBrace - k
				if span < bestSpan {
					bestSpan = span
					best = name
				}
			}
		}
		if tokens[i].Kind == jsTokPunct && tokens[i].Lit == "=>" {
			// 尝试从箭头函数向前寻找 const/let/var 名称并定位函数体范围。
			name := ""
			startBody := i + 1
			if jsIsTok(tokens, startBody, jsTokPunct, "{") {
				closeBrace := matchJSPair(tokens, startBody)
				if closeBrace < 0 {
					continue
				}
				if !(startBody <= idx && idx <= closeBrace) {
					continue
				}
				for j := i - 1; j >= 0 && j > i-12; j-- {
					if jsIsTok(tokens, j, jsTokPunct, "=") {
						if j-1 >= 0 && tokens[j-1].Kind == jsTokIdent {
							name = tokens[j-1].Lit
						}
						break
					}
				}
				span := closeBrace - startBody
				if span < bestSpan {
					bestSpan = span
					best = name
				}
			}
		}
	}
	return best
}

// sliceSource 返回 token 范围对应的源码文本（已去空白两端）。
func (js *jsSource) tokenText(start, end int) string {
	if start < 0 || end < start || end > len(js.Tokens)-1 {
		return ""
	}
	s := js.Tokens[start].Start
	e := js.Tokens[end].End
	if s < 0 || e > len(js.Src) || e < s {
		return ""
	}
	return strings.TrimSpace(string(js.Src[s:e]))
}
