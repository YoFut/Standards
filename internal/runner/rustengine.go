// 本文件实现 YF-RS Rust 规则：调用本机 rustc/cargo clippy 并解析 JSON 诊断，辅以词法检查。
package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/config"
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
		res.Diags = append(res.Diags, rawEngineDiag{RuleID: ruleID, Path: rel, Line: line, Column: col, Symbol: symbol})
	}
	rsFiles := make([]config.File, 0)
	for _, f := range matched {
		if strings.EqualFold(filepath.Ext(f.Rel), ".rs") {
			rsFiles = append(rsFiles, f)
		}
	}
	// 词法级规则与补充检查。
	for _, f := range rsFiles {
		if isRustTestPath(f.Rel) {
			continue
		}
		data, exists, err := safeReadRootFile(root, f.Rel)
		if err != nil {
			res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: f.Rel, Message: err.Error()})
			continue
		}
		if !exists {
			continue
		}
		// RS003：纯业务模块含 unsafe（FFI 模块豁免）。
		if pr, ok := byCheck["rust.unsafe-module"]; ok {
			if !isRustFFIPath(f.Rel) {
				for _, pos := range rustFindUnsafeKeywords(data) {
					if rustLineInTestScope(data, pos.line) {
						continue
					}
					add(pr.Rule.ID, f.Rel, pos.line, pos.col, "")
				}
			}
		}
		// RS001 补充 unwrap_err/expect_err 检查。
		if pr, ok := byCheck["rust.unwrap"]; ok {
			for _, pos := range rustFindMethodCalls(data, []string{"unwrap_err", "expect_err"}) {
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
	}
	// 外部 clippy/rustc 诊断。
	needClippy := false
	for _, pr := range rules {
		if pr.Rule.Check != "rust.unsafe-module" {
			needClippy = true
		}
	}
	if !needClippy {
		return res
	}
	tools, toolErr := ProbeTools(map[string]bool{"rustc": true, "cargo": true, "clippy": true})
	if toolErr != nil {
		res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: toolErr.Error()})
		return res
	}
	for _, t := range tools {
		res.Tools = append(res.Tools, report.Tool{Name: t.Name, Version: t.Version, Digest: t.Digest})
	}
	cargoData, exists, err := safeReadRootFile(root, "Cargo.toml")
	if err != nil {
		res.Failures = append(res.Failures, report.Failure{Kind: "config", Path: "Cargo.toml", Message: err.Error()})
		return res
	}
	if !exists {
		res.Failures = append(res.Failures, report.Failure{Kind: "tool", Path: "Cargo.toml", Message: "未找到 Cargo.toml，无法执行 Rust 检查"})
		return res
	}
	_ = cargoData
	workDir, cleanup, copyErr := copyRustProject(root)
	if copyErr != nil {
		res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: "准备隔离 Rust 构建目录失败: " + copyErr.Error()})
		return res
	}
	defer cleanup()
	targetDir, err := os.MkdirTemp("", "yofut-cargo-target-")
	if err != nil {
		res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: "创建 Cargo 目标缓存失败: " + err.Error()})
		return res
	}
	defer os.RemoveAll(targetDir)

	lintArgs := []string{
		"-W", "clippy::unwrap_used", "-W", "clippy::expect_used",
		"-W", "clippy::panic", "-W", "clippy::todo", "-W", "clippy::unimplemented", "-W", "clippy::unreachable",
		"-W", "clippy::undocumented_unsafe_blocks", "-W", "clippy::missing_safety_doc",
		"-W", "unsafe_op_in_unsafe_fn", "-W", "improper_ctypes", "-W", "improper_ctypes_definitions",
		"-W", "clippy::indexing_slicing",
		"-W", "clippy::arithmetic_side_effects", "-W", "clippy::cast_possible_truncation", "-W", "clippy::cast_sign_loss",
		"-W", "clippy::large_stack_arrays",
		"-W", "unused_must_use", "-W", "static_mut_refs",
	}
	args := []string{"clippy", "--offline", "--quiet", "--message-format=json", "--no-deps", "--"}
	args = append(args, lintArgs...)
	runCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "cargo", args...)
	cmd.Dir = workDir
	env := os.Environ()
	env = setEnv(env, "CARGO_TARGET_DIR", targetDir)
	env = setEnv(env, "CARGO_NET_OFFLINE", "true")
	env = setEnv(env, "RUST_BACKTRACE", "0")
	cmd.Env = env
	stdout, err := cmd.StdoutPipe()
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: "启动 cargo clippy 失败: " + err.Error()})
		return res
	}
	type clippySpan struct {
		FileName    string `json:"file_name"`
		LineStart   int    `json:"line_start"`
		ColumnStart int    `json:"column_start"`
		IsPrimary   bool   `json:"is_primary"`
	}
	type clippyCode struct {
		Code string `json:"code"`
	}
	type clippyMsg struct {
		Level   string       `json:"level"`
		Code    *clippyCode  `json:"code"`
		Message string       `json:"message"`
		Spans   []clippySpan `json:"spans"`
	}
	type clippyLine struct {
		Reason  string    `json:"reason"`
		Message clippyMsg `json:"message"`
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	sawError := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		var rec clippyLine
		if err := json.Unmarshal([]byte(line), &rec); err != nil || rec.Reason != "compiler-message" {
			continue
		}
		if rec.Message.Level == "error" {
			sawError = true
			// 真正的编译错误一律作为故障保留，不能转成普通告警。
			code := ""
			if rec.Message.Code != nil {
				code = rec.Message.Code.Code
			}
			if code == "" || strings.HasPrefix(code, "rustc") || strings.HasPrefix(code, "E") {
				file := ""
				lineNo := 1
				if len(rec.Message.Spans) > 0 {
					file = filepath.ToSlash(rec.Message.Spans[0].FileName)
					lineNo = rec.Message.Spans[0].LineStart
				}
				res.Failures = append(res.Failures, report.Failure{Kind: "tool", Path: file,
					Message: fmt.Sprintf("Rust 编译失败 %s:%d: %s", file, lineNo, truncateText(rec.Message.Message, 240))})
			}
		}
		code := ""
		if rec.Message.Code != nil {
			code = rec.Message.Code.Code
		}
		checkID, ok := rustLintToCheck[code]
		if !ok {
			continue
		}
		pr, selected := byCheck[checkID]
		if !selected {
			continue
		}
		span := clippySpan{}
		foundSpan := false
		for _, sp := range rec.Message.Spans {
			if sp.IsPrimary {
				span = sp
				foundSpan = true
				break
			}
		}
		if !foundSpan && len(rec.Message.Spans) > 0 {
			span = rec.Message.Spans[0]
			foundSpan = true
		}
		if !foundSpan {
			continue
		}
		rel := filepath.ToSlash(span.FileName)
		// 诊断路径可能来自隔离副本；统一转为相对路径。
		if filepath.IsAbs(rel) {
			if r, rerr := filepath.Rel(workDir, filepath.FromSlash(rel)); rerr == nil {
				rel = filepath.ToSlash(r)
			}
		}
		rel = strings.TrimPrefix(rel, "./")
		if isRustTestPath(rel) {
			continue
		}
		// 过滤内联 #[cfg(test)] 范围。
		if data, ok, rerr := safeReadRootFile(root, rel); rerr == nil && ok && rustLineInTestScope(data, span.LineStart) {
			continue
		}
		add(pr.Rule.ID, rel, span.LineStart, span.ColumnStart, "")
	}
	if scanErr := scanner.Err(); scanErr != nil {
		res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: "读取 cargo clippy 输出失败: " + scanErr.Error()})
	}
	if waitErr := cmd.Wait(); waitErr != nil && !sawError {
		res.Failures = append(res.Failures, report.Failure{Kind: "tool", Message: "cargo clippy 执行失败: " + waitErr.Error()})
	}
	_ = exists
	return res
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

