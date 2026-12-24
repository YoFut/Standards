// 本文件实现 YF-RS Rust 规则：调用本机 rustc/cargo clippy 并解析 JSON 诊断，辅以词法检查。
package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/progress"
	"github.com/YoFut/Standards/internal/report"
)

// rustLintToCheck 映射 Clippy/Rustc lint 代码到检查器 ID。
var rustLintToCheck = map[string]string{
	"clippy::unwrap_used":                "rust.unwrap",
	"clippy::expect_used":                "rust.unwrap",
	"clippy::panic":                      "rust.panic-macros",
	"clippy::todo":                       "rust.panic-macros",
	"clippy::unimplemented":              "rust.panic-macros",
	"clippy::unreachable":                "rust.panic-macros",
	"unsafe_op_in_unsafe_fn":             "rust.unsafe-doc",
	"clippy::undocumented_unsafe_blocks": "rust.unsafe-doc",
	"clippy::missing_safety_doc":         "rust.unsafe-doc",
	"improper_ctypes":                    "rust.ffi-types",
	"improper_ctypes_definitions":        "rust.ffi-types",
	"clippy::indexing_slicing":           "rust.indexing",
	"clippy::arithmetic_side_effects":    "rust.arithmetic",
	"clippy::cast_possible_truncation":   "rust.arithmetic",
	"clippy::cast_sign_loss":             "rust.arithmetic",
	"clippy::large_stack_arrays":         "rust.large-stack",
	"unused_must_use":                    "rust.must-use-static-mut",
	"static_mut_refs":                    "rust.must-use-static-mut",
}

// analyzeRust 执行 rust.diag 引擎的 Rust 规则。
func analyzeRust(ctx context.Context, root string, opt Options, matched []config.File, rules []planRule) engineResult {
	var res engineResult
	byCheck := map[string]planRule{}
	for _, pr := range rules {
		byCheck[pr.Rule.Check] = pr
	}
	seen := map[string]bool{}
	add := func(ruleID, rel string, line, col int, symbol string) {
		if rel == "" {
			return
		}
		rel = filepath.ToSlash(rel)
		key := fmt.Sprintf("%s|%s|%d|%d|%s", ruleID, rel, line, col, symbol)
		if seen[key] {
			return
		}
		seen[key] = true
		res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: line, Column: col, Symbol: symbol, Origin: diagOriginLexicalFallback})
	}
	rsFiles := make([]config.File, 0)
	for _, f := range matched {
		if strings.EqualFold(filepath.Ext(f.Rel), ".rs") {
			rsFiles = append(rsFiles, f)
		}
	}
	// 词法/语法级基础规则（basic 与 auto/native 均执行）。
	res.Evidence = append(res.Evidence, report.Evidence{
		Engine: "rust.diag", Kind: "builtin", Level: "syntax", Source: "内置 Rust 词法与模式分析",
		Detail: "基础语法/模式证据；完整借用、类型与跨 crate 语义依赖 Clippy",
	})
	for idx, f := range rsFiles {
		if isRustTestPath(f.Rel) || cfgTestModule(root, f.Rel) {
			continue
		}
		if opt.analysisMode() == "basic" {
			emitProgress(opt, progress.Event{Phase: "engine", Engine: "rust.diag", Message: "内置 Rust 分析", LocalDone: idx, LocalTotal: len(rsFiles), Unit: "files"})
		}
		data, exists, err := safeReadRootFile(root, f.Rel)
		if err != nil {
			res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: f.Rel, Message: err.Error()})
			continue
		}
		if !exists {
			continue
		}
		// RS003：纯业务模块含 unsafe（FFI 模块豁免；前序 SAFETY 说明豁免）。
		if pr, ok := byCheck["rust.unsafe-module"]; ok {
			if !isRustFFIPath(f.Rel) {
				for _, pos := range rustFindUnsafeKeywords(data) {
					if rustLineInTestScope(data, pos.line) || rustHasSafetyComment(data, pos.line) {
						continue
					}
					add(pr.Rule.ID, f.Rel, pos.line, pos.col, "")
				}
			}
		}
		// RS004：unsafe 缺少安全说明/契约。
		if pr, ok := byCheck["rust.unsafe-doc"]; ok {
			for _, pos := range rustFindUnsafeKeywords(data) {
				if rustLineInTestScope(data, pos.line) || rustHasSafetyComment(data, pos.line) {
					continue
				}
				add(pr.Rule.ID, f.Rel, pos.line, pos.col, "")
			}
		}
		// RS001：unwrap/expect 系列。
		if pr, ok := byCheck["rust.unwrap"]; ok {
			for _, pos := range rustFindMethodCalls(data, []string{"unwrap", "expect", "unwrap_err", "expect_err"}) {
				if rustLineInTestScope(data, pos.line) {
					continue
				}
				add(pr.Rule.ID, f.Rel, pos.line, pos.col, "")
			}
		}
		// RS002：panic/todo/unimplemented/unreachable 宏。
		if pr, ok := byCheck["rust.panic-macros"]; ok {
			for _, pos := range rustFindMacroCalls(data, []string{"panic", "todo", "unimplemented", "unreachable"}) {
				if rustLineInTestScope(data, pos.line) {
					continue
				}
				add(pr.Rule.ID, f.Rel, pos.line, pos.col, "")
			}
		}
		// RS005：FFI 导出函数使用非 FFI 安全类型。
		if pr, ok := byCheck["rust.ffi-types"]; ok {
			for _, pos := range rustFindUnsafeFFITypes(data) {
				add(pr.Rule.ID, f.Rel, pos.line, pos.col, "")
			}
		}
		// RS006：索引/切片模式。
		if pr, ok := byCheck["rust.indexing"]; ok {
			for _, pos := range rustFindIndexing(data) {
				if rustLineInTestScope(data, pos.line) {
					continue
				}
				add(pr.Rule.ID, f.Rel, pos.line, pos.col, "")
			}
		}
		// RS007：未检查算术运算。
		if pr, ok := byCheck["rust.arithmetic"]; ok {
			for _, pos := range rustFindArithmetic(data) {
				if rustLineInTestScope(data, pos.line) {
					continue
				}
				add(pr.Rule.ID, f.Rel, pos.line, pos.col, "")
			}
		}
		// RS008 大栈数组补充检查。
		if pr, ok := byCheck["rust.large-stack"]; ok {
			limit := rustStackArrayLimit(pr.Rule)
			for _, pos := range rustFindLargeArrays(data, limit) {
				if rustLineInTestScope(data, pos.line) {
					continue
				}
				add(pr.Rule.ID, f.Rel, pos.line, pos.col, "")
			}
		}
		// RS009：must_use 结果被丢弃或 static mut 引用。
		if pr, ok := byCheck["rust.must-use-static-mut"]; ok {
			for _, pos := range rustFindDroppedMustUse(data) {
				if rustLineInTestScope(data, pos.line) {
					continue
				}
				add(pr.Rule.ID, f.Rel, pos.line, pos.col, "")
			}
		}
	}
	// 外部 clippy/rustc 诊断：basic 零外部进程；auto 可选增强；native 强制能力。
	if opt.analysisMode() == "basic" {
		return res
	}
	return runRustNative(ctx, root, opt, res, byCheck, rsFiles)
}

