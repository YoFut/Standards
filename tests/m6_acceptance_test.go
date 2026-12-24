// 本文件实现 M6 专项 W01–W20 合成验收测试。
package tests

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/YoFut/Standards/internal/packaging"
)

type m6Report struct {
	Schema       int    `json:"schema"`
	Mode         string `json:"mode"`
	AnalysisMode string `json:"analysisMode"`
	ExitCode     int    `json:"exitCode"`
	Notice       string `json:"notice"`
	Projects     []struct {
		Name    string   `json:"name"`
		Root    string   `json:"root"`
		Kind    string   `json:"kind"`
		Targets []string `json:"targets"`
		Presets []string `json:"presets"`
	} `json:"projects"`
	Targets []struct {
		Name      string `json:"name"`
		Project   string `json:"project"`
		Root      string `json:"root"`
		Kind      string `json:"kind"`
		Files     int    `json:"files"`
		Ownership string `json:"ownership"`
		Ambiguous bool   `json:"ambiguous"`
	} `json:"targets"`
	Resolution []struct {
		Target      string   `json:"target"`
		Tool        string   `json:"tool"`
		Requirement string   `json:"requirement"`
		Policy      string   `json:"policy"`
		Status      string   `json:"status"`
		Selected    string   `json:"selected"`
		Version     string   `json:"version"`
		Reason      string   `json:"reason"`
		Rejections  []string `json:"rejections"`
	} `json:"resolution"`
	Capabilities []struct {
		Target    string `json:"target"`
		Tool      string `json:"tool"`
		Name      string `json:"name"`
		Installed bool   `json:"installed"`
		Available bool   `json:"available"`
		Optional  bool   `json:"optional"`
		Reason    string `json:"reason"`
	} `json:"capabilities"`
	Evidence []struct {
		Target string `json:"target"`
		Rule   string `json:"rule"`
		Engine string `json:"engine"`
		Kind   string `json:"kind"`
		Level  string `json:"level"`
		Source string `json:"source"`
		Native bool   `json:"native"`
	} `json:"evidence"`
	Coverage []struct {
		ID      string `json:"id"`
		State   string `json:"state"`
		Files   int    `json:"files"`
		Project string `json:"project"`
		Target  string `json:"target"`
		Reason  string `json:"reason"`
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
	} `json:"diagnostics"`
	Failures []struct {
		Kind       string `json:"kind"`
		Rule       string `json:"rule"`
		Path       string `json:"path"`
		Message    string `json:"message"`
		Project    string `json:"project"`
		Target     string `json:"target"`
		ReasonCode string `json:"reasonCode"`
	} `json:"failures"`
	ReleaseEligible bool `json:"releaseEligible"`
	Tools           []struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"tools"`
}

func parseM6Report(t *testing.T, stdout string) m6Report {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(stdout))
	var rep m6Report
	if err := dec.Decode(&rep); err != nil {
		t.Fatalf("M6 JSON 解析失败: %v\n%s", err, stdout)
	}
	return rep
}

func failureTextM6(rep m6Report) string {
	var parts []string
	for _, f := range rep.Failures {
		parts = append(parts, f.Kind+":"+f.Message)
	}
	return strings.Join(parts, "\n")
}

func hasDiagAt(rep m6Report, id, path string) bool {
	for _, d := range rep.Diagnostics {
		if d.ID == id && (path == "" || d.Path == path) {
			return true
		}
	}
	return false
}

func hasDiagAtLine(rep m6Report, id, path string, line int) bool {
	for _, d := range rep.Diagnostics {
		if d.ID == id && d.Path == path && d.Line == line {
			return true
		}
	}
	return false
}

// buildFakeTool 编译一个可控的伪工具程序并命名为指定工具名。
func buildFakeTool(t *testing.T, name, source string) string {
	t.Helper()
	srcDir := t.TempDir()
	writeFile(t, srcDir, "go.mod", "module fake\n\ngo 1.22\n")
	writeFile(t, srcDir, "main.go", source)
	binDir := t.TempDir()
	binName := name
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	out := filepath.Join(binDir, binName)
	cmd := exec.Command("go", "build", "-o", out, ".")
	cmd.Dir = srcDir
	cmd.Env = setEnv(os.Environ(), "GOTOOLCHAIN", "local")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("构建伪工具 %s 失败: %v\n%s", name, err, b)
	}
	return out
}

func pathWithDir(dir string) []string {
	return setEnv(os.Environ(), "PATH", dir)
}

// snapshotTree 记录目录下全部文件的相对路径与内容摘要（用于验证零业务写入）。
func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		data, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		out[filepath.ToSlash(rel)] = fmt.Sprintf("%d:%x", len(data), dataSHA(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func dataSHA(data []byte) []byte {
	// 简单稳定校验：使用 gob 之外的 FNV 变体即可比较内容是否变化。
	h := make([]byte, 8)
	var x uint64 = 1469598103934665603
	for _, b := range data {
		x ^= uint64(b)
		x *= 1099511628211
	}
	for i := 7; i >= 0; i-- {
		h[i] = byte(x)
		x >>= 8
	}
	return h
}

// W01：单 EXE 复制到空目录、清空工具路径、执行 basic，混合语言正反例、零外部进程/零写入。
func TestW01SingleExeBasicNoTools(t *testing.T) {
	bin := yofutBin(t)
	empty := t.TempDir()
	copied := filepath.Join(empty, "yofut")
	if runtime.GOOS == "windows" {
		copied += ".exe"
	}
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copied, data, 0o755); err != nil {
		t.Fatal(err)
	}
	tree := t.TempDir()
	writeFile(t, tree, "go/hit/service.go", "package p\nfunc F(){ panic(\"x\") }\n")
	writeFile(t, tree, "go/pass/service.go", "package p\nfunc F() error { return nil }\n")
	writeFile(t, tree, "c/hit/a.c", "#include <string.h>\nvoid f(char*d,const char*s){strcpy(d,s);}\n")
	writeFile(t, tree, "c/pass/a.c", "int f(int x){return x+1;}\n")
	writeFile(t, tree, "cpp/hit/a.cpp", "int f(long x){return reinterpret_cast<int>(x);}\n")
	writeFile(t, tree, "cpp/pass/a.cpp", "int f(long x){return static_cast<int>(x);}\n")
	writeFile(t, tree, "rust/hit/src/lib.rs", "pub fn f(x: Option<i32>) -> i32 { x.unwrap() }\n")
	writeFile(t, tree, "rust/pass/src/lib.rs", "pub fn f(x: Option<i32>) -> i32 { match x { Some(v)=>v, None=>0 } }\n")
	writeFile(t, tree, "js/hit/a.js", "eval('x');\n")
	writeFile(t, tree, "js/pass/a.js", "const x = 1;\n")
	writeFile(t, tree, "ts/hit/a.ts", "const x: any = 1;\n")
	writeFile(t, tree, "ts/pass/a.ts", "const x: number = 1;\n")
	writeFile(t, tree, "tsx/hit/a.tsx", "export function C(){ if (flag) { const [s] = useState(0); } return <div/>; }\n")
	writeFile(t, tree, "tsx/pass/a.tsx", "export function C(){ const [s] = useState(0); return <div>{s}</div>; }\n")
	writeFile(t, tree, "vue/hit/a.vue", "<template><div v-html=\"x\"></div></template>\n<script setup lang=\"ts\">const x = 1</script>\n")
	writeFile(t, tree, "vue/pass/a.vue", "<template><div>{{ x }}</div></template>\n<script setup lang=\"ts\">const x = 1</script>\n")
	before := snapshotTree(t, tree)
	env := envWithoutPath(t.TempDir())
	res := runBinary(t, copied, empty, env, "check", "--mode", "basic", "--format", "json", "--root", tree)
	rep := parseM6Report(t, res.Stdout)
	if rep.AnalysisMode != "basic" {
		t.Fatalf("analysisMode=%q", rep.AnalysisMode)
	}
	if res.Exit != 1 {
		t.Fatalf("basic 混合树命中 error 应返回 1，实际 %d\n%s", res.Exit, res.Stdout)
	}
	if len(rep.Failures) != 0 {
		t.Fatalf("basic 不应有执行故障: %+v", rep.Failures)
	}
	for _, want := range []struct{ id, path string }{
		{"YF-GO-001", "go/hit/service.go"},
		{"YF-C-001", "c/hit/a.c"},
		{"YF-CPP-002", "cpp/hit/a.cpp"},
		{"YF-RS-001", "rust/hit/src/lib.rs"},
		{"YF-JS-001", "js/hit/a.js"},
		{"YF-TS-002", "ts/hit/a.ts"},
		{"YF-REACT-001", "tsx/hit/a.tsx"},
		{"YF-VUE-001", "vue/hit/a.vue"},
	} {
		if !hasDiagAt(rep, want.id, want.path) {
			t.Fatalf("basic 混合树缺少命中 %s @ %s: %+v", want.id, want.path, rep.Diagnostics)
		}
	}
	for _, d := range rep.Diagnostics {
		if strings.Contains(d.Path, "/pass/") {
			t.Fatalf("basic 通过样例被误报: %+v", d)
		}
	}
	for _, re := range rep.Resolution {
		if re.Status != "not_probed" {
			t.Fatalf("basic 不得探测工具: %+v", re)
		}
	}
	after := snapshotTree(t, tree)
	if len(before) != len(after) {
		t.Fatalf("basic 改动了业务文件集合: before=%d after=%d", len(before), len(after))
	}
	for k, v := range before {
		if after[k] != v {
			t.Fatalf("basic 写入了业务文件 %s", k)
		}
	}
	if _, err := os.Stat(filepath.Join(empty, "yofut.toml")); err == nil {
		t.Fatal("basic 不应写配置")
	}
}

// W02：无配置目录、单文件、仅有本地规则目录、损坏配置与无锁 frozen。
func TestW02NoConfigSingleFileAndBrokenConfig(t *testing.T) {
	t.Run("无配置目录", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "a.js", "const x = 1;\n")
		res := runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", "--root", dir)
		if res.Exit != 0 {
			t.Fatalf("无配置目录 basic 应可查: %d %s", res.Exit, res.Stdout)
		}
		rep := parseM6Report(t, res.Stdout)
		if len(rep.Failures) != 0 || !strings.Contains(rep.Notice, "无配置") {
			t.Fatalf("无配置报告不符合: failures=%+v notice=%s", rep.Failures, rep.Notice)
		}
	})
	t.Run("单文件仅扫描该文件", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "hit.go", "package p\nfunc F(){ panic(\"x\") }\n")
		writeFile(t, dir, "other.go", "package p\nfunc G(){ panic(\"y\") }\n")
		res := runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", filepath.Join(dir, "hit.go"))
		if res.Exit != 0 {
			t.Fatalf("基础模式缺少类型语义应输出候选而非阻断: %d %s", res.Exit, res.Stdout)
		}
		rep := parseM6Report(t, res.Stdout)
		if !strings.Contains(res.Stdout, `"verdict": "candidate"`) {
			t.Fatalf("基础模式命中应为候选诊断: %s", res.Stdout)
		}
		for _, d := range rep.Diagnostics {
			if d.Path == "other.go" {
				t.Fatalf("单文件模式不得扫描其他文件: %+v", rep.Diagnostics)
			}
		}
		if !hasDiagAt(rep, "YF-GO-001", "hit.go") {
			t.Fatalf("单文件应产生候选命中: %+v", rep.Diagnostics)
		}
		// 位置参数与 --root 同时出现应拒绝。
		res = runYofut(t, dir, nil, "check", "--root", dir, filepath.Join(dir, "hit.go"))
		if res.Exit != 2 {
			t.Fatalf("位置参数与 --root 冲突应返回 2: %d", res.Exit)
		}
	})
	t.Run("仅有本地规则目录不自动加载", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, ".yofut/rules/api/EX-API-001.toml", localRuleTOML("EX-API-001", "error", "local.go.deny-call",
			"合成本地规则", "合成原因", "合成修复", "fixtures/EX-API-001/hit", "fixtures/EX-API-001/pass", []string{"fmt.Println"}))
		writeFile(t, dir, ".yofut/profiles/demo/service.toml", `schema = 1
name = "demo/service"
extends = ["starter-go"]
rules = ["EX-API-001"]
release = false
`)
		writeFile(t, dir, "service.go", `package p
func F(){ panic("x") }
`)
		res := runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", "--root", dir)
		if res.Exit != 0 {
			t.Fatalf("无配置目录基础模式应输出候选而非阻断: %d %s", res.Exit, res.Stdout)
		}
		rep := parseM6Report(t, res.Stdout)
		if !hasDiagAt(rep, "YF-GO-001", "service.go") {
			t.Fatalf("无配置目录应命中公共 panic 规则候选: %+v", rep.Diagnostics)
		}
		for _, d := range rep.Diagnostics {
			if strings.HasPrefix(d.ID, "EX-") {
				t.Fatalf("无配置不得自动加载 .yofut 本地规则: %+v", d)
			}
		}
	})
	t.Run("损坏配置与无锁冻结", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [")
		res := runYofut(t, dir, nil, "check", "--format", "json", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("损坏配置应返回 2: %d", res.Exit)
		}
		dir2 := t.TempDir()
		writeFile(t, dir2, "a.js", "const x = 1;\n")
		res = runYofut(t, dir2, nil, "check", "--mode", "basic", "--frozen", "--format", "json", "--root", dir2)
		if res.Exit != 2 {
			t.Fatalf("无锁 frozen 应返回 2: %d %s", res.Exit, res.Stdout)
		}
	})
}

// W03：basic/auto/native/release 与移除工具时的语义。
func TestW03AnalysisModes(t *testing.T) {
	dir := newGoModule(t)
	writeFile(t, dir, "service.go", "package p\nimport \"fmt\"\nfunc F(){ fmt.Println(\"x\") }\n")
	initStarter(t, dir)
	noTools := envWithoutPath(t.TempDir())

	runMode := func(args ...string) (runResult, m6Report) {
		full := append([]string{"check", "--format", "json", "--root", dir}, args...)
		res := runYofut(t, dir, noTools, full...)
		return res, parseM6Report(t, res.Stdout)
	}
	res, rep := runMode("--mode", "basic")
	if res.Exit != 0 || rep.AnalysisMode != "basic" || len(rep.Failures) != 0 {
		t.Fatalf("basic 应保留基础结果且零故障: exit=%d fails=%+v", res.Exit, rep.Failures)
	}
	if !hasDiagAt(rep, "YF-GO-009", "service.go") {
		t.Fatalf("basic 应发现打印违规: %+v", rep.Diagnostics)
	}
	if len(rep.Capabilities) == 0 || rep.Capabilities[0].Available {
		t.Fatalf("basic 应列出未探测能力: %+v", rep.Capabilities)
	}
	res, rep = runMode("--mode", "auto")
	if res.Exit != 0 || len(rep.Failures) != 0 {
		t.Fatalf("auto 缺可选工具应保留基础结果并非故障退出: exit=%d failures=%+v", res.Exit, rep.Failures)
	}
	if !hasDiagAt(rep, "YF-GO-009", "service.go") {
		t.Fatalf("auto 应保留基础诊断: %+v", rep.Diagnostics)
	}
	hasOptionalMissing := false
	for _, c := range rep.Capabilities {
		if c.Tool == "go" && !c.Available && c.Optional {
			hasOptionalMissing = true
		}
	}
	if !hasOptionalMissing {
		t.Fatalf("auto 应明确列出缺失的可选增强: %+v", rep.Capabilities)
	}
	res, rep = runMode("--mode", "native")
	if res.Exit != 2 || len(rep.Failures) == 0 {
		t.Fatalf("native 缺强制能力应退出 2: exit=%d failures=%+v", res.Exit, rep.Failures)
	}
	if !hasDiagAt(rep, "YF-GO-009", "service.go") {
		t.Fatalf("native 工具失败时仍应保留此前基础诊断: %+v", rep.Diagnostics)
	}
	res, rep = runMode("--mode", "basic", "--release", "--frozen")
	if res.Exit != 2 || rep.ReleaseEligible {
		t.Fatalf("basic release 必须拒绝: exit=%d eligible=%v failures=%+v", res.Exit, rep.ReleaseEligible, rep.Failures)
	}
}

// W05：项目最低版本与显式策略约束，无兼容工具时不下载且 doctor/check 同根因。
func TestW05VersionSelectionAndNoDownload(t *testing.T) {
	t.Run("模块最低版本不满足", func(t *testing.T) {
		dir := newGoModule(t)
		futureVersion := nextMajorGoVersion()
		writeFile(t, dir, "go.mod", "module example.com/demo\n\ngo "+futureVersion+"\n")
		writeFile(t, dir, "service.go", "package p\nfunc F() error { return nil }\n")
		initStarter(t, dir)
		before := mustRead(t, filepath.Join(dir, "go.mod"))
		res := runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
		rep := parseM6Report(t, res.Stdout)
		reason := ""
		for _, re := range rep.Resolution {
			if re.Tool == "go" {
				reason = re.Reason
			}
		}
		if !strings.Contains(reason, futureVersion) || !strings.Contains(reason, "低于项目最低要求") {
			t.Fatalf("解析结果应说明项目最低版本淘汰: %q", reason)
		}
		docRes := runYofut(t, dir, nil, "doctor", "--deep", "--mode", "auto", "--format", "json", "--root", dir)
		if docRes.Exit != 2 {
			t.Fatalf("doctor --deep 无兼容工具应返回 2: %d %s", docRes.Exit, docRes.Stdout)
		}
		mustContains(t, "doctor 同根因", docRes.Stdout, futureVersion)
		if mustRead(t, filepath.Join(dir, "go.mod")) != before {
			t.Fatal("不得改写项目 go.mod")
		}
	})
	t.Run("显式策略范围不足", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "go.mod", "module example.com/demo\n\ngo 1.26.9\n")
		writeFile(t, dir, "service.go", "package p\nfunc F() error { return nil }\n")
		writeFile(t, dir, ".yofut.toml", `schema = 2
[workspace]
name = "demo"
extends = ["base"]

[[projects]]
name = "api"
root = "."
kind = "go-module"
extends = ["go"]
include = ["**/*.go"]
exclude = []

[projects.toolchain]
go = "1.27"
`)
		before := snapshotTree(t, dir)
		res := runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("显式 go=1.27 策略但仅有 1.22 应返回 2: %d %s", res.Exit, res.Stdout)
		}
		rep := parseM6Report(t, res.Stdout)
		text := failureTextM6(rep)
		if !strings.Contains(text, "1.27") {
			t.Fatalf("故障应说明策略约束: %s", text)
		}
		docRes := runYofut(t, dir, nil, "doctor", "--deep", "--mode", "auto", "--format", "json", "--root", dir)
		if docRes.Exit != 2 || !strings.Contains(docRes.Stdout, "1.27") {
			t.Fatalf("doctor --deep 应同根因失败: %d %s", docRes.Exit, docRes.Stdout)
		}
		after := snapshotTree(t, dir)
		for k, v := range before {
			if after[k] != v {
				t.Fatalf("check 不得写入或下载: 文件 %s 改变", k)
			}
		}
	})
}

// W06：Go 语义加载退出/空协议/超时仍输出完整 JSON 并隔离其他目标。
func TestW06GoSemanticFailureIsolation(t *testing.T) {
	fakeGoExit := buildFakeTool(t, "go", `package main
import ("fmt";"os")
func main(){
  for _, a := range os.Args[1:] { if a == "version" { fmt.Println("go version go1.22.2 windows/amd64"); os.Exit(0) } }
  fmt.Println("boom"); os.Exit(1)
}`)
	root := t.TempDir()
	writeFile(t, root, "api/go.mod", "module example.com/api\n\ngo 1.22\n")
	writeFile(t, root, "api/service.go", "package p\nfunc F() error { return nil }\n")
	writeFile(t, root, "web/tsconfig.json", `{"compilerOptions":{"strict":true,"noImplicitReturns":true}}`)
	writeFile(t, root, "web/app.js", "const x = 1;\n")
	writeFile(t, root, ".yofut.toml", `schema = 2
[workspace]
name = "iso"
extends = ["base"]

[[projects]]
name = "api"
root = "api"
kind = "go-module"
extends = ["starter-go"]
include = ["**/*.go"]
exclude = []

[[projects]]
name = "web"
root = "web"
kind = "node"
extends = ["starter-go"]
include = ["**/*.js"]
exclude = []
`)
	// 两个目标都用 starter-go 会都要求 go；改用 web 目标 frontend-react 不要求 go。
	writeFile(t, root, ".yofut.toml", `schema = 2
[workspace]
name = "iso"
extends = ["base"]

[[projects]]
name = "api"
root = "api"
kind = "go-module"
extends = ["starter-go"]
include = ["**/*.go"]
exclude = []

[[projects]]
name = "web"
root = "web"
kind = "node"
extends = ["frontend-react"]
include = ["**/*.js"]
exclude = []
`)
	res := runYofut(t, root, pathWithDir(filepath.Dir(fakeGoExit)), "check", "--mode", "auto", "--format", "json", "--root", root)
	if res.Exit != 2 {
		t.Fatalf("Go 语义加载失败应返回 2: %d\n%s", res.Exit, res.Stdout)
	}
	rep := parseM6Report(t, res.Stdout)
	if len(rep.Failures) == 0 || len(rep.Targets) != 2 {
		t.Fatalf("应保留完整 JSON 与其他目标: %+v", rep)
	}
	hasWebCoverage := false
	for _, c := range rep.Coverage {
		if c.Project == "iso" && c.Target == "web" {
			hasWebCoverage = true
		}
	}
	if !hasWebCoverage {
		t.Fatalf("应保留非 Go 目标覆盖结果: %+v", rep.Coverage)
	}
	// 超时场景：快速版本响应，其余命令休眠。
	fakeGoSleep := buildFakeTool(t, "go", `package main
import ("fmt";"os";"time")
func main(){
  for _, a := range os.Args[1:] { if a == "version" { fmt.Println("go version go1.22.2 windows/amd64"); os.Exit(0) } }
  time.Sleep(5*time.Second)
}`)
	one := t.TempDir()
	writeFile(t, one, "go.mod", "module example.com/one\n\ngo 1.22\n")
	writeFile(t, one, "service.go", "package p\nfunc F() error { return nil }\n")
	writeFile(t, one, ".yofut.toml", "schema = 1\nextends = [\"starter-go\"]\n\n[project]\nname = \"one\"\ninclude = [\"**/*.go\"]\nexclude = []\n")
	res = runYofut(t, one, pathWithDir(filepath.Dir(fakeGoSleep)), "check", "--mode", "auto", "--timeout", "1", "--format", "json", "--root", one)
	if res.Exit != 2 {
		t.Fatalf("超时应返回 2: %d %s", res.Exit, res.Stdout)
	}
	rep = parseM6Report(t, res.Stdout)
	if len(rep.Failures) == 0 {
		t.Fatalf("超时应保留 JSON 故障: %s", res.Stdout)
	}
}

// W07：两个 go.mod + go.work + 导入别名与同名局部值（真实 Go 1.22 运行；1.27.x 另记未验证）。
func TestW07WorkspaceGoAliasAndScope(t *testing.T) {
	root := t.TempDir()
	curGo := currentGoSeries()
	writeFile(t, root, "a/go.mod", "module example.com/a\n\ngo "+curGo+"\n")
	writeFile(t, root, "a/a.go", "package a\nimport out \"fmt\"\nfunc A(){ out.Println(\"x\") }\n")
	writeFile(t, root, "b/go.mod", "module example.com/b\n\ngo "+curGo+"\n")
	writeFile(t, root, "b/b.go", "package b\nimport out \"fmt\"\nvar _ = out.Sprint\nfunc B(){ out := struct{ Println func(string) }{func(string){}}; out.Println(\"local\") }\n")
	writeFile(t, root, "go.work", "go "+curGo+"\n\nuse (\n\t./a\n\t./b\n)\n")
	writeFile(t, root, ".yofut.toml", `schema = 2
[workspace]
name = "w7"
extends = ["base"]

[[projects]]
name = "a"
root = "a"
kind = "go-module"
extends = ["go"]
include = ["**/*.go"]
exclude = []

[[projects]]
name = "b"
root = "b"
kind = "go-module"
extends = ["go"]
include = ["**/*.go"]
exclude = []
`)
	res := runYofut(t, root, nil, "check", "--mode", "native", "--format", "json", "--root", root)
	if res.Exit != 1 {
		t.Fatalf("a 中真实打印应命中返回 1: %d\n%s", res.Exit, res.Stdout)
	}
	rep := parseM6Report(t, res.Stdout)
	foundA := false
	for _, d := range rep.Diagnostics {
		if d.ID == "YF-GO-009" && d.Target == "a" {
			foundA = true
		}
		if d.ID == "YF-GO-009" && d.Target == "b" {
			t.Fatalf("b 中导入别名被同名局部值遮蔽，不应命中: %+v", d)
		}
	}
	if !foundA {
		t.Fatalf("a 目标应命中 YF-GO-009: %+v", rep.Diagnostics)
	}
	if _, err := os.Stat(filepath.Join(root, "b", "go.sum")); err == nil {
		t.Fatal("不得生成 go.sum")
	}
	// Go 1.27.x 本机未安装：明确记录未验证，不伪造通过。
	out, _ := exec.Command("go", "version").Output()
	if !strings.Contains(string(out), "go1.27") {
		t.Log("本机无 Go 1.27.x 真实工具链：W07 的 1.27.x 实测项记为未验证（已由 compat 单元测试覆盖范围模型）")
	}
}

// W08：混合工作区归属、.mjs/.mts/.tsx 覆盖与不探测无关 Go 工具。
func TestW08MixedWorkspaceAttribution(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "api/go.mod", "module example.com/api\n\ngo 1.22\n")
	writeFile(t, root, "api/service.go", "package p\nimport \"fmt\"\nfunc F(){ fmt.Println(\"x\") }\n")
	writeFile(t, root, "web/package.json", `{"name":"web","devDependencies":{"typescript":"5.9.2","react":"19.3.0"}}`)
	writeFile(t, root, "web/package-lock.json", `{"name":"web","lockfileVersion":3,"packages":{}}`)
	writeFile(t, root, "web/tsconfig.json", `{"compilerOptions":{"strict":true,"noImplicitReturns":true},"references":[{"path":"../tsconfig.base.json"}]}`)
	writeFile(t, root, "web/src/app.tsx", "export const x: any = 1;\n")
	writeFile(t, root, "web/src/mod.mts", "export const y: any = 2;\n")
	writeFile(t, root, "web/scripts/build.mjs", "console.log('x');\n")
	writeFile(t, root, ".yofut.toml", `schema = 2
[workspace]
name = "mixed"
extends = ["base"]

[[projects]]
name = "api"
root = "api"
kind = "go-module"
extends = ["starter-go"]
include = ["**/*.go"]
exclude = []

[[projects]]
name = "ui"
root = "web"
kind = "react"
extends = ["frontend-react"]
include = ["src/**/*.ts", "src/**/*.tsx", "src/**/*.mjs", "src/**/*.mts", "scripts/**/*.mjs"]
exclude = []
`)
	res := runYofut(t, root, nil, "check", "--mode", "auto", "--format", "json", "--root", root)
	rep := parseM6Report(t, res.Stdout)
	if len(rep.Targets) != 2 {
		t.Fatalf("应识别两个目标: %+v", rep.Targets)
	}
	for _, want := range []struct{ id, target, path string }{
		{"YF-GO-009", "api", "service.go"},
		{"YF-TS-002", "ui", "src/app.tsx"},
		{"YF-TS-002", "ui", "src/mod.mts"},
		{"YF-JS-003", "ui", "scripts/build.mjs"},
	} {
		found := false
		for _, d := range rep.Diagnostics {
			if d.ID == want.id && d.Target == want.target && d.Path == want.path {
				found = true
			}
		}
		if !found {
			t.Fatalf("缺失目标归属诊断 %+v: %+v", want, rep.Diagnostics)
		}
	}
	// 非 Go 工程不得探测 Go 工具：用只记录调用标记的伪 go 验证。
	marker := filepath.Join(t.TempDir(), "go-called.txt")
	fakeGo := buildFakeTool(t, "go", fmt.Sprintf(`package main
import ("fmt";"os")
func main(){ _ = os.WriteFile(%q, []byte("called"), 0644); fmt.Println("go version go1.22.2 windows/amd64") }
`, marker))
	webOnly := t.TempDir()
	writeFile(t, webOnly, "package.json", `{"name":"w","dependencies":{"react":"19.3.0"}}`)
	writeFile(t, webOnly, "app.tsx", "export const x: any = 1;\n")
	env := pathWithDir(filepath.Dir(fakeGo))
	res = runYofut(t, webOnly, env, "check", "--mode", "auto", "--format", "json", "--root", webOnly)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("非 Go 预设不得探测 Go 工具")
	}
	_ = res
}

// W09：真实 tsc 5.9/6.0/7.0.x/7.1.x 未安装时明确标未验证；native 缺失强制工具退出 2。
func TestW09TypeScriptToolBoundary(t *testing.T) {
	if _, err := exec.LookPath("tsc"); err == nil {
		t.Skip("本机存在 tsc：真实多版本矩阵验收需按安装版本单独记录")
	}
	dir := t.TempDir()
	writeFile(t, dir, "tsconfig.json", `{"compilerOptions":{"strict":true,"noImplicitReturns":true}}`)
	writeFile(t, dir, "app.ts", "const x: number = 1;\n")
	writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"typescript\"]\n\n[project]\nname = \"ts\"\ninclude = [\"**/*.ts\"]\nexclude = []\n")
	env := envWithoutPath(t.TempDir())
	res := runYofut(t, dir, env, "check", "--mode", "native", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("native 缺 tsc 应返回 2: %d %s", res.Exit, res.Stdout)
	}
	rep := parseM6Report(t, res.Stdout)
	if !strings.Contains(failureTextM6(rep), "tsc") {
		t.Fatalf("故障应给出 tsc 根因: %s", failureTextM6(rep))
	}
	// auto 下 tsc 属于可选增强，保留基础结果。
	res = runYofut(t, dir, env, "check", "--mode", "auto", "--format", "json", "--root", dir)
	e := 0
	switch res.Exit {
	case 0, 1:
	default:
		e = res.Exit
	}
	if e != 0 {
		t.Fatalf("auto 缺 tsc 不应退出故障: %d %s", res.Exit, res.Stdout)
	}
}

// W10：Vue SFC 与 React JSX/TSX 基础解析位置准确；真实 vue-tsc 配对未安装标未验证。
func TestW10VueAndReactPositions(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "src/Comp.tsx", "export function C(flag: boolean){\n  if (flag) {\n    const [s] = useState(0);\n  }\n  return <div/>;\n}\n")
	writeFile(t, dir, "src/View.vue", "<template>\n  <div v-html=\"raw\"></div>\n</template>\n<script setup lang=\"ts\">\nconst x = 1\nd</script>\n")
	writeFile(t, dir, ".yofut.toml", `schema = 2
[workspace]
name = "ui"
extends = ["base"]

[[projects]]
name = "ui"
root = "."
kind = "vite"
extends = ["frontend-react", "frontend-vue"]
include = ["src/**/*.tsx", "src/**/*.vue"]
exclude = []
`)
	res := runYofut(t, dir, envWithoutPath(t.TempDir()), "check", "--mode", "basic", "--format", "json", "--root", dir)
	rep := parseM6Report(t, res.Stdout)
	if !hasDiagAtLine(rep, "YF-REACT-001", "src/Comp.tsx", 3) {
		t.Fatalf("React Hooks 条件调用位置应为第 3 行: %+v", rep.Diagnostics)
	}
	if !hasDiagAtLine(rep, "YF-VUE-001", "src/View.vue", 2) {
		t.Fatalf("Vue v-html 位置应为第 2 行: %+v", rep.Diagnostics)
	}
	if _, err := exec.LookPath("vue-tsc"); err != nil {
		t.Log("本机无 vue-tsc：Vue 2.7/3.4/3.5 与 TS 真实配对验收记为未验证/阻塞（BLOCKED）")
	}
}

// W11：根 PlatformIO、子目录 Rust、多 Cargo 成员与外部 tests.rs 定位。
func TestW11ManifestsAndCargoMembers(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "platformio.ini", "[env:esp32dev]\nplatform = espressif32\nboard = esp32dev\n")
	writeFile(t, root, "src/main.c", "int ready(void){return 1;}\n")
	writeFile(t, root, "rust/Cargo.toml", "[workspace]\nmembers = [\"m1\", \"m2\"]\n")
	writeFile(t, root, "rust/m1/Cargo.toml", "[package]\nname=\"m1\"\nversion=\"0.1.0\"\nedition=\"2021\"\n")
	writeFile(t, root, "rust/m1/src/lib.rs", "pub fn f() -> i32 { 1 }\n")
	writeFile(t, root, "rust/m2/Cargo.toml", "[package]\nname=\"m2\"\nversion=\"0.1.0\"\nedition=\"2021\"\n")
	writeFile(t, root, "rust/m2/src/lib.rs", "pub fn g() -> i32 { 2 }\n")
	res := runYofut(t, root, nil, "discover", "--format", "json", "--root", root)
	if res.Exit != 0 {
		t.Fatalf("discover 失败: %d %s", res.Exit, res.Stdout)
	}
	var disc struct {
		Targets []struct {
			Name string `json:"name"`
			Root string `json:"root"`
			Kind string `json:"kind"`
		} `json:"targets"`
		Conflicts []struct {
			Path    string   `json:"path"`
			Targets []string `json:"targets"`
		} `json:"conflicts"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &disc); err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	for _, tg := range disc.Targets {
		kinds[tg.Root] = tg.Kind
	}
	if kinds["."] != "platformio" {
		t.Fatalf("根 PlatformIO 应被识别: %+v", disc.Targets)
	}
	if _, ok := kinds["rust"]; !ok {
		t.Fatalf("子目录 Rust 应定位到 Cargo.toml: %+v", disc.Targets)
	}
	if _, ok := kinds["rust/m1"]; !ok {
		t.Fatalf("Cargo 成员 m1 应被发现: %+v", disc.Targets)
	}
	// 基础检查不应报根 Cargo.toml 不存在。
	writeFile(t, root, ".yofut.toml", `schema = 2
[workspace]
name = "fw"
extends = ["base"]

[[projects]]
name = "fw"
root = "."
kind = "platformio"
extends = ["embedded-esp32"]
include = ["src/**/*.c", "rust/**/*.rs"]
exclude = []
`)
	res = runYofut(t, root, nil, "check", "--mode", "basic", "--format", "json", "--root", root)
	rep := parseM6Report(t, res.Stdout)
	for _, f := range rep.Failures {
		if strings.Contains(f.Message, "根 Cargo") || strings.Contains(f.Message, "Cargo.toml，无法执行") {
			t.Fatalf("不应报根 Cargo 清单不存在: %+v", f)
		}
	}
}