// copyRustProject 将 Rust 项目必要文件复制到临时目录，避免写入被检仓库。
func copyRustProject(root string) (string, func(), error) {
	dst, err := os.MkdirTemp("", "yofut-rust-copy-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dst) }
	copyFile := func(rel string) error {
		srcPath := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Lstat(srcPath)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
			return nil
		}
		data, err := os.ReadFile(srcPath)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	}
	for _, rel := range []string{"Cargo.toml", "Cargo.lock", "build.rs"} {
		if err := copyFile(rel); err != nil {
			cleanup()
			return "", nil, err
		}
	}
	for _, dir := range []string{"src", "tests", "benches", "examples"} {
		srcDir := filepath.Join(root, dir)
		if st, err := os.Stat(srcDir); err != nil || !st.IsDir() {
			continue
		}
		err := filepath.WalkDir(srcDir, func(p string, d os.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			if p == srcDir {
				return nil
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
			rel, _ := filepath.Rel(root, p)
			if d.IsDir() {
				return os.MkdirAll(filepath.Join(dst, rel), 0o755)
			}
			data, rerr := os.ReadFile(p)
			if rerr != nil {
				return rerr
			}
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dst, rel)), 0o755); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
		})
		if err != nil {
			cleanup()
			return "", nil, err
		}
	}
	return dst, cleanup, nil
}