// isRustTestPath 判断是否位于测试目录或测试文件名。
func isRustTestPath(rel string) bool {
	lower := strings.ToLower(filepath.ToSlash(rel))
	parts := strings.Split(lower, "/")
	for _, p := range parts {
		if p == "tests" || p == "benches" || p == "examples" || p == "testdata" {
			return true
		}
	}
	base := filepath.Base(lower)
	return strings.HasSuffix(base, "_test.rs")
}

// isRustFFIPath 判断是否为隔离的 FFI 子模块。
func isRustFFIPath(rel string) bool {
	lower := strings.ToLower(filepath.ToSlash(rel))
	for _, seg := range strings.Split(lower, "/") {
		if seg == "ffi" || strings.HasPrefix(seg, "ffi_") || strings.HasPrefix(seg, "ffi.") {
			return true
		}
	}
	return strings.HasSuffix(lower, "/ffi.rs") || lower == "ffi.rs"
}

// rustTokenPos 表示 Rust 词法检查命中位置。
type rustTokenPos struct {
	line int
	col  int
}

// rustFindUnsafeKeywords 跳过注释/字符串扫描 unsafe 关键字。
func rustFindUnsafeKeywords(src []byte) []rustTokenPos {
	return rustScanIdent(src, "unsafe")
}

