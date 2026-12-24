// 本文件实现 M6.1 专项验收 X01–X23（本地工具发现、执行证据、facts-v1、报告与嵌入式工具链）。
package tests

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// m61Report 扩展 m6Report 以读取 M6.1 新增字段。
type m61Report struct {
	Schema          int    `json:"schema"`
	Mode            string `json:"mode"`
	AnalysisMode    string `json:"analysisMode"`
	ExitCode        int    `json:"exitCode"`
	ReleaseEligible bool   `json:"releaseEligible"`
	Notice          string `json:"notice"`
	Coverage        []struct {
		ID         string `json:"id"`
		State      string `json:"state"`
		Files      int    `json:"files"`
		Project    string `json:"project"`
		Target     string `json:"target"`
		Reason     string `json:"reason"`
		ReasonCode string `json:"reasonCode"`
		Category   string `json:"category"`
	} `json:"coverage"`
	Diagnostics []struct {
		ID       string `json:"id"`
		Severity string `json:"severity"`
		Path     string `json:"path"`
		Line     int    `json:"line"`
		Column   int    `json:"column"`
		Symbol   string `json:"symbol"`
		Project  string `json:"project"`
		Target   string `json:"target"`
		Message  string `json:"message"`
		Verdict  string `json:"verdict"`
	} `json:"diagnostics"`
	Summary struct {
		Forbid          int `json:"forbid"`
		Error           int `json:"error"`
		Warn            int `json:"warn"`
		Failures        int `json:"failures"`
		Violations      int `json:"violations"`
		Planned         int `json:"planned"`
		Partial         int `json:"partial"`
		NotRun          int `json:"notRun"`
		ExecutionFailed int `json:"executionFailed"`
	} `json:"summary"`
	Failures []struct {
		Kind       string `json:"kind"`
		Rule       string `json:"rule"`
		Path       string `json:"path"`
		Message    string `json:"message"`
		Project    string `json:"project"`
		Target     string `json:"target"`
		ReasonCode string `json:"reasonCode"`
	} `json:"failures"`
	Resolution   []m61Resolution `json:"resolution"`
	Capabilities []struct {
		Target    string `json:"target"`
		Tool      string `json:"tool"`
		Name      string `json:"name"`
		Installed bool   `json:"installed"`
		Available bool   `json:"available"`
		Optional  bool   `json:"optional"`
		Version   string `json:"version"`
		Digest    string `json:"digest"`
		Source    string `json:"source"`
		Reason    string `json:"reason"`
	} `json:"capabilities"`
	Evidence []struct {
		Target string `json:"target"`
		Rule   string `json:"rule"`
		Engine string `json:"engine"`
		Kind   string `json:"kind"`
		Level  string `json:"level"`
		Source string `json:"source"`
		Path   string `json:"path"`
		Native bool   `json:"native"`
	} `json:"evidence"`
	Executions []struct {
		Project          string `json:"project"`
		Target           string `json:"target"`
		Tool             string `json:"tool"`
		Operation        string `json:"operation"`
		RequestedMode    string `json:"requestedMode"`
		ActualMode       string `json:"actualMode"`
		ToolVersion      string `json:"toolVersion"`
		ToolDigest       string `json:"toolDigest"`
		Runtime          string `json:"runtime"`
		RuntimeDigest    string `json:"runtimeDigest"`
		Entry            string `json:"entry"`
		Source           string `json:"source"`
		ToolchainTarget  string `json:"toolchainTarget"`
		Files            int    `json:"files"`
		StartedAt        string `json:"startedAt"`
		FinishedAt       string `json:"finishedAt"`
		DurationMs       int64  `json:"durationMs"`
		ExitCode         int    `json:"exitCode"`
		ParseStatus      string `json:"parseStatus"`
		ValidDiagnostics int    `json:"validDiagnostics"`
		FailureCode      string `json:"failureCode"`
	} `json:"executions"`
	Degraded []struct {
		Target string `json:"target"`
		Tool   string `json:"tool"`
		Reason string `json:"reason"`
	} `json:"degraded"`
	Observations []struct {
		Project      string `json:"project"`
		Target       string `json:"target"`
		Ecosystem    string `json:"ecosystem"`
		Environment  string `json:"environment"`
		MCU          string `json:"mcu"`
		Architecture string `json:"architecture"`
		Toolchain    string `json:"toolchain"`
		Compiler     string `json:"compiler"`
		Channel      string `json:"channel"`
		RustTarget   string `json:"rustTarget"`
		Provider     string `json:"provider"`
		Kind         string `json:"kind"`
		Approved     bool   `json:"approved"`
	} `json:"observations"`
	Warnings []struct {
		Project string `json:"project"`
		Target  string `json:"target"`
		Engine  string `json:"engine"`
		Tool    string `json:"tool"`
		Title   string `json:"title"`
		Detail  string `json:"detail"`
		Impact  string `json:"impact"`
		Count   int    `json:"count"`
	} `json:"warnings"`
	Targets []struct {
		Name      string `json:"name"`
		Project   string `json:"project"`
		Root      string `json:"root"`
		Kind      string `json:"kind"`
		Files     int    `json:"files"`
		Ambiguous bool   `json:"ambiguous"`
	} `json:"targets"`
}

