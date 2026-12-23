// 本文件测试显示宽度、CJK 换行、路径省略与规则级折叠排版。
package console

import (
	"bytes"
	"strings"
	"testing"

	"github.com/YoFut/Standards/internal/report"
)

func TestDisplayWidthAndWrap(t *testing.T) {
	if got := DisplayWidth("abc"); got != 3 {
		t.Fatalf("ASCII 宽度应为 3，实际 %d", got)
	}
	if got := DisplayWidth("中文"); got != 4 {
		t.Fatalf("中文宽度应为 4，实际 %d", got)
	}
	if got := DisplayWidth("\x1b[31m中文\x1b[0m"); got != 4 {
		t.Fatalf("带 ANSI 的中文宽度应为 4，实际 %d", got)
	}
	if got := DisplayWidth("A中B"); got != 4 {
		t.Fatalf("混合宽度应为 4，实际 %d", got)
	}
	lines := WrapText("中文标题测试一二三四五六七八九十", 10, "  ")
	if len(lines) < 2 {
		t.Fatalf("应按宽度换行: %v", lines)
	}
	for i, line := range lines {
		if DisplayWidth(line) > 10 {
			t.Fatalf("第 %d 行超过宽度 10: %q width=%d", i, line, DisplayWidth(line))
		}
		if i > 0 && !strings.HasPrefix(line, "  ") {
			t.Fatalf("续行缺少悬挂缩进: %q", line)
		}
	}
	ell := EllipsizeMiddle("internal/core/devicepki/ca/issuer.go", 24)
	if DisplayWidth(ell) > 24 || !strings.Contains(ell, "…") {
		t.Fatalf("中间省略结果不符合: %q width=%d", ell, DisplayWidth(ell))
	}
	if !strings.HasSuffix(ell, "issuer.go") {
		t.Fatalf("中间省略应保留文件名尾部: %q", ell)
	}
}

func TestRuleFoldingAndWidthAwareLayout(t *testing.T) {
	rep := report.New("check")
	rep.AnalysisMode = "auto"
	rep.ExitCode = 1
	rep.Summary = report.Summary{Error: 14}
	for i := 0; i < 14; i++ {
		rep.Diagnostics = append(rep.Diagnostics, report.Diagnostic{
			ID: "YF-DB-002", Severity: "error",
			Path: "internal/core/very/long/nested/module/path/service" + string(rune('a'+i%4)) + ".go",
			Line: 60 + i, Column: 9, Symbol: "Migrate",
			Message: "普通业务启用 AllowGlobalUpdate、Unscoped、SkipHooks 或启动隐式迁移",
			Remedy:  "按 GORM 类型匹配，独立迁移及维护工具隔离",
			Engine:  "go.types",
		})
	}
	var out, errBuf bytes.Buffer
	r := New(&out, &errBuf, Options{Color: "never", Progress: "none", Width: "64"})
	text := r.RenderReport(rep)
	if strings.Count(text, "YF-DB-002") != 1 {
		t.Fatalf("规则分组标题应只出现一次规则 ID:\n%s", text)
	}
	if strings.Count(text, "普通业务启用") != 1 || strings.Count(text, "SkipHooks") != 1 {
		t.Fatalf("规则标题应只出现一次（可跨行换行）:\n%s", text)
	}
	if strings.Count(text, "按 GORM 类型匹配") != 1 {
		t.Fatalf("修复说明应只出现一次:\n%s", text)
	}
	if !strings.Contains(text, "YF-DB-002 × 14") {
		t.Fatalf("缺少折叠计数头:\n%s", text)
	}
	if !strings.Contains(text, "…") {
		t.Fatalf("长路径应按宽度中间省略:\n%s", text)
	}
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		if w := DisplayWidth(line); w > 64 {
			t.Fatalf("排版行超过宽度 64（%d）: %q", w, line)
		}
	}
	// 按文件/级别分组默认使用紧凑行，不重复长标题。
	for _, gb := range []string{"file", "kind"} {
		r2 := New(&out, &errBuf, Options{Color: "never", Progress: "none", GroupBy: gb, Width: "80"})
		text2 := r2.RenderReport(rep)
		if strings.Contains(text2, "普通业务启用 AllowGlobalUpdate") {
			t.Fatalf("group-by=%s 默认不应重复长标题:\n%s", gb, text2)
		}
		for _, line := range strings.Split(strings.TrimRight(text2, "\n"), "\n") {
			if w := DisplayWidth(line); w > 80 {
				t.Fatalf("group-by=%s 行超过宽度 80（%d）: %q", gb, w, line)
			}
		}
	}
}