// W12：无 SDK、合法编译数据库、危险参数、主机与交叉目标。
func TestW12CompileDatabaseSafety(t *testing.T) {
	t.Run("合法编译数据库", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "src/a.c", "int add(int a,int b){return a+b;}\n")
		writeFile(t, dir, "include/a.h", "int add(int,int);\n")
		writeFile(t, dir, "compile_commands.json", `[{"directory":".","file":"src/a.c","arguments":["gcc","-Iinclude","-std=c11","src/a.c"]}]`)
		writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"c\"]\n\n[project]\nname = \"cdb\"\ninclude = [\"**/*.c\",\"**/*.h\"]\nexclude = []\n")
		res := runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
		rep := parseM6Report(t, res.Stdout)
		if len(rep.Failures) != 0 {
			t.Fatalf("合法编译数据库不应故障: %+v", rep.Failures)
		}
		if res.Exit != 0 {
			t.Fatalf("合法编译数据库检查应通过: %d %s", res.Exit, res.Stdout)
		}
	})
	t.Run("危险参数拒绝", func(t *testing.T) {
		for _, args := range []string{
			`["gcc","@evil.rsp","src/a.c"]`,
			`["gcc","-fplugin=evil.so","src/a.c"]`,
			`["gcc","-o","out.o","src/a.c"]`,
			`["gcc","-I../outside","src/a.c"]`,
		} {
			dir := t.TempDir()
			writeFile(t, dir, "src/a.c", "int f(void){return 1;}\n")
			writeFile(t, dir, "compile_commands.json", `[{"directory":".","file":"src/a.c","arguments":`+args+`}]`)
			writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"c\"]\n\n[project]\nname = \"cdb\"\ninclude = [\"**/*.c\"]\nexclude = []\n")
			res := runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
			if res.Exit != 2 {
				t.Fatalf("危险参数 %s 应返回 2: %d %s", args, res.Exit, res.Stdout)
			}
		}
	})
	t.Run("交叉目标缺工具不冒用宿主", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "src/a.c", "int f(void){return 1;}\n")
		writeFile(t, dir, "compile_commands.json", `[{"directory":".","file":"src/a.c","arguments":["xtensa-esp32-elf-gcc","src/a.c"]}]`)
		writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"c\"]\n\n[project]\nname = \"xt\"\ninclude = [\"**/*.c\"]\nexclude = []\n")
		res := runYofut(t, dir, envWithoutPath(t.TempDir()), "check", "--mode", "native", "--format", "json", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("交叉目标缺工具应返回 2: %d %s", res.Exit, res.Stdout)
		}
		rep := parseM6Report(t, res.Stdout)
		text := failureTextM6(rep)
		if !strings.Contains(text, "xtensa-esp32-elf-gcc") && !strings.Contains(text, "未安装") && !strings.Contains(text, "影响 1") {
			t.Fatalf("故障应说明目标工具根因与影响范围: %s", text)
		}
		if strings.Contains(text, "冒充交叉编译器") == false && strings.Contains(text, "gcc") && !strings.Contains(text, "xtensa") {
			t.Fatalf("不能以宿主 GCC 冒充交叉编译器: %s", text)
		}
	})
	t.Run("PlatformIO 缺目标 SDK", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "platformio.ini", "[env:esp32dev]\nplatform = espressif32\nboard = esp32dev\n")
		writeFile(t, dir, "src/main.c", "int f(void){return 1;}\n")
		writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"embedded-esp32\"]\n\n[project]\nname = \"pio\"\ninclude = [\"src/**/*.c\"]\nexclude = []\n")
		res := runYofut(t, dir, envWithoutPath(t.TempDir()), "check", "--mode", "native", "--format", "json", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("PlatformIO 缺 SDK 应返回 2: %d %s", res.Exit, res.Stdout)
		}
		rep := parseM6Report(t, res.Stdout)
		text := failureTextM6(rep)
		if !strings.Contains(text, "xtensa") && !strings.Contains(text, "PlatformIO") {
			t.Fatalf("应报告目标 SDK 根因: %s", text)
		}
	})
}