func parseM61(t *testing.T, stdout string) m61Report {
	t.Helper()
	var rep m61Report
	dec := json.NewDecoder(strings.NewReader(stdout))
	if err := dec.Decode(&rep); err != nil {
		t.Fatalf("M6.1 JSON 解析失败: %v\n%s", err, stdout)
	}
	return rep
}

// fakeGoSource 生成可运行的伪 Go 工具源码：version 输出固定版本，其它子命令退出 1。
func fakeGoSource(version string, marker string) string {
	osArch := runtime.GOOS + "/" + runtime.GOARCH
	markerCode := ""
	if marker != "" {
		markerCode = fmt.Sprintf(`_ = os.WriteFile(%q, []byte("run"), 0644);`, marker)
	}
	return fmt.Sprintf(`package main
import ("fmt";"os")
func main(){
  %s
  for _, a := range os.Args[1:] {
    if a == "version" { fmt.Println("go version go%s %s"); os.Exit(0) }
  }
  fmt.Fprintln(os.Stderr, "fake go only supports version")
  os.Exit(1)
}`, markerCode, version, osArch)
}

// cacheGoTool 在 Go 工具链缓存中放置指定版本的伪 go 可执行文件并返回其路径。
func cacheGoTool(t *testing.T, cacheRoot, version string, marker string) string {
	t.Helper()
	bin := buildFakeTool(t, "go", fakeGoSource(version, marker))
	dirName := fmt.Sprintf("toolchain@v0.0.1-go%s.%s-%s", version, runtime.GOOS, runtime.GOARCH)
	binDir := filepath.Join(cacheRoot, "golang.org", dirName, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	name := "go"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	dst := filepath.Join(binDir, name)
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		t.Fatal(err)
	}
	return dst
}

func approveTool(t *testing.T, dir, name, toolPath string) {
	t.Helper()
	res := runYofut(t, dir, nil, "trust", "approve-tool", name, toolPath, "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("trust approve-tool %s 失败: exit=%d stdout=%s stderr=%s", name, res.Exit, res.Stdout, res.Stderr)
	}
}

func runYofutEnv(t *testing.T, dir string, env []string, args ...string) runResult {
	t.Helper()
	return runYofut(t, dir, env, args...)
}

// goCheckEnv 构造仅含指定 PATH 与 GOMODCACHE 的环境，默认清理可能干扰的 Go 变量。
func goCheckEnv(pathDir, gomodcache string) []string {
	env := envWithoutPath(pathDir)
	env = removeEnvVar(env, "GOMODCACHE")
	env = removeEnvVar(env, "GOPATH")
	if gomodcache != "" {
		env = setEnv(env, "GOMODCACHE", gomodcache)
	}
	return env
}

