// 本文件提供 Rust 基础语法级检查的辅助扫描函数（非完整语义）。
package runner

import (
	"regexp"
	"strings"
)

// rustHasSafetyComment 判断指定行前 1-3 行是否存在 SAFETY 说明。
func rustHasSafetyComment(src []byte, line int) bool {
	lines := strings.Split(string(src), "\n")
	start := line - 4
	if start < 0 {
		start = 0
	}
	end := line - 1
	if end > len(lines) {
		end = len(lines)
	}
	for i := start; i < end; i++ {
		trim := strings.TrimSpace(lines[i])
		if strings.Contains(strings.ToUpper(trim), "SAFETY:") || strings.Contains(trim, "# Safety") {
			return true
		}
	}
	return false
}

var (
	rustMacroRe   = regexp.MustCompile(`\b(panic|todo|unimplemented|unreachable)\s*!`)
	rustExternRe  = regexp.MustCompile(`extern\s+"C"\s+fn\s+[A-Za-z_][A-Za-z0-9_]*\s*\(([^)]*)\)`)
	rustBadFFIRe  = regexp.MustCompile(`\b(String|Vec|Box|Option|Result|HashMap|&str)\b`)
	rustIndexRe   = regexp.MustCompile(`\b[A-Za-z_][A-Za-z0-9_]*\s*\[[^\]]*\]`)
	rustArithRe   = regexp.MustCompile(`(?:^|[^A-Za-z0-9_])([A-Za-z_][A-Za-z0-9_]*|\d+)\s*([+\-*/%])\s*([A-Za-z_][A-Za-z0-9_]*|\d+)`)
	rustDroppedRe = regexp.MustCompile(`\b(format|vec|String::from)\s*!?\s*\([^;]*\)\s*;`)
)

// rustCleanLine 去掉行注释与字符串内容，避免词法误报。
func rustCleanLine(line string) string {
	if idx := strings.Index(line, "//"); idx >= 0 {
		line = line[:idx]
	}
	var b strings.Builder
	inStr := false
	escaped := false
	for _, r := range line {
		if inStr {
			if escaped {
				escaped = false
				continue
			}
			if r == '\\' {
				escaped = true
				continue
			}
			if r == '"' {
				inStr = false
				b.WriteRune('"')
			}
			continue
		}
		if r == '"' {
			inStr = true
			b.WriteRune('"')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func rustFindMacroCalls(src []byte, names []string) []rustTokenPos {
	var out []rustTokenPos
	for i, raw := range strings.Split(string(src), "\n") {
		line := rustCleanLine(raw)
		for _, loc := range rustMacroRe.FindAllStringSubmatchIndex(line, -1) {
			name := line[loc[2]:loc[3]]
			for _, wanted := range names {
				if name == wanted {
					out = append(out, rustTokenPos{line: i + 1, col: loc[2] + 1})
				}
			}
		}
	}
	return out
}

func rustFindUnsafeFFITypes(src []byte) []rustTokenPos {
	var out []rustTokenPos
	for i, raw := range strings.Split(string(src), "\n") {
		line := raw
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		for _, m := range rustExternRe.FindAllStringSubmatchIndex(line, -1) {
			args := line[m[2]:m[3]]
			if rustBadFFIRe.MatchString(args) {
				out = append(out, rustTokenPos{line: i + 1, col: m[0] + 1})
			}
		}
	}
	return out
}

func rustFindIndexing(src []byte) []rustTokenPos {
	var out []rustTokenPos
	for i, raw := range strings.Split(string(src), "\n") {
		line := rustCleanLine(raw)
		for _, loc := range rustIndexRe.FindAllStringIndex(line, -1) {
			// 排除类型切片与属性。
			seg := line[loc[0]:loc[1]]
			if strings.Contains(seg, ";") || strings.HasPrefix(strings.TrimSpace(seg), "#") {
				continue
			}
			// 只保留变量名后紧跟 [，且变量名不在 & / * 之后。
			if loc[0] == 0 {
				continue
			}
			prev := line[loc[0]-1]
			if prev == '&' || prev == '*' || isIdentByte(prev) {
				continue
			}
			out = append(out, rustTokenPos{line: i + 1, col: loc[0] + 1})
			break
		}
	}
	return out
}

func isIdentByte(b byte) bool {
	return b == '_' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

var rustSafeArithMethods = []string{".checked_", ".wrapping_", ".saturating_", ".overflowing_"}

func rustFindArithmetic(src []byte) []rustTokenPos {
	var out []rustTokenPos
	for i, raw := range strings.Split(string(src), "\n") {
		line := rustCleanLine(raw)
		safe := false
		for _, m := range rustSafeArithMethods {
			if strings.Contains(line, m) {
				safe = true
				break
			}
		}
		if safe {
			continue
		}
		for _, loc := range rustArithRe.FindAllStringSubmatchIndex(line, -1) {
			op := line[loc[4]:loc[5]]
			// 排除 ->、+=、-=、注释等形态。
			after := loc[5]
			if after < len(line) && line[after] == '=' {
				continue
			}
			if op == "-" && loc[1] < len(line) && line[loc[1]] == '>' {
				continue
			}
			out = append(out, rustTokenPos{line: i + 1, col: loc[2] + 1})
			break
		}
	}
	return out
}

func rustFindDroppedMustUse(src []byte) []rustTokenPos {
	var out []rustTokenPos
	for i, raw := range strings.Split(string(src), "\n") {
		line := rustCleanLine(raw)
		for _, loc := range rustDroppedRe.FindAllStringIndex(line, -1) {
			prefix := line[:loc[0]]
			if strings.Contains(prefix, "let ") || strings.Contains(prefix, "drop(") ||
				strings.Contains(prefix, "return") || strings.HasSuffix(strings.TrimSpace(prefix), "=") {
				continue
			}
			out = append(out, rustTokenPos{line: i + 1, col: loc[0] + 1})
			break
		}
	}
	return out
}