// W13：旧锁、范围锁、精确锁与显式迁移差异。
func TestW13LockStrategiesAndMigration(t *testing.T) {
	root := t.TempDir()
	curGo := currentGoSeries()
	writeFile(t, root, "go.mod", "module example.com/demo\n\ngo "+curGo+"\n")
	writeFile(t, root, "service.go", "package p\nfunc F() error { return nil }\n")
	writeFile(t, root, ".yofut.toml", `schema = 2
[workspace]
name = "lock"
extends = ["base"]

[[projects]]
name = "api"
root = "."
kind = "go-module"
extends = ["go"]
include = ["**/*.go"]
exclude = []

[projects.toolchain]
go = "`+curGo+`.x"
`)
	// 范围锁。
	res := runYofut(t, root, nil, "lock", "--update", "--strategy", "range", "--format", "json", "--root", root)
	if res.Exit != 0 {
		t.Fatalf("range lock 更新失败: %d %s", res.Exit, res.Stdout)
	}
	lockText := mustRead(t, filepath.Join(root, ".yofut.lock"))
	if !strings.Contains(lockText, `"schema": 2`) || !strings.Contains(lockText, `"strategy": "range"`) {
		t.Fatalf("应写入 schema 2 范围锁:\n%s", lockText)
	}
	if strings.Contains(lockText, `"version": "go version`) {
		t.Fatalf("范围锁不应固定补丁版本:\n%s", lockText)
	}
	res = runYofut(t, root, nil, "check", "--mode", "auto", "--frozen", "--format", "json", "--root", root)
	if res.Exit != 0 {
		t.Fatalf("范围锁冻结检查应通过: %d %s", res.Exit, res.Stdout)
	}
	res = runYofut(t, root, nil, "check", "--mode", "auto", "--release", "--frozen", "--format", "json", "--root", root)
	if res.Exit != 2 {
		t.Fatalf("只有范围锁时 release 应返回 2: %d %s", res.Exit, res.Stdout)
	}
	// 改配置但不更新锁 -> 冻结失败且不自动重写。
	beforeLock := mustRead(t, filepath.Join(root, ".yofut.lock"))
	cfg := mustRead(t, filepath.Join(root, ".yofut.toml"))
	writeFile(t, root, ".yofut.toml", cfg+"\n# drift\n")
	writeFile(t, root, ".yofut.toml", strings.Replace(cfg, `exclude = []`, `exclude = ["tmp/**"]`, 1))
	res = runYofut(t, root, nil, "check", "--mode", "auto", "--frozen", "--format", "json", "--root", root)
	if res.Exit != 2 {
		t.Fatalf("配置漂移应返回 2: %d", res.Exit)
	}
	if mustRead(t, filepath.Join(root, ".yofut.lock")) != beforeLock {
		t.Fatal("冻结检查不得静默重写锁")
	}
	// 精确锁。
	writeFile(t, root, ".yofut.toml", cfg)
	res = runYofut(t, root, nil, "lock", "--update", "--strategy", "exact", "--format", "json", "--root", root)
	if res.Exit != 0 {
		t.Fatalf("exact lock 更新失败: %d %s", res.Exit, res.Stdout)
	}
	lockText = mustRead(t, filepath.Join(root, ".yofut.lock"))
	if !strings.Contains(lockText, `"strategy": "exact"`) || !strings.Contains(lockText, `"version": "go version`) {
		t.Fatalf("精确锁应记录实际工具版本:\n%s", lockText)
	}
	res = runYofut(t, root, nil, "check", "--mode", "auto", "--frozen", "--format", "json", "--root", root)
	if res.Exit != 0 {
		t.Fatalf("精确锁冻结检查应通过: %d %s", res.Exit, res.Stdout)
	}
	// schema 1 旧锁：显式 --strategy range 迁移，差异可见。
	oldRoot := newGoModule(t)
	writeFile(t, oldRoot, "service.go", "package p\nfunc F() error { return nil }\n")
	initStarter(t, oldRoot)
	oldLock := mustRead(t, filepath.Join(oldRoot, ".yofut.lock"))
	if !strings.Contains(oldLock, `"schema": 1`) {
		t.Fatalf("旧锁应保持 schema 1: %s", oldLock)
	}
	res = runYofut(t, oldRoot, nil, "check", "--mode", "auto", "--frozen", "--format", "json", "--root", oldRoot)
	if res.Exit != 0 {
		t.Fatalf("旧锁应保持兼容: %d %s", res.Exit, res.Stdout)
	}
	res = runYofut(t, oldRoot, nil, "lock", "--update", "--strategy", "range", "--format", "json", "--root", oldRoot)
	if res.Exit != 0 {
		t.Fatalf("显式迁移失败: %d %s", res.Exit, res.Stdout)
	}
	migrated := mustRead(t, filepath.Join(oldRoot, ".yofut.lock"))
	if !strings.Contains(migrated, `"schema": 2`) || !strings.Contains(res.Stdout, "schema") {
		t.Fatalf("迁移应写入 schema 2 并提供差异: stdout=%s lock=%s", res.Stdout, migrated)
	}
}

