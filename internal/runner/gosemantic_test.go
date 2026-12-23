// 本文件验证 Go 语义事实：接收者同名方法区分、接口动态分派未知边、构建标签覆盖缺口与工具链版本协商。
package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/YoFut/Standards/internal/config"
)

func runtimeGoSeries() string {
	v := runtime.Version()
	v = strings.TrimPrefix(v, "go")
	parts := strings.Split(v, ".")
	if len(parts) >= 2 {
		second := parts[1]
		for i := 0; i < len(second); i++ {
			if second[i] < '0' || second[i] > '9' {
				second = second[:i]
				break
			}
		}
		return parts[0] + "." + second
	}
	return v
}

func writeGoSemanticFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func goTestTool(t *testing.T) (string, string) {
	t.Helper()
	exe, err := exec.LookPath("go")
	if err != nil {
		t.Skip("本机无 go 可执行文件，跳过 Go 语义加载测试")
	}
	out, err := exec.Command(exe, "version").Output()
	ver := ""
	if err == nil {
		ver = strings.TrimSpace(string(out))
	}
	return exe, ver
}

func TestGoSemanticFactsReceiverAndUnknownEdges(t *testing.T) {
	goExe, goVer := goTestTool(t)
	cur := "go " + runtimeGoSeries()
	root := writeGoSemanticFixture(t, map[string]string{
		"go.mod": "module example.com/app\n\n" + cur + "\n",
		"app.go": `package app

import "net/http"

type Reader struct{}
type Client struct{}

func (Reader) Expect() {}
func (Client) Expect() {}
func (r Reader) UseReader() { r.Expect() }
func (c Client) UseClient() { c.Expect() }

type Notifier interface{ Notify() }
type impl struct{}

func (impl) Notify() {}
func Dispatch(n Notifier) { n.Notify() }

func FnValue() {
	f := func() {}
	f()
}

var _ = http.MethodGet
`,
	})
	files, err := config.MatchFiles(root, []string{"**/*.go"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	diags, failures, f := analyzeGoAt(context.Background(), root, files, nil, goToolIdentity{
		Path: goExe, Version: goVer, Digest: "builtin:go-test", Source: "test",
	}, Options{})
	if len(failures) > 0 {
		t.Fatalf("Go 语义加载失败: %+v", failures)
	}
	if len(diags) != 0 {
		t.Fatalf("无规则时不应有诊断: %+v", diags)
	}
	if f == nil {
		t.Fatal("应产出事实记录")
	}
	if issues := f.Validate(); len(issues) > 0 {
		t.Fatalf("事实协议校验失败: %v", issues)
	}
	if f.Coverage.DiscoveredFiles != 1 || f.Coverage.AnalyzedFiles != 1 || f.Coverage.UnknownFiles != 0 {
		t.Fatalf("覆盖统计异常: %+v", f.Coverage)
	}
	if f.Capabilities.ResolvedCalls != "complete" || f.Capabilities.TypeInformation != "complete" || f.Capabilities.Syntax != "complete" {
		t.Fatalf("能力状态异常: %+v", f.Capabilities)
	}
	if f.Capabilities.CallGraph != "partial" {
		t.Fatalf("Go 调用图应为部分能力: %+v", f.Capabilities)
	}
	if f.Context.GOOS == "" || f.Context.GOARCH == "" || f.Context.ModulePath == "" || f.Context.ConfigDigest == "" {
		t.Fatalf("上下文字段缺失: %+v", f.Context)
	}
	// 同名方法按接收者类型区分。
	expectIDs := map[string]bool{}
	for _, c := range f.Calls {
		if c.CalleeName == "Expect" && c.Target.Status == "resolved" {
			expectIDs[c.Target.SymbolID] = true
			if !strings.Contains(c.Target.SymbolID, "Reader") && !strings.Contains(c.Target.SymbolID, "Client") {
				t.Fatalf("接收者类型未进入符号标识: %+v", c)
			}
		}
	}
	if len(expectIDs) != 2 {
		t.Fatalf("同名方法未按接收者类型区分: %+v ids=%v", f.Calls, expectIDs)
	}
	// 接口分派与函数值调用必须进入 unknownEdges。
	foundNotify, foundFunc := false, false
	for _, u := range f.UnknownEdges {
		if u.Kind != "dynamic_dispatch" {
			continue
		}
		if strings.Contains(u.Detail, "Notify") {
			foundNotify = true
		}
		if strings.Contains(u.Detail, "函数值") || strings.Contains(u.Detail, "f:") {
			foundFunc = true
		}
	}
	if !foundNotify {
		t.Fatalf("接口动态分派应记录 unknownEdges: %+v", f.UnknownEdges)
	}
	if !foundFunc {
		t.Fatalf("函数值调用应记录 unknownEdges: %+v", f.UnknownEdges)
	}
	_, dynamic, _ := goCallFactsSummary(f)
	if dynamic == 0 {
		t.Fatalf("动态/未知调用统计应大于 0: %+v", f.Calls)
	}
}

func TestGoSemanticBuildTagCoverageGap(t *testing.T) {
	goExe, goVer := goTestTool(t)
	root := writeGoSemanticFixture(t, map[string]string{
		"go.mod":      "module example.com/app\n\n" + "go " + runtimeGoSeries() + "\n",
		"app.go":      "package app\n\nfunc A() {}\n",
		"excluded.go": "//go:build yofut_never_enabled\n\npackage app\n\nfunc B() {}\n",
	})
	files, err := config.MatchFiles(root, []string{"**/*.go"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, failures, f := analyzeGoAt(context.Background(), root, files, nil, goToolIdentity{
		Path: goExe, Version: goVer, Digest: "builtin:go-test", Source: "test",
	}, Options{})
	if f == nil {
		t.Fatalf("应产出事实: %+v", failures)
	}
	if f.Coverage.UnknownFiles != 1 || len(f.Coverage.UnknownReasons) == 0 {
		t.Fatalf("被构建标签排除的文件应计入 unknown: %+v", f.Coverage)
	}
	if f.Capabilities.TypeInformation == "complete" || f.Capabilities.ResolvedCalls == "complete" {
		t.Fatalf("存在未知文件时语义能力不得声称 complete: %+v", f.Capabilities)
	}
	found := false
	for _, u := range f.UnknownEdges {
		if u.Kind == "tool_limit" && strings.Contains(u.Site.Path, "excluded.go") {
			found = true
		}
	}
	if !found {
		t.Fatalf("未分析文件应记录未知边: %+v", f.UnknownEdges)
	}
}

func TestGoToolchainRequirementAndVersionMismatch(t *testing.T) {
	root := writeGoSemanticFixture(t, map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.26\n\ntoolchain go1.27.1\n",
	})
	required, detail := goToolchainRequirement(root)
	if required == "" || !strings.Contains(detail, "toolchain") {
		t.Fatalf("应解析 toolchain 要求: %q %q", required, detail)
	}
	mismatch, msg := checkGoToolchain(root, "go version go1.26.10 windows/amd64")
	if !mismatch || !strings.Contains(msg, "1.27.1") {
		t.Fatalf("项目要求高于工具链时应判为不匹配: %v %q", mismatch, msg)
	}
	mismatch, _ = checkGoToolchain(root, "go version go1.27.1 windows/amd64")
	if mismatch {
		t.Fatalf("满足要求时不应判为不匹配")
	}
	// go.work + 子模块：取最高要求。
	ws := writeGoSemanticFixture(t, map[string]string{
		"go.work":  "go 1.25\n\nuse (\n\t./a\n\t./b\n)\n",
		"a/go.mod": "module example.com/a\n\ngo 1.26\n",
		"b/go.mod": "module example.com/b\n\ngo 1.27\n",
	})
	req, _ := goToolchainRequirement(ws)
	if !strings.Contains(req, "1.27") {
		t.Fatalf("go.work 多模块应取最高要求: %q mods=%v", req, collectGoModPaths(ws))
	}
}

func TestGoLoadEnvWorkspaceAndTags(t *testing.T) {
	root := writeGoSemanticFixture(t, map[string]string{
		"go.work": "go 1.26\n\nuse ./a\n",
	})
	t.Setenv("GOFLAGS", "-tags=integration,prod")
	env := goLoadEnv(Options{}, root, "")
	if v := envValue(env, "GOWORK"); !strings.HasSuffix(filepath.ToSlash(v), "/go.work") && !strings.HasSuffix(v, `\go.work`) {
		t.Fatalf("存在 go.work 时应显式启用项目工作区: %q", v)
	}
	if v := envValue(env, "GOFLAGS"); !strings.Contains(v, "-tags=integration,prod") || !strings.Contains(v, "-mod=readonly") {
		t.Fatalf("GOFLAGS 应保留构建标签: %q", v)
	}
	if v := envValue(env, "GOPROXY"); v != "off" {
		t.Fatalf("应保持离线: %q", v)
	}
}

func TestGoCallGraphEdgesAndDeterminism(t *testing.T) {
	goExe, goVer := goTestTool(t)
	root := writeGoSemanticFixture(t, map[string]string{
		"go.mod": "module example.com/app\n\ngo " + runtimeGoSeries() + "\n",
		"app.go": `package app

type Reader struct{}
func (Reader) Expect() {}
func (r Reader) UseReader() { r.Expect() }
type Notifier interface{ Notify() }
type impl struct{}
func (impl) Notify() {}
func Dispatch(n Notifier) { n.Notify() }
`,
	})
	files, err := config.MatchFiles(root, []string{"**/*.go"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tool := goToolIdentity{Path: goExe, Version: goVer, Digest: "builtin:go-test", Source: "test"}
	_, _, f1 := analyzeGoAt(context.Background(), root, files, nil, tool, Options{})
	_, _, f2 := analyzeGoAt(context.Background(), root, files, nil, tool, Options{})
	if f1 == nil || f2 == nil {
		t.Fatal("两次加载都应产出事实")
	}
	if f1.Digest() != f2.Digest() {
		t.Fatalf("同一目标快照事实摘要应稳定: %s vs %s", f1.Digest(), f2.Digest())
	}
	foundResolved, foundDynamic := false, false
	for _, e := range f1.CallGraph {
		if strings.Contains(e.From, "UseReader") && strings.Contains(e.To, "Reader.Expect") && e.Status == "resolved" {
			foundResolved = true
		}
		if strings.Contains(e.From, "Dispatch") && e.Status == "dynamic" && e.To == "<dynamic>" {
			foundDynamic = true
		}
	}
	if !foundResolved {
		t.Fatalf("应产出本地函数到接收者方法的调用边: %+v", f1.CallGraph)
	}
	if !foundDynamic {
		t.Fatalf("动态分派应保留 dynamic 调用边: %+v", f1.CallGraph)
	}
	// 修改源文件后摘要必须变化，禁止复用旧快照结果。
	if err := os.WriteFile(filepath.Join(root, "app.go"), []byte("package app\n\nfunc Changed() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, f3 := analyzeGoAt(context.Background(), root, files, nil, tool, Options{})
	if f3 == nil || f3.Digest() == f1.Digest() {
		t.Fatalf("源码变化后事实摘要必须变化（不得跨快照缓存）")
	}
}

// 目录内全部文件被构建标签排除时应记为覆盖缺口，而不是包加载故障。
func TestGoBuildConstraintsExcludedDirIsCoverageGap(t *testing.T) {
	goExe, goVer := goTestTool(t)
	root := writeGoSemanticFixture(t, map[string]string{
		"go.mod":               "module example.com/app\n\ngo " + runtimeGoSeries() + "\n",
		"app.go":               "package app\n\nfunc A() {}\n",
		"cmd/tagsonly/main.go": "//go:build yofut_never_enabled\n\npackage main\n\nfunc main() {}\n",
	})
	files, err := config.MatchFiles(root, []string{"**/*.go"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, failures, f := analyzeGoAt(context.Background(), root, files, nil, goToolIdentity{
		Path: goExe, Version: goVer, Digest: "builtin:go-test", Source: "test",
	}, Options{})
	if len(failures) != 0 {
		t.Fatalf("构建标签排除目录不应产生包加载故障: %+v", failures)
	}
	if f == nil || f.Coverage.UnknownFiles != 1 {
		t.Fatalf("应记录未分析文件覆盖缺口: %+v", f)
	}
}
