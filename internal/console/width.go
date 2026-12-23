// 本文件提供终端显示宽度、CJK 宽度、截断与换行工具。
package console

import (
	"os"
	"strconv"
	"strings"
	"unicode"
)

// ansiPattern 用于剥离 ANSI SGR 序列后计算显示宽度。
func stripANSI(s string) string {
	if !strings.Contains(s, "\x1b[") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '\x1b' && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && s[j] != 'm' {
				j++
			}
			if j < len(s) {
				i = j + 1
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// RuneWidth 返回单个 rune 的终端显示宽度（东亚宽字符按 2，组合字符按 0）。
func RuneWidth(r rune) int {
	if r == 0 || r == '\n' || r == '\r' {
		return 0
	}
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	if r < 0x20 || (r >= 0x7f && r < 0xa0) {
		return 0
	}
	if isWideRune(r) {
		return 2
	}
	return 1
}

func isWideRune(r rune) bool {
	switch {
	case r >= 0x1100 && r <= 0x115f:
		return true
	case r >= 0x2e80 && r <= 0x303e:
		return true
	case r >= 0x3041 && r <= 0x33ff:
		return true
	case r >= 0x3400 && r <= 0x4dbf:
		return true
	case r >= 0x4e00 && r <= 0x9fff:
		return true
	case r >= 0xa000 && r <= 0xa4cf:
		return true
	case r >= 0xac00 && r <= 0xd7a3:
		return true
	case r >= 0xf900 && r <= 0xfaff:
		return true
	case r >= 0xfe10 && r <= 0xfe19:
		return true
	case r >= 0xfe30 && r <= 0xfe6f:
		return true
	case r >= 0xff00 && r <= 0xff60:
		return true
	case r >= 0xffe0 && r <= 0xffe6:
		return true
	case r >= 0x1f300 && r <= 0x1f64f:
		return true
	case r >= 0x1f900 && r <= 0x1f9ff:
		return true
	case r >= 0x20000 && r <= 0x3fffd:
		return true
	}
	return false
}

// DisplayWidth 返回去除 ANSI 转义后的终端显示宽度。
func DisplayWidth(s string) int {
	plain := stripANSI(s)
	w := 0
	for _, r := range plain {
		w += RuneWidth(r)
	}
	return w
}

// PadDisplay 在右侧补空格至指定显示宽度（不会截断）。
func PadDisplay(s string, width int) string {
	w := DisplayWidth(s)
	if w >= width {
		return s
	}
	return s + strings.Repeat(" ", width-w)
}

// TruncateDisplay 按显示宽度截断并添加省略号；ANSI 序列原样保留在末尾之外。
func TruncateDisplay(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if DisplayWidth(s) <= width {
		return s
	}
	if width == 1 {
		return "…"
	}
	target := width - 1
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := RuneWidth(r)
		if w+rw > target {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	return b.String() + "…"
}

// EllipsizeMiddle 按显示宽度从中间省略，优先保留路径尾部与文件名。
func EllipsizeMiddle(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if DisplayWidth(s) <= width {
		return s
	}
	if width <= 3 {
		return TruncateDisplay(s, width)
	}
	runes := []rune(s)
	left := make([]rune, 0, len(runes))
	right := make([]rune, 0, len(runes))
	budget := width - 1 // 省略号占 1
	lw, rw := 0, 0
	li, ri := 0, len(runes)-1
	for li <= ri {
		// 优先保留右侧（文件名与尾部目录）。
		rr := RuneWidth(runes[ri])
		if rw+rr <= budget-(budget/2)+1 && li <= ri {
			right = append(right, runes[ri])
			rw += rr
			ri--
			continue
		}
		if li <= ri {
			rl := RuneWidth(runes[li])
			if lw+rl+rw+1 <= budget {
				left = append(left, runes[li])
				lw += rl
				li++
				continue
			}
		}
		if li > ri {
			break
		}
		// 右侧已满，丢弃左侧剩余。
		break
	}
	// 反转 right。
	for i, j := 0, len(right)-1; i < j; i, j = i+1, j-1 {
		right[i], right[j] = right[j], right[i]
	}
	out := string(left) + "…" + string(right)
	if DisplayWidth(out) > width {
		return TruncateDisplay(out, width)
	}
	return out
}

// WrapText 按显示宽度换行；续行使用 indent 缩进（第一行不加）。
// 中英文混排时优先在空白处断行，避免从 ASCII 单词/标识符中间切开。
func WrapText(s string, width int, indent string) []string {
	if width <= 0 {
		return []string{s}
	}
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		if para == "" {
			lines = append(lines, "")
			continue
		}
		indentW := DisplayWidth(indent)
		avail := width - indentW
		if avail < 8 {
			avail = 8
		}
		cur := []rune{}
		curW := 0
		flush := func() {
			line := strings.TrimRight(string(cur), " ")
			lines = append(lines, line)
			cur = cur[:0]
			curW = 0
			for _, r := range indent {
				cur = append(cur, r)
				curW += RuneWidth(r)
			}
		}
		for _, r := range para {
			rw := RuneWidth(r)
			if curW+rw > avail && curW > indentW {
				if isWordBreakCandidate(r) {
					// 回退到当前行最后一个空白处，把未完成的 ASCII 单词带到下一行。
					cut := -1
					for i := len(cur) - 1; i > indentW; i-- {
						if cur[i] == ' ' || cur[i] == '\t' {
							cut = i
							break
						}
					}
					if cut > 0 {
						carry := append([]rune{}, cur[cut+1:]...)
						cur = cur[:cut]
						flush()
						if len(cur) > 0 {
							// flush 已写入 indent；carry 需要追加在当前新行之后。
						}
						cur = append(cur[:len(cur):len(cur)], carry...)
						for _, cr := range carry {
							curW += RuneWidth(cr)
						}
					} else {
						flush()
					}
				} else {
					flush()
				}
			}
			cur = append(cur, r)
			curW += rw
		}
		if len(cur) > 0 {
			line := strings.TrimRight(string(cur), " ")
			if line != "" {
				lines = append(lines, line)
			}
		}
	}
	return lines
}

func isWordBreakCandidate(r rune) bool {
	if r >= 0x80 {
		return false
	}
	if r == ' ' || r == '\t' || r == '，' || r == '。' || r == '；' {
		return true
	}
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' || r == '/'
}

// ResolveWidth 解析终端宽度；auto 读取 COLUMNS 或平台终端尺寸，失败回退 100。
func ResolveWidth(mode string, out interface{}) int {
	mode = strings.TrimSpace(mode)
	if mode != "" && !strings.EqualFold(mode, "auto") {
		if n, err := strconv.Atoi(mode); err == nil && n > 0 {
			if n < 20 {
				n = 20
			}
			return n
		}
		return 100
	}
	if raw := strings.TrimSpace(os.Getenv("COLUMNS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			if n < 20 {
				n = 20
			}
			return n
		}
	}
	if f, ok := out.(*os.File); ok && f != nil {
		if n := terminalWidth(f); n > 0 {
			if n < 20 {
				n = 20
			}
			return n
		}
	}
	return 100
}