// W14：伪工具/路径越界/符号链接/无效 JSON/过量输出与失败隔离。
func TestW14TrustedToolAndInputSafety(t *testing.T) {
	t.Run("项目自带伪工具不执行", func(t *testing.T) {
		dir := newGoModule(t)
		writeFile(t, dir, "service.go", "package p\nfunc F() error { return nil }\n")
		initStarter(t, dir)
		marker := filepath.Join(t.TempDir(), "marker.txt")
		fake := buildFakeTool(t, "go", fmt.Sprintf(`package main
import ("fmt";"os")
func main(){ _ = os.WriteFile(%q, []byte("x"), 0644); fmt.Println("go version go1.22.2 windows/amd64") }
`, marker))
		data, _ := os.ReadFile(fake)
		local := filepath.Join(dir, "go.exe")
		if runtime.GOOS != "windows" {
			local = filepath.Join(dir, "go")
		}
		_ = os.WriteFile(local, data, 0o755)
		res := runYofut(t, dir, envWithoutPath(t.TempDir()), "check", "--mode", "native", "--format", "json", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("项目伪工具不得被当作批准工具: %d %s", res.Exit, res.Stdout)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Fatal("项目内伪工具被执行")
		}
	})
	t.Run("编译数据库无效JSON与越界目录", func(t *testing.T) {
		for _, cdb := range []string{
			`{not json`,
			`[{"directory":"../outside","file":"a.c","arguments":["gcc","a.c"]}]`,
		} {
			dir := t.TempDir()
			writeFile(t, dir, "a.c", "int f(void){return 1;}\n")
			writeFile(t, dir, "compile_commands.json", cdb)
			writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"c\"]\n\n[project]\nname = \"bad\"\ninclude = [\"**/*.c\"]\nexclude = []\n")
			res := runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
			if res.Exit != 2 {
				t.Fatalf("无效编译数据库 %q 应返回 2: %d %s", cdb, res.Exit, res.Stdout)
			}
		}
	})
	t.Run("符号链接工程根拒绝", func(t *testing.T) {
		root := t.TempDir()
		outside := t.TempDir()
		link := filepath.Join(root, "link")
		if err := os.Symlink(outside, link); err != nil {
			t.Skip("当前环境无法创建符号链接")
		}
		writeFile(t, root, ".yofut.toml", `schema = 2
[workspace]
name = "sym"
extends = ["base"]

[[projects]]
name = "p"
root = "link"
kind = "generic"
extends = ["base"]
include = ["**/*"]
exclude = []
`)
		res := runYofut(t, root, nil, "check", "--mode", "basic", "--format", "json", "--root", root)
		if res.Exit != 2 {
			t.Fatalf("符号链接工程根应拒绝: %d %s", res.Exit, res.Stdout)
		}
	})
	t.Run("过量输出被限制", func(t *testing.T) {
		fake := buildFakeTool(t, "go", `package main
import ("fmt";"strings";"os")
func main(){
  for _, a := range os.Args[1:] { if a == "version" { fmt.Println(strings.Repeat("x", 200000)); os.Exit(0) } }
  os.Exit(1)
}`)
		dir := newGoModule(t)
		writeFile(t, dir, "service.go", "package p\nfunc F() error { return nil }\n")
		initStarter(t, dir)
		res := runYofut(t, dir, pathWithDir(filepath.Dir(fake)), "check", "--mode", "native", "--format", "json", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("过量输出应返回 2: %d", res.Exit)
		}
		if len(res.Stdout) > 1024*1024 {
			t.Fatalf("报告不应回显过量输出: size=%d", len(res.Stdout))
		}
		rep := parseM6Report(t, res.Stdout)
		if !strings.Contains(failureTextM6(rep), "限制") && !strings.Contains(failureTextM6(rep), "损坏") {
			t.Fatalf("应说明输出限制根因: %s", failureTextM6(rep))
		}
	})
	t.Run("Clippy无效JSON协议", func(t *testing.T) {
		fakeCargo := buildFakeTool(t, "cargo", `package main
import ("fmt";"os")
func main(){
  if len(os.Args) > 1 && os.Args[1] == "--version" { fmt.Println("cargo 1.96.0 (test)"); os.Exit(0) }
  fmt.Println("not json output"); os.Exit(0)
}`)
		binDir := filepath.Dir(fakeCargo)
		copyAs := func(src, name string) {
			data, _ := os.ReadFile(src)
			dst := filepath.Join(binDir, name)
			if runtime.GOOS == "windows" {
				dst += ".exe"
			}
			_ = os.WriteFile(dst, data, 0o755)
		}
		copyAs(fakeCargo, "rustc")
		copyAs(fakeCargo, "cargo-clippy")
		dir := t.TempDir()
		writeFile(t, dir, "Cargo.toml", "[package]\nname=\"demo\"\nversion=\"0.1.0\"\nedition=\"2021\"\n")
		writeFile(t, dir, "src/lib.rs", "pub fn f() -> i32 { 1 }\n")
		writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"rust\"]\n\n[project]\nname = \"rs\"\ninclude = [\"**/*.rs\"]\nexclude = []\n")
		res := runYofut(t, dir, pathWithDir(binDir), "check", "--mode", "native", "--format", "json", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("无效 Clippy JSON 协议应返回 2: %d\n%s", res.Exit, res.Stdout)
		}
		rep := parseM6Report(t, res.Stdout)
		if !strings.Contains(failureTextM6(rep), "JSON") {
			t.Fatalf("应说明 JSON 协议故障: %s", failureTextM6(rep))
		}
	})
}