func removeEnvVar(env []string, key string) []string {
	var out []string
	for _, item := range env {
		name := item
		if idx := strings.Index(item, "="); idx >= 0 {
			name = item[:idx]
		}
		if strings.EqualFold(name, key) {
			continue
		}
		out = append(out, item)
	}
	return out
}

// setupGoVersionProject 创建项目下限 1.26.9 的 schema1 Go 项目。
func setupGoVersionProject(t *testing.T, minVersion string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/demo\n\ngo "+minVersion+"\n")
	writeFile(t, dir, "service.go", "package p\nfunc F() error { return nil }\n")
	writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"starter-go\"]\n\n[project]\nname = \"demo\"\ninclude = [\"**/*.go\"]\nexclude = []\n")
	return dir
}

// TestX01GoCacheSelectionApproval 验证 PATH 旧版本、项目下限、缓存枚举、批准后同系列最高补丁选择。
func TestX01GoCacheSelectionApproval(t *testing.T) {
	dir := setupGoVersionProject(t, "1.26.9")
	cache := t.TempDir()
	pathDir := t.TempDir()
	oldGo := buildFakeTool(t, "go", fakeGoSource("1.22.2", ""))
	copyFile(t, oldGo, filepath.Join(pathDir, filepath.Base(oldGo)))
	for _, v := range []string{"1.26.8", "1.26.9", "1.26.11", "1.27.4"} {
		bin := cacheGoTool(t, cache, v, "")
		approveTool(t, dir, "go", bin)
	}
	env := goCheckEnv(pathDir, cache)
	res := runYofutEnv(t, dir, env, "check", "--mode", "auto", "--format", "json", "--root", dir)
	rep := parseM61(t, res.Stdout)
	goRes := findResolution61(rep, "go")
	if goRes.Selected != "1.26.11" {
		t.Fatalf("应选择同系列最高补丁 1.26.11，实际 %+v", goRes)
	}
	if goRes.Source != "go-toolchain-cache" {
		t.Fatalf("应优先已批准缓存而非 PATH: %+v", goRes)
	}
	if !strings.Contains(strings.Join(goRes.Rejections, "；"), "跨系列") {
		t.Fatalf("1.27.4 应作为跨系列候选拒绝: %+v", goRes.Rejections)
	}
	// 精确锁定版本：schema 2 toolchain.go 精确策略优先。
	writeFile(t, dir, ".yofut.toml", `schema = 2
[workspace]
name = "demo"
extends = ["starter-go"]

[[projects]]
name = "demo"
root = "."
kind = "go-module"
extends = ["starter-go"]
include = ["**/*.go"]
exclude = []

[projects.toolchain]
go = "1.27.4"
`)
	res = runYofutEnv(t, dir, env, "check", "--mode", "auto", "--format", "json", "--root", dir)
	rep = parseM61(t, res.Stdout)
	if got := findResolution61(rep, "go"); got.Selected != "1.27.4" {
		t.Fatalf("精确策略 1.27.4 应选择 1.27.4: %+v", got)
	}
	// 同系列策略：no cross series.
	writeFile(t, dir, ".yofut.toml", strings.Replace(mustRead(t, filepath.Join(dir, ".yofut.toml")), `go = "1.27.4"`, `go = "1.26.x"`, 1))
	res = runYofutEnv(t, dir, env, "check", "--mode", "auto", "--format", "json", "--root", dir)
	rep = parseM61(t, res.Stdout)
	if got := findResolution61(rep, "go"); got.Selected != "1.26.11" {
		t.Fatalf("1.26.x 策略不得跨系列选择 1.27.4: %+v", got)
	}
	// 精确缺失：不得静默回退到 PATH 或其它缓存版本。
	writeFile(t, dir, ".yofut.toml", strings.Replace(mustRead(t, filepath.Join(dir, ".yofut.toml")), `go = "1.26.x"`, `go = "1.26.10"`, 1))
	res = runYofutEnv(t, dir, env, "check", "--mode", "auto", "--format", "json", "--root", dir)
	rep = parseM61(t, res.Stdout)
	got := findResolution61(rep, "go")
	if got.Selected != "" || got.Status != "version_conflict" || !strings.Contains(got.Reason, "1.26.10") {
		t.Fatalf("精确版本缺失应拒绝且不回落: %+v", got)
	}
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		t.Fatal(err)
	}
}

