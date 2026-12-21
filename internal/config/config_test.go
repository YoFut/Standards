// Package config 单元测试验证匹配模式、越界拒绝与摘要确定性。
//
// 文件类型：配置与路径匹配测试
package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMatchPatternRootAndNested 验证 ** 匹配零到多级目录，根 main.go 必须命中。
func TestMatchPatternRootAndNested(t *testing.T) {
	p, err := CompilePattern("**/*.go")
	if err != nil {
		t.Fatalf("编译模式失败: %v", err)
	}
	cases := map[string]bool{
		"main.go":       true,
		"service.go":    true,
		"a/b/c.go":      true,
		"a/b/c.txt":     false,
		"vendor/x/y.go": true,
		"目录/中文.go":      true,
	}
	for rel, want := range cases {
		if got := p.Match(rel); got != want {
			t.Fatalf("模式 **/*.go 匹配 %q 期望 %v，实际 %v", rel, want, got)
		}
	}
	ex, err := CompilePattern("vendor/**")
	if err != nil {
		t.Fatal(err)
	}
	if !ex.Match("vendor/a/b.go") {
		t.Fatal("vendor/** 应命中嵌套文件")
	}
	if ex.Match("vendorx/a.go") {
		t.Fatal("vendor/** 不应命中 vendorx")
	}
}

// TestValidatePatternsRejectEscape 验证绝对路径、反斜杠与 .. 越界被拒绝。
func TestValidatePatternsRejectEscape(t *testing.T) {
	bad := []string{"/etc/**", "C:/etc/**", "../outside/**", "a/../b.go", `a\b.go`, "", "a//b.go", "[bad"}
	for _, pattern := range bad {
		if _, err := CompilePattern(pattern); err == nil {
			t.Fatalf("模式 %q 应被拒绝", pattern)
		}
	}
}

// TestMatchFilesRejectsOutsideSymlink 验证扫描项目时拒绝指向外部的链接。
func TestMatchFilesRejectsOutsideSymlink(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "proj")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outside, "secret.go")
	if err := os.WriteFile(outsideFile, []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link.go")
	if err := os.Symlink(outsideFile, link); err != nil {
		t.Skipf("当前环境不支持创建符号链接: %v", err)
	}
	_, err := MatchFiles(root, []string{"**/*.go"}, nil)
	if err == nil {
		t.Fatal("指向外部的链接应被拒绝")
	}
	if !strings.Contains(err.Error(), "指向项目外部") {
		t.Fatalf("错误消息应说明越界链接: %v", err)
	}
}

// TestDigestStableAcrossLineEndings 验证摘要排除换行差异且与路径排序无关。
func TestDigestStableAcrossLineEndings(t *testing.T) {
	a := HashEntries(map[string][]byte{
		"rules/B.toml": []byte("b = 1\r\n"),
		"rules/A.toml": []byte("a = 1\n"),
	})
	b := HashEntries(map[string][]byte{
		"rules/B.toml": []byte("b = 1\n"),
		"rules/A.toml": []byte("a = 1\n"),
	})
	if a != b {
		t.Fatalf("LF 规范化或路径排序不稳定: %s != %s", a, b)
	}
	if !strings.HasPrefix(a, "sha256:") {
		t.Fatalf("摘要格式错误: %s", a)
	}
}