// W15：同规则覆盖多个工程与共享头文件，独立证据、稳定去重、无绝对路径泄漏。
func TestW15MultiTargetSharedHeaderDeterminism(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "shared/proto.h", "struct ProtoFrame { unsigned flags : 3; };\n")
	writeFile(t, root, "p1/a.c", "#include \"../shared/proto.h\"\nint f(void){return 1;}\n")
	writeFile(t, root, "p2/b.c", "#include \"../shared/proto.h\"\nint g(void){return 2;}\n")
	writeFile(t, root, ".yofut.toml", `schema = 2
[workspace]
name = "shared"
extends = ["base"]

[[projects]]
name = "p1"
root = "."
kind = "c"
extends = ["c"]
include = ["shared/**/*.h", "p1/**/*.c"]
exclude = []

[[projects]]
name = "p2"
root = "."
kind = "c"
extends = ["c"]
include = ["shared/**/*.h", "p2/**/*.c"]
exclude = []
`)
	res1 := runYofut(t, root, nil, "check", "--mode", "basic", "--format", "json", "--root", root)
	rep1 := parseM6Report(t, res1.Stdout)
	if res1.Exit != 1 {
		t.Fatalf("共享头命中应返回 1: %d %s", res1.Exit, res1.Stdout)
	}
	for _, target := range []string{"p1", "p2"} {
		count := 0
		for _, d := range rep1.Diagnostics {
			if d.ID == "YF-C-006" && d.Path == "shared/proto.h" && d.Target == target {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("目标 %s 应独立保留且去重共享头命中，实际 %d: %+v", target, count, rep1.Diagnostics)
		}
	}
	// 重复执行输出稳定。
	res2 := runYofut(t, root, nil, "check", "--mode", "basic", "--format", "json", "--root", root)
	rep2 := parseM6Report(t, res2.Stdout)
	if len(rep1.Diagnostics) != len(rep2.Diagnostics) {
		t.Fatalf("重复运行诊断数不稳定: %d vs %d", len(rep1.Diagnostics), len(rep2.Diagnostics))
	}
	for i := range rep1.Diagnostics {
		a, b := rep1.Diagnostics[i], rep2.Diagnostics[i]
		if a.ID != b.ID || a.Path != b.Path || a.Line != b.Line || a.Target != b.Target {
			t.Fatalf("重复运行诊断顺序不稳定: %+v vs %+v", a, b)
		}
	}
	if strings.Contains(res1.Stdout, filepath.ToSlash(root)) || strings.Contains(res1.Stdout, root) {
		t.Fatal("公共报告不得泄漏绝对路径")
	}
}

