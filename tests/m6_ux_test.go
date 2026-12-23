// 本文件验证终端进度、颜色、分组与 JSON 纯净性的黑盒 CLI 行为。
package tests

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/YoFut/Standards/internal/console"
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

func TestM6UXColorsAllCommandsAndWidth(t *testing.T) {
	dir := newUXProject(t)
	root := repoRoot(t)
	// --help 在强制颜色时着色，默认非 TTY 无色且内容完整。
	helpColor := runYofut(t, root, nil, "--help", "--color", "always")
	if helpColor.Exit != 0 || !strings.Contains(helpColor.Stdout, "\x1b[") {
		t.Fatalf("--help --color always 应成功且含颜色: exit=%d", helpColor.Exit)
	}
	for _, want := range []string{"--mode", "--width", "--group-by", "check", "discover", "compatibility"} {
		if !strings.Contains(helpColor.Stdout, want) {
			t.Fatalf("--help 缺少 %q", want)
		}
	}
	helpPlain := runYofut(t, root, nil, "--help")
	if helpPlain.Exit != 0 || strings.Contains(helpPlain.Stdout, "\x1b[") || !strings.Contains(helpPlain.Stdout, "--width") {
		t.Fatalf("默认 --help 应为无色完整帮助: exit=%d", helpPlain.Exit)
	}
	// 各类文本命令在 --color always 下均含颜色标记。
	cmds := [][]string{
		{"version", "--format", "text", "--color", "always"},
		{"rules", "--color", "always", "--root", root},
		{"explain", "YF-GO-009", "--color", "always", "--root", root},
		{"docs", "check", "--color", "always", "--root", root},
		{"compatibility", "check", "--color", "always"},
		{"discover", "--color", "always", "--root", dir},
		{"doctor", "--color", "always", "--root", dir},
		{"check", "--format", "text", "--progress", "none", "--color", "always", "--root", dir},
	}
	for _, args := range cmds {
		res := runYofut(t, dir, nil, args...)
		if !strings.Contains(res.Stdout, "\x1b[") {
			t.Fatalf("命令 %v 文本输出应包含 ANSI 颜色: exit=%d stdout=%q", args, res.Exit, res.Stdout)
		}
	}
	// 宽度感知：长路径规则折叠，标题/修复只出现一次且行宽受限。
	long := newGoModule(t)
	writeFile(t, long, "very/long/nested/directory/structure/module/service.go", "package p\nfunc F(){ panic(\"a\") }\nfunc G(){ panic(\"b\") }\n")
	writeFile(t, long, ".yofut.toml", "schema = 1\nextends = [\"starter-go\"]\n\n[project]\nname = \"width\"\ninclude = [\"**/*.go\"]\nexclude = []\n")
	res := runYofut(t, long, nil, "check", "--format", "text", "--progress", "none", "--width", "60", "--group-by", "rule", "--root", long)
	if res.Exit != 1 {
		t.Fatalf("长路径项目应返回 1: %d", res.Exit)
	}
	if strings.Count(res.Stdout, "请求或领域函数直接") != 1 || strings.Count(res.Stdout, "panic、os.Exit") != 1 {
		t.Fatalf("同一规则长标题应折叠为一次（可跨行换行）:\n%s", res.Stdout)
	}
	if !strings.Contains(res.Stdout, "…") {
		t.Fatalf("长路径应按宽度省略:\n%s", res.Stdout)
	}
	for _, line := range strings.Split(strings.TrimRight(res.Stdout, "\n"), "\n") {
		if w := console.DisplayWidth(line); w > 60 {
			t.Fatalf("宽度 60 输出超宽（%d）: %q", w, line)
		}
	}
	// 非法宽度值返回 2。
	bad := runYofut(t, dir, nil, "check", "--width", "abc", "--root", dir)
	if bad.Exit != 2 {
		t.Fatalf("非法 --width 应返回 2，实际 %d", bad.Exit)
	}
}
