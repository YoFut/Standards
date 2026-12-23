// 本文件实现计划分析所需的受限源码读取、词法切分、调用/函数结构与缓存。
package plan

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Token 表示一个词法单元；Line/Col 从 1 开始，Col 为 UTF-8 字节位置。
type Token struct {
	Kind byte // I 标识符, N 数字, S 字符串, P 符号
	Text string
	Line int
	Col  int
	Off  int
}

// SourceFile 表示一个已加载并缓存的源文件。
type SourceFile struct {
	Rel         string
	Data        []byte
	Lang        string
	Tokens      []Token
	Digest      string
	parsedFuncs bool
	funcs       []FuncNode
	imports     []string
	allCalls    []Call
}

// Functions 返回缓存的函数解析结果。
func (f *SourceFile) Functions() []FuncNode {
	if !f.parsedFuncs {
		f.funcs = ParseFunctions(f)
		f.parsedFuncs = true
	}
	return f.funcs
}

// Imports 返回缓存的导入列表。
func (f *SourceFile) ImportList() []string {
	if f.imports == nil {
		f.imports = Imports(f)
	}
	return f.imports
}

// Calls 返回缓存的全文件顶层调用列表。
func (f *SourceFile) Calls() []Call {
	if f.allCalls == nil {
		f.allCalls = parseCalls(f.Tokens)
	}
	return f.allCalls
}

// Call 表示一个已解析的调用表达式。
type Call struct {
	Name     string // 完整限定名（如 globalThis.fetch、v.getUint32）
	Recv     string // 接收者表达式链
	RecvType string // 直接构造调用链的接收类型（如 new DataView(...).getUint32 的 DataView）
	Callee   string // 末段名称
	Args     [][]Token
	ArgCount int
	Line     int
	Col      int
	TokStart int
	TokEnd   int
}

// FuncNode 表示文件中的函数/方法定义。
type FuncNode struct {
	Name      string
	RecvType  string
	File      *SourceFile
	Start     int
	End       int
	Line      int
	Col       int
	Params    []string
	Body      []Token
	Calls     []Call
	Class     string
	IsMethod  bool
	Qualified string
}

// AnalysisCache 保存本次目标快照内的解析缓存；跨目标/跨轮次不共享。
type AnalysisCache struct {
	Root       string
	files      map[string]*SourceFile
	ParseCount int
	DigestHits int
}

// NewAnalysisCache 创建限定于单个目标快照的解析缓存。
func NewAnalysisCache(root string) *AnalysisCache {
	return &AnalysisCache{Root: root, files: map[string]*SourceFile{}}
}

// LoadFile 读取并解析单个源码文件；同一路径仅解析一次并复用。
func (c *AnalysisCache) LoadFile(rel string) (*SourceFile, error) {
	key := strings.ToLower(rel)
	if f, ok := c.files[key]; ok {
		c.DigestHits++
		return f, nil
	}
	abs := filepath.Join(c.Root, filepath.FromSlash(rel))
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	lang := detectLang(rel)
	f := &SourceFile{Rel: rel, Data: data, Lang: lang, Digest: "sha256:" + hex.EncodeToString(sum[:])}
	f.Tokens = tokenize(data, lang)
	c.files[key] = f
	c.ParseCount++
	return f, nil
}

// CachedFiles 返回本次缓存中已加载文件的排序相对路径。
func (c *AnalysisCache) CachedFiles() []string {
	out := make([]string, 0, len(c.files))
	for _, f := range c.files {
		out = append(out, f.Rel)
	}
	sort.Strings(out)
	return out
}

func detectLang(rel string) string {
	ext := strings.ToLower(filepath.Ext(rel))
	switch ext {
	case ".go":
		return "go"
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts", ".vue":
		return "js"
	case ".c", ".h":
		return "c"
	case ".cc", ".cpp", ".cxx", ".hpp", ".hh", ".hxx", ".ino":
		return "cpp"
	case ".rs":
		return "rust"
	default:
		return ""
	}
}

func isIdentStart(b byte) bool {
	return b == '_' || b == '$' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b >= 0x80
}

func isIdentPart(b byte) bool {
	return isIdentStart(b) || (b >= '0' && b <= '9')
}