// rustScanIdent 跳过注释与字符串扫描指定标识符。
func rustScanIdent(src []byte, target string) []rustTokenPos {
	var out []rustTokenPos
	n := len(src)
	line, col := 1, 1
	advance := func(b byte) {
		if b == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	i := 0
	for i < n {
		b := src[i]
		if b == ' ' || b == '\t' || b == '\r' || b == '\n' {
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
			depth := 1
			advance('/')
			advance('*')
			i += 2
			for i < n && depth > 0 {
				if i+1 < n && src[i] == '/' && src[i+1] == '*' {
					depth++
					advance('/')
					advance('*')
					i += 2
					continue
				}
				if i+1 < n && src[i] == '*' && src[i+1] == '/' {
					depth--
					advance('*')
					advance('/')
					i += 2
					continue
				}
				advance(src[i])
				i++
			}
			continue
		}
		// 字符串与原始字符串。
		if b == '"' {
			advance(b)
			i++
			for i < n {
				c := src[i]
				if c == '\\' && i+1 < n {
					advance(c)
					advance(src[i+1])
					i += 2
					continue
				}
				if c == '"' {
					advance(c)
					i++
					break
				}
				advance(c)
				i++
			}
			continue
		}
		if b == 'r' && i+1 < n && (src[i+1] == '#' || src[i+1] == '"') {
			j := i + 1
			hashes := 0
			for j < n && src[j] == '#' {
				hashes++
				advance('#')
				j++
			}
			if j < n && src[j] == '"' {
				advance('r')
				advance('"')
				j++
				for j < n {
					if src[j] == '"' {
						k := j + 1
						cnt := 0
						for cnt < hashes && k < n && src[k] == '#' {
							cnt++
							k++
						}
						if cnt == hashes {
							for t := j; t < k; t++ {
								advance(src[t])
							}
							j = k
							break
						}
					}
					advance(src[j])
					j++
				}
				i = j
				continue
			}
		}
		if b == '\'' {
			// 字符字面量与生命周期：向前寻找闭合单引号。
			j := i + 1
			closed := false
			if j < n && src[j] == '\\' {
				j += 2
			} else {
				j++
			}
			if j < n && src[j] == '\'' {
				advance('\'')
				advance(src[i+1])
				if j > i+1 {
					advance('\'')
				}
				i = j + 1
				closed = true
			}
			if closed {
				continue
			}
			// 生命周期标记：跳过单引号与后续标识符。
			advance(b)
			i++
			continue
		}
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' {
			startLine, startCol := line, col
			start := i
			for i < n && ((src[i] >= 'a' && src[i] <= 'z') || (src[i] >= 'A' && src[i] <= 'Z') || (src[i] >= '0' && src[i] <= '9') || src[i] == '_') {
				advance(src[i])
				i++
			}
			if string(src[start:i]) == target {
				out = append(out, rustTokenPos{line: startLine, col: startCol})
			}
			continue
		}
		advance(b)
		i++
	}
	return out
}

// rustFindMethodCalls 查找 .method( 形式的方法调用。
func rustFindMethodCalls(src []byte, names []string) []rustTokenPos {
	var out []rustTokenPos
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	for _, name := range names {
		for _, pos := range rustScanIdent(src, name) {
			// 行文本检查前置点号与方法调用后缀。
			lines := strings.Split(string(src), "\n")
			if pos.line-1 < len(lines) && pos.line-1 >= 0 {
				l := lines[pos.line-1]
				before := l[:minInt(pos.col-1, len(l))]
				after := l[minInt(pos.col-1+len(name), len(l)):]
				if strings.HasSuffix(strings.TrimSpace(before), ".") && strings.HasPrefix(strings.TrimSpace(after), "(") {
					out = append(out, pos)
				}
			}
		}
	}
	return out
}

// minInt 返回较小整数。
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// rustLineInTestScope 判断行是否位于 #[cfg(test)] 块内。
func rustLineInTestScope(src []byte, line int) bool {
	lines := strings.Split(string(src), "\n")
	depth := 0
	inTest := false
	testDepth := 0
	for i, l := range lines {
		if i+1 > line {
			break
		}
		trim := strings.TrimSpace(l)
		if strings.Contains(strings.ReplaceAll(trim, " ", ""), "#[cfg(test)]") {
			inTest = true
			continue
		}
		if inTest && !strings.Contains(trim, "#[cfg(test)]") {
			opens := strings.Count(l, "{")
			closes := strings.Count(l, "}")
			if testDepth == 0 && opens > 0 && !strings.Contains(trim, "mod tests;") {
				testDepth = depth + opens
			}
			depth += opens - closes
			if testDepth > 0 {
				if i+1 == line {
					return true
				}
				if depth < testDepth {
					testDepth = 0
					inTest = false
				}
			}
		} else {
			depth += strings.Count(l, "{") - strings.Count(l, "}")
		}
	}
	return false
}

// rustStackArrayLimit 读取规则参数中的大数组元素阈值，默认 4096。
func rustStackArrayLimit(rule *catalog.Rule) int {
	if rule == nil || rule.Params == nil {
		return 4096
	}
	switch n := rule.Params["stack_array_threshold"].(type) {
	case int64:
		return int(n)
	case float64:
		return int(n)
	}
	return 4096
}