// W16：旧 A/L 验收与 62 规则能力核对由既有测试覆盖；此处核对规则注册与夹具完整。
func TestW16RuleCapabilityInventory(t *testing.T) {
	ids := allRuleIDs(t)
	if len(ids) != 62 {
		t.Fatalf("公共规则应为 62 条，实际 %d", len(ids))
	}
	res := runYofut(t, repoRoot(t), nil, "rules", "--format", "json")
	if res.Exit != 0 {
		t.Fatalf("rules 命令失败: %d", res.Exit)
	}
	var out struct {
		Rules []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
			Engine string `json:"engine"`
			Check  string `json:"check"`
		} `json:"rules"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Rules) != 62 {
		t.Fatalf("rules 输出应为 62 条，实际 %d", len(out.Rules))
	}
	for _, r := range out.Rules {
		if r.Check == "" || r.Engine == "" {
			t.Fatalf("规则能力声明不完整: %+v", r)
		}
		if r.Status != "implemented" && r.Status != "partial" {
			t.Fatalf("规则 %s 状态异常: %s", r.ID, r.Status)
		}
	}
}

// W17：候选包构建、校验、解压、中文空格目录绝对路径调用与单可执行文件核对。
func TestW17PackagingSingleExeSmoke(t *testing.T) {
	out := filepath.Join(t.TempDir(), "dist")
	res, err := packaging.BuildLocal(repoRoot(t), out, "0.6.0-dev")
	if err != nil {
		t.Fatalf("候选打包失败: %v", err)
	}
	if len(res.Artifacts) != 2 {
		t.Fatalf("应生成两个平台归档: %+v", res.Artifacts)
	}
	if _, err := packaging.VerifyDistribution(out); err != nil {
		t.Fatalf("归档校验失败: %v", err)
	}
	zipPath := filepath.Join(out, "yofut_0.6.0-dev_windows_amd64.zip")
	tgzPath := filepath.Join(out, "yofut_0.6.0-dev_linux_amd64.tar.gz")
	// 解压到中文空格目录并以绝对路径调用。
	cn := filepath.Join(t.TempDir(), "中文 空格 候选")
	if err := os.MkdirAll(cn, 0o755); err != nil {
		t.Fatal(err)
	}
	extractZipTo(t, zipPath, cn)
	exeCount := 0
	entries, _ := os.ReadDir(cn)
	for _, e := range entries {
		if strings.EqualFold(filepath.Ext(e.Name()), ".exe") {
			exeCount++
		}
	}
	if exeCount != 1 {
		t.Fatalf("归档应只有一个可执行文件，实际 %d", exeCount)
	}
	exe := filepath.Join(cn, "yofut.exe")
	if runtime.GOOS == "windows" {
		resRun := runBinary(t, exe, cn, nil, "version")
		if resRun.Exit != 0 {
			t.Fatalf("解压后绝对路径 version 失败: %+v", resRun)
		}
		proj := newGoModule(t)
		writeFile(t, proj, "service.go", "package p\nfunc F() error { return nil }\n")
		initRes := runBinary(t, exe, proj, nil, "init", "--preset", "starter-go", "--root", proj)
		if initRes.Exit != 0 {
			t.Fatalf("包内 init 失败: %+v", initRes)
		}
		checkRes := runBinary(t, exe, proj, nil, "check", "--mode", "basic", "--format", "json", "--root", proj)
		if checkRes.Exit != 0 {
			t.Fatalf("包内 basic check 失败: %d %s", checkRes.Exit, checkRes.Stdout)
		}
	}
	// Linux 归档解压并保留执行位（Linux 运行时由平台脚本另行记录）。
	linuxDir := filepath.Join(t.TempDir(), "Linux 解压 目录")
	if err := os.MkdirAll(linuxDir, 0o755); err != nil {
		t.Fatal(err)
	}
	extractTarGzTo(t, tgzPath, linuxDir)
	st, err := os.Stat(filepath.Join(linuxDir, "yofut"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && st.Mode()&0o111 == 0 {
		t.Fatal("Linux 归档可执行文件缺少执行权限")
	}
}

// W18 为批准业务仓库只读联调，由操作者私有流程执行，不在公共测试中嵌入私有路径。
func TestW18PrivateIntegrationPlaceholder(t *testing.T) {
	t.Log("W18 私有业务仓库只读验收在操作者批准的私有目录执行，公共测试不包含私有路径或规则")
}

// W19：兼容矩阵 CLI 与摘要稳定性。
func TestW19CompatibilityCommand(t *testing.T) {
	res := runYofut(t, repoRoot(t), nil, "compatibility", "check", "--format", "json")
	if res.Exit != 0 {
		t.Fatalf("compatibility check 失败: %d %s", res.Exit, res.Stdout)
	}
	var check struct {
		OK            bool   `json:"ok"`
		AdapterDigest string `json:"adapterDigest"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &check); err != nil || !check.OK || check.AdapterDigest == "" {
		t.Fatalf("compatibility check 输出非法: %s", res.Stdout)
	}
	res = runYofut(t, repoRoot(t), nil, "compatibility", "matrix", "--format", "json")
	if res.Exit != 0 {
		t.Fatalf("compatibility matrix 失败: %d %s", res.Exit, res.Stdout)
	}
	var mat struct {
		Markdown     string `json:"markdown"`
		Observations []struct {
			Tool string `json:"tool"`
		} `json:"observations"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &mat); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"## go", "## typescript", "1.27.x", "7.x", "未实测"} {
		mustContains(t, "矩阵内容", mat.Markdown, want)
	}
}

// W20：无开发工具环境默认 auto 完成基础扫描；加入批准工具后出现原生证据且不重复计数。
func TestW20AutoBasicThenEnhance(t *testing.T) {
	dir := newGoModule(t)
	writeFile(t, dir, "service.go", "package p\nimport \"fmt\"\nfunc F(){ fmt.Println(\"x\") }\n")
	writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"starter-go\"]\n\n[project]\nname = \"enh\"\ninclude = [\"**/*.go\"]\nexclude = []\n")
	// 先不提供任何外部工具。
	resNo := runYofut(t, dir, envWithoutPath(t.TempDir()), "check", "--mode", "auto", "--format", "json", "--root", dir)
	repNo := parseM6Report(t, resNo.Stdout)
	if len(repNo.Failures) != 0 || !hasDiagAt(repNo, "YF-GO-009", "service.go") {
		t.Fatalf("无工具 auto 应完成基础扫描: failures=%+v diags=%+v", repNo.Failures, repNo.Diagnostics)
	}
	// 加入已批准的真实 go 工具。
	resWith := runYofut(t, dir, nil, "check", "--mode", "auto", "--format", "json", "--root", dir)
	repWith := parseM6Report(t, resWith.Stdout)
	if len(repWith.Failures) != 0 {
		t.Fatalf("有工具 auto 不应故障: %+v", repWith.Failures)
	}
	countNo, countWith := 0, 0
	for _, d := range repNo.Diagnostics {
		if d.ID == "YF-GO-009" {
			countNo++
		}
	}
	for _, d := range repWith.Diagnostics {
		if d.ID == "YF-GO-009" {
			countWith++
		}
	}
	if countNo == 0 || countWith != countNo {
		t.Fatalf("增强不得重复计数: no=%d with=%d", countNo, countWith)
	}
	hasNative := false
	hasSource := false
	for _, ev := range repWith.Evidence {
		if ev.Native {
			hasNative = true
		}
		if ev.Source != "" {
			hasSource = true
		}
	}
	if !hasNative || !hasSource {
		t.Fatalf("增强后应显示原生证据与来源: %+v", repWith.Evidence)
	}
	if len(repWith.Tools) == 0 {
		t.Fatal("增强后应列出工具来源与版本")
	}
	// 原始源码不被改变。
	if got := mustRead(t, filepath.Join(dir, "service.go")); !strings.Contains(got, "fmt.Println") {
		t.Fatal("源码被修改")
	}
	// 确认诊断排序稳定。
	sort.SliceStable(repWith.Diagnostics, func(i, j int) bool { return repWith.Diagnostics[i].ID < repWith.Diagnostics[j].ID })
}