// tokenize 生成带位置的词法单元，跳过空白与注释，字符串整体保留为 S。
func tokenize(src []byte, lang string) []Token {
	var toks []Token
	i, line, col := 0, 1, 1
	advance := func(b byte) {
		i++
		if b == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	for i < len(src) {
		b := src[i]
		if b == ' ' || b == '\t' || b == '\r' || b == '\n' {
			advance(b)
			continue
		}
		// 注释
		if b == '/' && i+1 < len(src) && src[i+1] == '/' {
			for i < len(src) && src[i] != '\n' {
				advance(src[i])
			}
			continue
		}
		if b == '/' && i+1 < len(src) && src[i+1] == '*' {
			advance('/')
			advance('*')
			for i < len(src) {
				if src[i] == '*' && i+1 < len(src) && src[i+1] == '/' {
					advance('*')
					advance('/')
					break
				}
				advance(src[i])
			}
			continue
		}
		startOff, startLine, startCol := i, line, col
		if b == '"' || b == '\'' || b == '`' {
			quote := b
			advance(b)
			backticks := quote == '`'
			if quote == '\'' && lang == "rust" {
				// Rust 生命周期与字符字面量：仅当存在短闭合引号时当作字符字面量。
				if i+2 >= len(src) || src[i+1] == '\\' || src[i+2] != '\'' {
					toks = append(toks, Token{Kind: 'P', Text: "'", Line: startLine, Col: startCol, Off: startOff})
					continue
				}
			}
			for i < len(src) {
				ch := src[i]
				if ch == '\\' && !backticks && i+1 < len(src) {
					advance(ch)
					advance(src[i])
					continue
				}
				if ch == quote {
					advance(ch)
					break
				}
				if ch == '\n' && !backticks {
					break
				}
				advance(ch)
			}
			toks = append(toks, Token{Kind: 'S', Text: string(src[startOff:i]), Line: startLine, Col: startCol, Off: startOff})
			continue
		}
		if isIdentStart(b) {
			j := i
			for j < len(src) && isIdentPart(src[j]) {
				j++
			}
			text := string(src[i:j])
			for i < j {
				advance(src[i])
			}
			toks = append(toks, Token{Kind: 'I', Text: text, Line: startLine, Col: startCol, Off: startOff})
			continue
		}
		if b >= '0' && b <= '9' {
			j := i
			for j < len(src) && (isIdentPart(src[j]) || src[j] == '.') {
				j++
			}
			text := string(src[i:j])
			for i < j {
				advance(src[i])
			}
			toks = append(toks, Token{Kind: 'N', Text: text, Line: startLine, Col: startCol, Off: startOff})
			continue
		}
		// 多字符符号
		three := ""
		if i+2 < len(src) {
			three = string(src[i : i+3])
		}
		two := ""
		if i+1 < len(src) {
			two = string(src[i : i+2])
		}
		for _, op := range []string{"<<=", ">>=", "..."} {
			if three == op {
				toks = append(toks, Token{Kind: 'P', Text: op, Line: startLine, Col: startCol, Off: startOff})
				advance(src[i])
				advance(src[i])
				advance(src[i])
				goto next
			}
		}
		for _, op := range []string{"::", "->", "=>", "==", "!=", "<=", ">=", "&&", "||", "+=", "-=", "*=", "/=", ":=", "++", "--", "<<", ">>", "??", "?."} {
			if two == op {
				toks = append(toks, Token{Kind: 'P', Text: op, Line: startLine, Col: startCol, Off: startOff})
				advance(src[i])
				advance(src[i])
				goto next
			}
		}
		toks = append(toks, Token{Kind: 'P', Text: string(b), Line: startLine, Col: startCol, Off: startOff})
		advance(b)
	next:
	}
	return toks
}

// matchGlob 判断相对路径是否匹配分段 glob（支持 **、*、?）。
func matchGlob(pattern, rel string) bool {
	pp := strings.Split(pattern, "/")
	rp := strings.Split(rel, "/")
	return matchSegments(pp, rp)
}

func matchSegments(pat, path []string) bool {
	if len(pat) == 0 {
		return len(path) == 0
	}
	if pat[0] == "**" {
		if matchSegments(pat[1:], path) {
			return true
		}
		return len(path) > 0 && matchSegments(pat, path[1:])
	}
	if len(path) == 0 {
		return false
	}
	if !matchPiece(pat[0], path[0]) {
		return false
	}
	return matchSegments(pat[1:], path[1:])
}

func matchPiece(piece, s string) bool {
	if !strings.ContainsAny(piece, "*?") {
		return piece == s
	}
	pi, si := 0, 0
	star, match := -1, 0
	for si < len(s) {
		if pi < len(piece) && (piece[pi] == '?' || piece[pi] == s[si]) {
			pi++
			si++
		} else if pi < len(piece) && piece[pi] == '*' {
			star = pi
			match = si
			pi++
		} else if star >= 0 {
			pi = star + 1
			match++
			si = match
		} else {
			return false
		}
	}
	for pi < len(piece) && piece[pi] == '*' {
		pi++
	}
	return pi == len(piece)
}

func matchAny(globs []string, rel string) bool {
	for _, g := range globs {
		if matchGlob(g, rel) {
			return true
		}
	}
	return false
}

// matchQualified 以解析后的限定名/简单名匹配 glob 风格符号模式（* 匹配任意字符）。
// 简单名同时匹配限定名的末段（如 transactionContext 匹配 g.transactionContext）。
func matchQualified(pattern, name string) bool {
	if pattern == "" || name == "" {
		return false
	}
	if strings.HasPrefix(pattern, "property:") || strings.HasPrefix(pattern, "flag:") {
		return false
	}
	if pattern == name {
		return true
	}
	pNorm := strings.ReplaceAll(pattern, "::", ".")
	if strings.ContainsAny(pattern, "*?") {
		for _, v := range symbolVariants(name) {
			if matchPiece(pattern, v) || matchPiece(pNorm, strings.ReplaceAll(v, "::", ".")) {
				return true
			}
		}
		return false
	}
	if !strings.Contains(pattern, ".") && !strings.Contains(pattern, "::") {
		for _, v := range symbolVariants(name) {
			vn := strings.ReplaceAll(v, "::", ".")
			if vn == pattern || strings.HasSuffix(vn, "."+pattern) {
				return true
			}
		}
		return false
	}
	for _, v := range symbolVariants(name) {
		vn := strings.ReplaceAll(v, "::", ".")
		if vn == pNorm || strings.HasSuffix(vn, "."+pNorm) {
			return true
		}
	}
	return false
}

// symbolVariants 返回符号名及其去掉 new 前缀、逐段后缀形式，用于限定名匹配。
func symbolVariants(name string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	add(name)
	base := name
	if strings.HasPrefix(base, "new ") {
		base = strings.TrimPrefix(base, "new ")
		add(base)
	}
	for _, candidate := range []string{name, base} {
		norm := strings.ReplaceAll(candidate, "::", ".")
		parts := strings.Split(norm, ".")
		for i := 0; i < len(parts); i++ {
			add(strings.Join(parts[i:], "."))
		}
	}
	return out
}