type m61Resolution struct {
	Target         string   `json:"target"`
	Tool           string   `json:"tool"`
	Requirement    string   `json:"requirement"`
	Policy         string   `json:"policy"`
	Selected       string   `json:"selected"`
	Version        string   `json:"version"`
	Digest         string   `json:"digest"`
	Source         string   `json:"source"`
	Status         string   `json:"status"`
	Reason         string   `json:"reason"`
	Rejections     []string `json:"rejections"`
	Candidates     []string `json:"candidates"`
	BestCandidate  string   `json:"bestCandidate"`
	BestStatus     string   `json:"bestStatus"`
	NextStep       string   `json:"nextStep"`
	CandidateCount int      `json:"candidateCount"`
	EligibleCount  int      `json:"eligibleCount"`
	RejectedCount  int      `json:"rejectedCount"`
}

func findResolution61(rep m61Report, tool string) m61Resolution {
	for _, r := range rep.Resolution {
		if r.Tool == tool {
			return r
		}
	}
	return m61Resolution{}
}

// TestX02GoCacheBoundaries 验证自定义/默认缓存、架构、伪版本、未批准、链接越界、显式错误与无下载。
func TestX02GoCacheBoundaries(t *testing.T) {
	// 默认缓存 GOPATH/pkg/mod。
	dir := setupGoVersionProject(t, "1.26.9")
	gopath := t.TempDir()
	defaultCache := filepath.Join(gopath, "pkg", "mod")
	bin := cacheGoTool(t, defaultCache, "1.26.11", "")
	approveTool(t, dir, "go", bin)
	pathDir := t.TempDir()
	env := goCheckEnv(pathDir, "")
	env = removeEnvVar(env, "GOPATH")
	env = setEnv(env, "GOPATH", gopath)
	res := runYofutEnv(t, dir, env, "check", "--mode", "auto", "--format", "json", "--root", dir)
	rep := parseM61(t, res.Stdout)
	if got := findResolution61(rep, "go"); got.Selected != "1.26.11" || got.Source != "go-toolchain-cache" {
		t.Fatalf("默认缓存 GOPATH/pkg/mod 应被发现并选择: %+v", got)
	}

	// 自定义缓存：架构不匹配、预发布/伪版本、目录与真实版本不一致、未批准、链接越界。
	cache := t.TempDir()
	otherArch := "linux"
	otherArchNum := "arm64"
	if runtime.GOOS == "linux" && runtime.GOARCH == "arm64" {
		otherArch, otherArchNum = "windows", "amd64"
	}
	otherBins := buildFakeTool(t, "go", fakeGoSource("1.26.11", ""))
	otherDir := filepath.Join(cache, "golang.org", fmt.Sprintf("toolchain@v0.0.1-go1.26.11.%s-%s", otherArch, otherArchNum), "bin")
	if err := os.MkdirAll(otherDir, 0o755); err != nil {
		t.Fatal(err)
	}
	copyFile(t, otherBins, filepath.Join(otherDir, filepath.Base(otherBins)))

	preDir := filepath.Join(cache, "golang.org", fmt.Sprintf("toolchain@v0.0.1-go1.26.11rc1.%s-%s", runtime.GOOS, runtime.GOARCH), "bin")
	if err := os.MkdirAll(preDir, 0o755); err != nil {
		t.Fatal(err)
	}
	copyFile(t, otherBins, filepath.Join(preDir, filepath.Base(otherBins)))

	// 伪装目录：目录名 1.26.10，真实版本 1.26.11。
	mismatchDir := filepath.Join(cache, "golang.org", fmt.Sprintf("toolchain@v0.0.1-go1.26.10.%s-%s", runtime.GOOS, runtime.GOARCH), "bin")
	if err := os.MkdirAll(mismatchDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mismatchBin := buildFakeTool(t, "go", fakeGoSource("1.26.11", ""))
	mismatchPath := filepath.Join(mismatchDir, filepath.Base(mismatchBin))
	copyFile(t, mismatchBin, mismatchPath)
	approveTool(t, dir, "go", mismatchPath)

	// 未批准候选（如果被探测会写 marker）。
	marker := filepath.Join(t.TempDir(), "unapproved-probed")
	unapprovedDir := filepath.Join(cache, "golang.org", fmt.Sprintf("toolchain@v0.0.1-go1.26.9.%s-%s", runtime.GOOS, runtime.GOARCH), "bin")
	if err := os.MkdirAll(unapprovedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	unapprovedBin := buildFakeTool(t, "go", fakeGoSource("1.26.9", marker))
	copyFile(t, unapprovedBin, filepath.Join(unapprovedDir, filepath.Base(unapprovedBin)))

	// 链接越界候选。
	symlinkTested := false
	outside := t.TempDir()
	outsideBin := buildFakeTool(t, "go", fakeGoSource("1.26.8", ""))
	copyFile(t, outsideBin, filepath.Join(outside, filepath.Base(outsideBin)))
	linkDir := filepath.Join(cache, "golang.org", fmt.Sprintf("toolchain@v0.0.1-go1.26.12.%s-%s", runtime.GOOS, runtime.GOARCH), "bin")
	if err := os.MkdirAll(linkDir, 0o755); err == nil {
		linked := filepath.Join(linkDir, filepath.Base(outsideBin))
		if err := os.Symlink(filepath.Join(outside, filepath.Base(outsideBin)), linked); err == nil {
			symlinkTested = true
			approveTool(t, dir, "go", linked)
		}
	}

	before := snapshotTree(t, cache)
	env = goCheckEnv(t.TempDir(), cache)
	res = runYofutEnv(t, dir, env, "check", "--mode", "auto", "--format", "json", "--root", dir)
	rep = parseM61(t, res.Stdout)
	got := findResolution61(rep, "go")
	rejText := strings.Join(got.Rejections, "；")
	for _, want := range []string{"架构不匹配", "不合规", "不一致", "未授权"} {
		if !strings.Contains(rejText, want) {
			t.Fatalf("拒绝原因应包含 %q: %s", want, rejText)
		}
	}
	if symlinkTested && !strings.Contains(rejText, "链接越界") {
		t.Fatalf("链接越界候选应被拒绝: %s", rejText)
	}
	if got.Selected != "" && got.Selected == "1.26.11" {
		t.Fatalf("未批准/伪装候选不得被选择: %+v", got)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("未批准缓存候选不得被探测或执行")
	}
	after := snapshotTree(t, cache)
	if fmt.Sprint(before) != fmt.Sprint(after) {
		t.Fatal("检查过程不得下载或写入缓存")
	}
	// 显式错误：精确版本不可用且不静默回落。
	writeFile(t, dir, ".yofut.toml", `schema = 2
[workspace]
name = "demo"
extends = ["starter-go"]

[[projects]]
name = "demo"
root = "."
kind = "go-module"
extends = ["starter-go"]
include = ["**/*.go"]
exclude = []

[projects.toolchain]
go = "1.26.99"
`)
	res = runYofutEnv(t, dir, env, "check", "--mode", "auto", "--format", "json", "--root", dir)
	rep = parseM61(t, res.Stdout)
	got = findResolution61(rep, "go")
	if got.Selected != "" || !strings.Contains(got.Reason, "1.26.99") {
		t.Fatalf("显式精确错误不得静默换工具: %+v", got)
	}
}

// TestX03NestedProjectsGraph 验证 Go 根嵌套前端、两个 TS 子工程、pnpm、引用环与忽略目录。
func TestX03NestedProjectsGraph(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "go.mod", "module example.com/root\n\ngo 1.22\n")
	writeFile(t, root, "api.go", "package root\nimport \"fmt\"\nfunc Serve(){ fmt.Println(\"x\") }\n")
	writeFile(t, root, "web/package.json", `{"name":"web","devDependencies":{"typescript":"5.9.2"}}`)
	writeFile(t, root, "web/tsconfig.json", `{"compilerOptions":{"strict":true,"noImplicitReturns":true}}`)
	writeFile(t, root, "web/src/app.ts", "export const x: any = 1;\n")
	writeFile(t, root, "pnpm-workspace.yaml", "packages:\n  - packages/*\n")
	writeFile(t, root, "packages/a/package.json", `{"name":"a","devDependencies":{"typescript":"5.9.2"}}`)
	writeFile(t, root, "packages/a/tsconfig.json", `{"compilerOptions":{"strict":true},"references":[{"path":"../b"}]}`)
	writeFile(t, root, "packages/a/src/a.ts", "export const a: any = 1;\n")
	writeFile(t, root, "packages/b/package.json", `{"name":"b","devDependencies":{"typescript":"5.9.2"}}`)
	writeFile(t, root, "packages/b/tsconfig.json", `{"compilerOptions":{"strict":true},"references":[{"path":"../a"}]}`)
	writeFile(t, root, "packages/b/src/b.ts", "export const b: any = 2;\n")
	// 忽略目录中的虚假清单不得成为目标。
	writeFile(t, root, "node_modules/evil/package.json", `{"name":"evil"}`)
	writeFile(t, root, "dist/package.json", `{"name":"dist"}`)

	res := runYofut(t, root, nil, "discover", "--format", "json", "--root", root)
	if res.Exit != 0 {
		t.Fatalf("discover 失败: %d %s", res.Exit, res.Stdout)
	}
	var disc struct {
		Targets []struct {
			Name      string `json:"name"`
			Root      string `json:"root"`
			Kind      string `json:"kind"`
			Ambiguous bool   `json:"ambiguous"`
		} `json:"targets"`
		Conflicts []struct {
			Path string `json:"path"`
		} `json:"conflicts"`
		Graph []struct {
			Root      string   `json:"root"`
			Ecosystem string   `json:"ecosystem"`
			Edges     []string `json:"edges"`
		} `json:"graph"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &disc); err != nil {
		t.Fatal(err)
	}
	roots := map[string]string{}
	names := map[string]bool{}
	for _, tg := range disc.Targets {
		roots[tg.Root] = tg.Kind
		if names[tg.Name] {
			t.Fatalf("目标名重复: %s", tg.Name)
		}
		names[tg.Name] = true
		if tg.Ambiguous {
			t.Fatalf("嵌套目标按最近配置独立归属，不应标记歧义: %+v", tg)
		}
	}
	if roots["."] != "go-module" || roots["web"] != "typescript" && roots["web"] != "node" {
		t.Fatalf("根 Go 与嵌套前端应独立发现: %+v", roots)
	}
	if roots["packages/a"] == "" || roots["packages/b"] == "" {
		t.Fatalf("两个 TS 子工程应各自成为目标: %+v", roots)
	}
	if _, exists := roots["node_modules/evil"]; exists {
		t.Fatal("忽略目录不得形成目标")
	}
	if len(disc.Conflicts) != 0 {
		t.Fatalf("嵌套独立归属不应产生冲突: %+v", disc.Conflicts)
	}
	hasEdge := false
	for _, g := range disc.Graph {
		if g.Root == "packages/a" {
			for _, e := range g.Edges {
				if e == "packages/b" {
					hasEdge = true
				}
			}
		}
	}
	if !hasEdge {
		t.Fatalf("工程图应解析 tsconfig 引用环边: %+v", disc.Graph)
	}
	// 基础检查：同诊断不重复，目标独立。
	res = runYofut(t, root, envWithoutPath(t.TempDir()), "check", "--mode", "basic", "--format", "json", "--root", root)
	rep := parseM61(t, res.Stdout)
	seen := map[string]int{}
	for _, d := range rep.Diagnostics {
		key := d.ID + "|" + d.Project + "|" + d.Target + "|" + d.Path + "|" + fmt.Sprint(d.Line, "|", d.Column, "|", d.Symbol)
		seen[key]++
		if seen[key] > 1 {
			t.Fatalf("同一诊断被重复报告: %s", key)
		}
	}
	gotGo, gotWeb, gotA, gotB := false, false, false, false
	for _, d := range rep.Diagnostics {
		if d.ID == "YF-GO-009" && d.Path == "api.go" {
			gotGo = true
		}
		if d.ID == "YF-TS-002" && d.Path == "src/app.ts" && d.Target == "web" {
			gotWeb = true
		}
		if d.ID == "YF-TS-002" && d.Path == "src/a.ts" && d.Target == "a" {
			gotA = true
		}
		if d.ID == "YF-TS-002" && d.Path == "src/b.ts" && d.Target == "b" {
			gotB = true
		}
	}
	if !gotGo || !gotWeb || !gotA || !gotB {
		t.Fatalf("各目标诊断应独立且完整: go=%t web=%t a=%t b=%t %+v", gotGo, gotWeb, gotA, gotB, rep.Diagnostics)
	}
}

// writeFakeLocalTS 创建本地 node_modules/typescript 包与伪 tsc 入口。
func writeFakeLocalTS(t *testing.T, root, version, format string, marker string) string {
	t.Helper()
	pkgDir := filepath.Join(root, "node_modules", "typescript")
	writeFile(t, pkgDir, "package.json", fmt.Sprintf(`{"name":"typescript","version":%q,"bin":{"tsc":"./bin/tsc"}}`, version))
	script := fmt.Sprintf(`const fs = require('fs');
const marker = %q;
if (marker) { try { fs.writeFileSync(marker, 'ran'); } catch (e) {} }
if (process.argv.includes('--version')) { console.log('Version %s'); process.exit(0); }
if (fs.existsSync('bad.ts')) {
  console.log(%q);
  process.exit(1);
}
process.exit(0);
`, marker, version, format)
	writeFile(t, pkgDir, "bin/tsc", script)
	// 恶意包装器：绝不应被执行。
	wrapperMarker := marker + ".wrapper"
	if runtime.GOOS == "windows" {
		writeFile(t, pkgDir, ".bin/tsc.cmd", "@echo off\r\necho ran > \""+wrapperMarker+"\"\r\n")
	}
	writeFile(t, pkgDir, ".bin/tsc", "#!/bin/sh\necho ran > \""+wrapperMarker+"\"\n")
	return filepath.Join(pkgDir, "bin", "tsc")
}

// TestX04LocalTypeScriptDiscovery 验证本地 TS 5/6/7 入口、版本、批准摘要与恶意包装器隔离。
func TestX04LocalTypeScriptDiscovery(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("本机无 node 运行时，记录为环境阻塞")
	}
	nodeDir := filepath.Dir(node)
	oldTSDir := t.TempDir()
	oldTSBin := buildFakeTool(t, "tsc", `package main
import "fmt"
func main(){ fmt.Println("Version 5.9.2") }
`)
	copyFile(t, oldTSBin, filepath.Join(oldTSDir, filepath.Base(oldTSBin)))

	type tsCase struct {
		version string
		format  string
	}
	cases := []tsCase{
		{"5.8.3", "bad.ts(1,1): error TS2322: Type 'string' is not assignable to type 'number'."},
		{"6.0.1", "bad.ts(1,1): error TS2322: Type 'string' is not assignable to type 'number'."},
		{"7.0.2", "bad.ts:1:1 - error TS2322: Type 'string' is not assignable to type 'number'."},
	}
	for _, c := range cases {
		t.Run("TS"+c.version, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, "tsconfig.json", `{"compilerOptions":{"strict":true,"noImplicitReturns":true}}`)
			writeFile(t, dir, "bad.ts", "export const n: number = 'x';\n")
			writeFile(t, dir, "package.json", fmt.Sprintf(`{"name":"app","devDependencies":{"typescript":%q}}`, c.version))
			writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"typescript\"]\n\n[project]\nname = \"ts\"\ninclude = [\"**/*.ts\"]\nexclude = []\n")
			marker := filepath.Join(t.TempDir(), "local-ts-ran")
			entry := writeFakeLocalTS(t, dir, c.version, c.format, marker)
			env := envWithoutPath(nodeDir + string(os.PathListSeparator) + oldTSDir)
			// 未批准：只报告候选，不执行本地入口或恶意包装器。
			res := runYofutEnv(t, dir, env, "check", "--mode", "native", "--format", "json", "--root", dir)
			rep := parseM61(t, res.Stdout)
			tsRes := findResolution61(rep, "typescript")
			if res.Exit != 2 || tsRes.Status != "unapproved_candidate" {
				t.Fatalf("未批准本地 TS 应只报告候选并失败: exit=%d res=%+v", res.Exit, tsRes)
			}
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("未批准本地 TS 入口不得被执行")
			}
			if _, err := os.Stat(marker + ".wrapper"); err == nil {
				t.Fatal("恶意 .bin 包装器不得被执行")
			}
			// 批准真实入口与摘要后执行。
			approveTool(t, dir, "typescript", entry)
			res = runYofutEnv(t, dir, env, "check", "--mode", "native", "--format", "json", "--root", dir)
			rep = parseM61(t, res.Stdout)
			tsRes = findResolution61(rep, "typescript")
			if res.Exit != 1 {
				t.Fatalf("批准后应执行并报告类型诊断(exit=1): exit=%d stdout=%s", res.Exit, res.Stdout)
			}
			if tsRes.Selected != c.version || !strings.Contains(tsRes.Source, "local") {
				t.Fatalf("应选择本地 TS %s: %+v", c.version, tsRes)
			}
			foundDiag := false
			for _, d := range rep.Diagnostics {
				if d.ID == "YF-TS-001" && d.Path == "bad.ts" && d.Line == 1 && d.Column == 1 {
					foundDiag = true
				}
			}
			if !foundDiag {
				t.Fatalf("应映射 TS 真实诊断位置: %+v", rep.Diagnostics)
			}
			foundExec := false
			for _, ex := range rep.Executions {
				if ex.Tool == "typescript" && ex.Operation == "typecheck" && ex.ActualMode == "native" {
					realEntry, _ := filepath.EvalSymlinks(entry)
					if ex.Entry != realEntry || ex.Runtime == "" {
						t.Fatalf("执行证据应记录真实入口与运行时: %+v", ex)
					}
					if !strings.Contains(ex.ToolVersion, c.version) || ex.ExitCode != 1 || ex.ValidDiagnostics == 0 {
						t.Fatalf("执行证据版本/退出/有效诊断不符: %+v", ex)
					}
					foundExec = true
				}
			}
			if !foundExec {
				t.Fatalf("缺少 TS 执行证据: %+v", rep.Executions)
			}
			if _, err := os.Stat(marker + ".wrapper"); err == nil {
				t.Fatal("恶意包装器不得被执行")
			}
			// 修改入口摘要后必须重新审批。
			_ = os.Remove(marker)
			data := mustRead(t, entry)
			writeFile(t, dir, "node_modules/typescript/bin/tsc", data+"\n// changed\n")
			res = runYofutEnv(t, dir, env, "check", "--mode", "native", "--format", "json", "--root", dir)
			rep = parseM61(t, res.Stdout)
			if res.Exit != 2 {
				t.Fatalf("工具摘要变更后应拒绝执行并失败: exit=%d", res.Exit)
			}
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("摘要变更后未重新审批不得执行本地入口")
			}
		})
	}
}
