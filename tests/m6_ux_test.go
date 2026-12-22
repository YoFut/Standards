// 本文件验证终端进度、颜色、分组与 JSON 纯净性的黑盒 CLI 行为。
package tests

import (
	"encoding/json"
	"strings"
	"testing"
)

func newUXProject(t *testing.T) string {
	t.Helper()
	dir := newGoModule(t)
	writeFile(t, dir, "a.go", "package p\nimport \"fmt\"\nfunc F(){ fmt.Println(\"x\"); panic(\"bad\") }\n")
	writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"starter-go\"]\n\n[project]\nname = \"ux\"\ninclude = [\"**/*.go\"]\nexclude = []\n")
	return dir
}

func TestM6UXJSONPureAndTextStream(t *testing.T) {
	dir := newUXProject(t)
	res := runYofut(t, dir, nil, "check", "--format", "json", "--color", "always", "--progress", "plain", "--root", dir)
	if res.Exit != 1 {
		t.Fatalf("JSON check 应返回 1: %d", res.Exit)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(res.Stdout), &obj); err != nil {
		t.Fatalf("JSON 模式 stdout 不是单个 JSON 对象: %v\n%s", err, res.Stdout)
	}
	if strings.Contains(res.Stderr, "▶") || strings.Contains(res.Stderr, "\x1b[") {
		t.Fatalf("JSON 模式不应输出进度或颜色: %q", res.Stderr)
	}
	// 文本模式非 TTY：无色 plain 进度写 stderr，分组报告写 stdout。
	res = runYofut(t, dir, nil, "check", "--format", "text", "--root", dir)
	if res.Exit != 1 {
		t.Fatalf("文本 check 应返回 1: %d", res.Exit)
	}
	if strings.Contains(res.Stdout, "\x1b[") || strings.Contains(res.Stderr, "\x1b[") {
		t.Fatal("非 TTY 默认不应输出 ANSI 颜色")
	}
	for _, want := range []string{"错误与阻断 (1)", "警告 (1)", "YF-GO-001", "YF-GO-009", "规则覆盖", "修复:"} {
		if !strings.Contains(res.Stdout, want) {
			t.Fatalf("文本报告缺少 %q:\n%s", want, res.Stdout)
		}
	}
	for _, want := range []string{"▶ check", "ux (go-module", "[go.types]", "✖ ux"} {
		if !strings.Contains(res.Stderr, want) {
			t.Fatalf("串行流式输出缺少 %q:\n%s", want, res.Stderr)
		}
	}
	// 关闭进度后 stderr 为空。
	res = runYofut(t, dir, nil, "check", "--format", "text", "--progress", "none", "--root", dir)
	if res.Stderr != "" {
		t.Fatalf("--progress none 时 stderr 应为空: %q", res.Stderr)
	}
	// 强制颜色。
	res = runYofut(t, dir, nil, "check", "--format", "text", "--color", "always", "--progress", "none", "--root", dir)
	if !strings.Contains(res.Stdout, "\x1b[") {
		t.Fatalf("--color always 应包含 ANSI 颜色")
	}
	// 分组方式。
	res = runYofut(t, dir, nil, "check", "--format", "text", "--progress", "none", "--group-by", "file", "--root", dir)
	if !strings.Contains(res.Stdout, "a.go × 1") {
		t.Fatalf("按文件分组应显示 a.go × 1:\n%s", res.Stdout)
	}
	res = runYofut(t, dir, nil, "check", "--format", "text", "--progress", "none", "--group-by", "kind", "--root", dir)
	for _, want := range []string{"error × 1", "warn × 1"} {
		if !strings.Contains(res.Stdout, want) {
			t.Fatalf("按级别分组缺少 %q:\n%s", want, res.Stdout)
		}
	}
	// 截断与 verbose 实时诊断。
	res = runYofut(t, dir, nil, "check", "--format", "text", "--progress", "none", "--max-issues", "1", "--root", dir)
	if !strings.Contains(res.Stdout, "已省略") {
		t.Fatalf("--max-issues 1 应提示截断:\n%s", res.Stdout)
	}
	res = runYofut(t, dir, nil, "check", "--format", "text", "--progress", "plain", "--verbose", "--root", dir)
	for _, want := range []string{"[ERROR]", "[WARN]", "a.go:3:"} {
		if !strings.Contains(res.Stderr, want) {
			t.Fatalf("--verbose 流式诊断缺少 %q:\n%s", want, res.Stderr)
		}
	}
	// quiet 仅保留错误/故障与摘要。
	res = runYofut(t, dir, nil, "check", "--format", "text", "--progress", "plain", "--quiet", "--root", dir)
	if strings.Contains(res.Stdout, "警告 (1)") || strings.Contains(res.Stdout, "能力提示") {
		t.Fatalf("--quiet 不应输出警告/能力提示:\n%s", res.Stdout)
	}
	if !strings.Contains(res.Stdout, "错误与阻断 (1)") {
		t.Fatalf("--quiet 应保留错误:\n%s", res.Stdout)
	}
	if strings.Contains(res.Stderr, "▶") {
		t.Fatalf("--quiet 不应输出常规进度:\n%s", res.Stderr)
	}
	// 参数校验失败返回 2。
	for _, bad := range [][]string{
		{"--color", "rainbow"}, {"--progress", "spinner2"}, {"--group-by", "folder"}, {"--max-issues", "-1"},
	} {
		args := append([]string{"check"}, bad...)
		args = append(args, "--root", dir)
		res = runYofut(t, dir, nil, args...)
		if res.Exit != 2 {
			t.Fatalf("非法参数 %v 应返回 2，实际 %d", bad, res.Exit)
		}
	}
}