// rustFindLargeArrays 查找 [value; N] 形式的大数组（N 超过阈值）。
func rustFindLargeArrays(src []byte, limit int) []rustTokenPos {
	// 单行正则足够覆盖常见固定数组声明；跳过注释与字符串的简易做法。
	var out []rustTokenPos
	re := regexp.MustCompile(`\[\s*[^;\]]+\s*;\s*(\d+)\s*\]`)
	for i, line := range strings.Split(string(src), "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "//") || strings.Contains(trim, "\"") {
			continue
		}
		for _, m := range re.FindAllStringSubmatch(line, -1) {
			n, err := strconv.Atoi(m[1])
			if err == nil && n > limit {
				col := strings.Index(line, m[0]) + 1
				out = append(out, rustTokenPos{line: i + 1, col: col})
			}
		}
	}
	return out
}

// copyRustProject 将 Rust 项目目录（含 workspace 成员）复制到隔离临时目录，排除构建缓存与版本库。
//
// 若 .cargo/config.toml 引用了项目内相对 vendor 目录（如 ../.tools/rust_vendor），
// 会按相同相对布局复制进隔离根，避免临时目录破坏相对路径；项目外路径不复制。
func copyRustProject(projectRoot, srcRoot string) (string, func(), error) {
	base, err := os.MkdirTemp("", "yofut-rust-copy-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(base) }
	relDir, rerr := filepath.Rel(projectRoot, srcRoot)
	if rerr != nil || relDir == "." || relDir == "" {
		relDir = filepath.Base(filepath.Clean(srcRoot))
	}
	workDir := filepath.Join(base, relDir)
	if err := copyRustTree(srcRoot, workDir); err != nil {
		cleanup()
		return "", nil, err
	}
	// 复制 .cargo/config.toml 引用的项目内相对 vendor 目录。
	cfgData, cfgErr := os.ReadFile(filepath.Join(srcRoot, ".cargo", "config.toml"))
	if cfgErr == nil {
		dirRe := regexp.MustCompile(`(?m)^\s*directory\s*=\s*"([^"]+)"`)
		seen := map[string]bool{}
		for _, m := range dirRe.FindAllStringSubmatch(string(cfgData), -1) {
			rel := strings.TrimSpace(m[1])
			if rel == "" || filepath.IsAbs(rel) || strings.Contains(rel, "://") {
				continue
			}
			srcVendor := filepath.Clean(filepath.Join(srcRoot, filepath.FromSlash(rel)))
			if seen[srcVendor] || !isDir(srcVendor) || !withinRootAbs(projectRoot, srcVendor) {
				continue
			}
			seen[srcVendor] = true
			dstVendor := filepath.Clean(filepath.Join(workDir, filepath.FromSlash(rel)))
			if !withinRootAbs(base, dstVendor) {
				continue
			}
			if cerr := copyRustTree(srcVendor, dstVendor); cerr != nil {
				cleanup()
				return "", nil, cerr
			}
		}
	}
	return workDir, cleanup, nil
}

// copyRustTree 复制目录树到目标目录，排除构建缓存、版本库与符号链接。
func copyRustTree(src, dst string) error {
	skip := map[string]bool{".git": true, "target": true, "node_modules": true, ".yofut": true, ".pio": true, "dist": true, "build": true}
	return filepath.WalkDir(src, func(p string, d os.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if p == src {
			return os.MkdirAll(dst, 0o755)
		}
		if d.IsDir() && skip[d.Name()] {
			return filepath.SkipDir
		}
		info, lerr := os.Lstat(p)
		if lerr != nil {
			return lerr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, rerr := filepath.Rel(src, p)
		if rerr != nil {
			return rerr
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		data, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		if merr := os.MkdirAll(filepath.Dir(target), 0o755); merr != nil {
			return merr
		}
		return os.WriteFile(target, data, 0o644)
	})
}

// 仅排除父模块明确声明为 cfg(test) 的外部 tests.rs，不能只看文件名。
var testModuleDecl = regexp.MustCompile(`(?m)^[ 	]*#\[cfg\(test\)\]\s*mod\s+tests\s*;`)

func cfgTestModule(root, rel string) bool {
	if filepath.Base(rel) != "tests.rs" {
		return false
	}
	dir := filepath.Dir(rel)
	for _, parent := range []string{filepath.Join(dir, "mod.rs"), filepath.Join(dir, "lib.rs"), filepath.Join(dir, "main.rs"), dir + ".rs"} {
		data, ok, err := safeReadRootFile(root, filepath.ToSlash(parent))
		if err == nil && ok && testModuleDecl.Match(data) {
			return true
		}
	}
	return false
}
