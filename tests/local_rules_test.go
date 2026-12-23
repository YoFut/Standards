// 本文件实现 M1.5 本地规则加载、隔离与锁定验收 L01–L06。
package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// localRuleTOML 生成合成本地规则 TOML 文本。
func localRuleTOML(id, severity, check, title, reason, remedy, positive, negative string, symbols []string) string {
	sym := "[\"" + strings.Join(symbols, `", "`) + "\"]"
	return `schema = 1
id = "` + id + `"
title = "` + title + `"
languages = ["go"]
severity = "` + severity + `"
status = "implemented"
scope = "production"
engine = "go.types"
check = "` + check + `"
reason = "` + reason + `"
remedy = "` + remedy + `"
boundary = "合成本地规则边界"
positive = "` + positive + `"
negative = "` + negative + `"

[params]
symbols = ` + sym + `
`
}

// writeSyntheticLocalProject 创建含合成本地规则、预设、夹具与业务源码的项目。
func writeSyntheticLocalProject(t *testing.T, dir, severity, marker string) {
	t.Helper()
	writeFile(t, dir, "service.go", "package service\n\nfunc Run() {}\n")
	writeFile(t, dir, ".yofut.toml", `schema = 1
extends = ["demo/service"]

[project]
name = "demo"
include = ["**/*.go"]
exclude = ["vendor/**"]

[policy]
directories = [".yofut"]
`)
	rule := localRuleTOML("EX-API-001", severity, "local.go.deny-call",
		"合成本地规则 "+marker, "合成原因 "+marker, "合成修复",
		"fixtures/EX-API-001/hit", "fixtures/EX-API-001/pass", []string{"fmt.Println"})
	writeFile(t, dir, ".yofut/rules/api/EX-API-001.toml", rule)
	writeFile(t, dir, ".yofut/fixtures/EX-API-001/hit/service.go", "package service\n\nimport \"fmt\"\n\nfunc Hit() { fmt.Println(\""+marker+"\") }\n")
	writeFile(t, dir, ".yofut/fixtures/EX-API-001/pass/service.go", "package service\n\nfunc Pass() {}\n")
	writeFile(t, dir, ".yofut/profiles/demo/service.toml", `schema = 1
name = "demo/service"
extends = ["starter-go"]
rules = ["EX-API-001"]
release = false
`)
}

// updateLockOK 显式生成或更新锁文件并断言成功。
func updateLockOK(t *testing.T, dir string) runResult {
	t.Helper()
	res := runYofut(t, dir, nil, "lock", "--update", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("lock --update 失败: exit=%d stdout=%s stderr=%s", res.Exit, res.Stdout, res.Stderr)
	}
	return res
}

// rulesJSON 解析 rules --format json 输出。
type rulesJSON struct {
	Rules []struct {
		ID     string `json:"id"`
		Source string `json:"source"`
		Preset string `json:"preset"`
	} `json:"rules"`
}

// runRulesJSON 执行 rules 并解析 JSON。
func runRulesJSON(t *testing.T, dir string) (rulesJSON, runResult) {
	t.Helper()
	res := runYofut(t, dir, nil, "rules", "--root", dir, "--format", "json")
	var out rulesJSON
	if res.Exit == 0 {
		if err := json.Unmarshal([]byte(res.Stdout), &out); err != nil {
			t.Fatalf("rules JSON 解析失败: %v\n%s", err, res.Stdout)
		}
	}
	return out, res
}

// TestL01LocalLoadingIsolation 验证未配置不加载、显式加载仅影响当前工作根。
func TestL01LocalLoadingIsolation(t *testing.T) {
	// 未声明 policy 时即使存在 .yofut 也不读取。
	dir := newGoModule(t)
	writeSyntheticLocalProject(t, dir, "error", "MARK_L01")
	writeFile(t, dir, ".yofut.toml", `schema = 1
extends = ["starter-go"]

[project]
name = "demo"
include = ["**/*.go"]
exclude = ["vendor/**"]
`)
	rules, res := runRulesJSON(t, dir)
	if res.Exit != 0 {
		t.Fatalf("未启用 policy 的 rules 应成功: exit=%d %s%s", res.Exit, res.Stdout, res.Stderr)
	}
	if len(rules.Rules) != 2 {
		t.Fatalf("未声明 policy 时仅应列出 starter-go 2 条规则，实际 %d", len(rules.Rules))
	}
	for _, r := range rules.Rules {
		if strings.HasPrefix(r.ID, "EX-") {
			t.Fatalf("未声明 policy 不应加载本地规则: %+v", r)
		}
	}

	// 第二个工作根无配置：默认列出 62 条公共规则。
	empty := t.TempDir()
	writeSyntheticLocalProject(t, empty, "error", "MARK_IGNORED")
	if err := os.Remove(filepath.Join(empty, ".yofut.toml")); err != nil {
		t.Fatal(err)
	}
	pub, res := runRulesJSON(t, empty)
	if res.Exit != 0 {
		t.Fatalf("默认 rules 应成功: exit=%d", res.Exit)
	}
	if len(pub.Rules) != 62 {
		t.Fatalf("默认公共规则应为 62 条，实际 %d", len(pub.Rules))
	}

	// 显式加载合成项目：仅增加本地规则并保留来源信息。
	projectA := t.TempDir()
	writeSyntheticLocalProject(t, projectA, "error", "MARK_L01")
	ra, res := runRulesJSON(t, projectA)
	if res.Exit != 0 {
		t.Fatalf("项目A rules 应成功: exit=%d %s%s", res.Exit, res.Stdout, res.Stderr)
	}
	if len(ra.Rules) != 3 {
		t.Fatalf("项目A 应列出 starter-go 2 条 + 本地 1 条，实际 %d: %+v", len(ra.Rules), ra.Rules)
	}
	found := false
	for _, r := range ra.Rules {
		if r.ID == "EX-API-001" {
			found = true
			if r.Source != ".yofut" {
				t.Fatalf("本地规则来源应为 .yofut，实际 %q", r.Source)
			}
			mustContains(t, "本地规则预设来源", r.Preset, "demo/service")
		}
	}
	if !found {
		t.Fatal("项目A 未列出本地规则 EX-API-001")
	}

	// 第二个工作根不受项目A加载影响。
	projectB := t.TempDir()
	writeFile(t, projectB, "service.go", "package service\n")
	writeFile(t, projectB, ".yofut.toml", `schema = 1
extends = ["starter-go"]

[project]
name = "demo-b"
include = ["**/*.go"]
exclude = ["vendor/**"]
`)
	rb, res := runRulesJSON(t, projectB)
	if res.Exit != 0 {
		t.Fatalf("项目B rules 应成功: exit=%d", res.Exit)
	}
	if len(rb.Rules) != 2 {
		t.Fatalf("项目B 应仍为 2 条公共规则，实际 %d", len(rb.Rules))
	}
	// 再次读取项目A仍保持 3 条。
	ra2, res := runRulesJSON(t, projectA)
	if res.Exit != 0 || len(ra2.Rules) != 3 {
		t.Fatalf("重复读取项目A应保持 3 条: exit=%d rules=%d", res.Exit, len(ra2.Rules))
	}
}

// TestL02LocalPresetInheritanceAndConflicts 验证来源追踪、继承、冲突、降级与发布资格拒绝。
func TestL02LocalPresetInheritanceAndConflicts(t *testing.T) {
	t.Run("来源追踪与explain夹具", func(t *testing.T) {
		dir := t.TempDir()
		writeSyntheticLocalProject(t, dir, "error", "MARK_L02")
		updateLockOK(t, dir)
		res := runYofut(t, dir, nil, "explain", "EX-API-001", "--root", dir)
		if res.Exit != 0 {
			t.Fatalf("explain 本地规则失败: exit=%d stdout=%s stderr=%s", res.Exit, res.Stdout, res.Stderr)
		}
		mustContains(t, "本地规则来源", res.Stdout, "来源: .yofut")
		mustContains(t, "本地规则夹具", res.Stdout, "MARK_L02")
	})

	t.Run("继承循环", func(t *testing.T) {
		dir := t.TempDir()
		writeSyntheticLocalProject(t, dir, "error", "MARK")
		writeFile(t, dir, ".yofut/profiles/demo/loop-a.toml", "schema = 1\nname = \"demo/loop-a\"\nextends = [\"demo/loop-b\"]\nrules = []\nrelease = false\n")
		writeFile(t, dir, ".yofut/profiles/demo/loop-b.toml", "schema = 1\nname = \"demo/loop-b\"\nextends = [\"demo/loop-a\"]\nrules = []\nrelease = false\n")
		writeFile(t, dir, ".yofut.toml", strings.Replace(mustRead(t, filepath.Join(dir, ".yofut.toml")), `extends = ["demo/service"]`, `extends = ["demo/loop-a"]`, 1))
		res := runYofut(t, dir, nil, "rules", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("继承循环应返回 2，实际 %d %s%s", res.Exit, res.Stdout, res.Stderr)
		}
		mustContains(t, "继承循环消息", res.Stdout+res.Stderr, "继承环")
	})

	t.Run("伪造YF编号与重复ID检查ID", func(t *testing.T) {
		dir := t.TempDir()
		writeSyntheticLocalProject(t, dir, "error", "MARK")
		// 伪造 YF 前缀。
		writeFile(t, dir, ".yofut/rules/go/YF-FAKE-001.toml", localRuleTOML("YF-FAKE-001", "error", "local.fake.yf", "x", "x", "x", "fixtures/EX-API-001/hit", "fixtures/EX-API-001/pass", []string{"fmt.Println"}))
		res := runYofut(t, dir, nil, "rules", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("伪造 YF 编号应返回 2，实际 %d", res.Exit)
		}
		mustContains(t, "伪造YF消息", res.Stdout+res.Stderr, "YF")
		if err := os.Remove(filepath.Join(dir, ".yofut/rules/go/YF-FAKE-001.toml")); err != nil {
			t.Fatal(err)
		}
		// 重复检查器 ID。
		writeFile(t, dir, ".yofut/rules/api/EX-API-002.toml", localRuleTOML("EX-API-002", "error", "local.go.deny-call", "x", "x", "x", "fixtures/EX-API-001/hit", "fixtures/EX-API-001/pass", []string{"fmt.Printf"}))
		res = runYofut(t, dir, nil, "rules", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("重复检查器 ID 应返回 2，实际 %d", res.Exit)
		}
		mustContains(t, "重复检查器消息", res.Stdout+res.Stderr, "重复检查器 ID")
		if err := os.Remove(filepath.Join(dir, ".yofut/rules/api/EX-API-002.toml")); err != nil {
			t.Fatal(err)
		}
		// 重复规则 ID（不同本地目录同名文件）。
		writeFile(t, dir, ".yofut-extra/rules/api/EX-API-001.toml", localRuleTOML("EX-API-001", "error", "local.other.check", "x", "x", "x", "fixtures/EX-API-001/hit", "fixtures/EX-API-001/pass", []string{"fmt.Println"}))
		writeFile(t, dir, ".yofut/fixtures/EX-API-001/hit/x.txt", "x")
		writeFile(t, dir, ".yofut-extra/fixtures/EX-API-001/hit/x.txt", "x")
		writeFile(t, dir, ".yofut-extra/fixtures/EX-API-001/pass/x.txt", "x")
		writeFile(t, dir, ".yofut/profiles/demo/service.toml", `schema = 1
name = "demo/service"
extends = ["starter-go"]
rules = ["EX-API-001"]
release = false
`)
		writeFile(t, dir, ".yofut.toml", `schema = 1
extends = ["demo/service"]

[project]
name = "demo"
include = ["**/*.go"]
exclude = []

[policy]
directories = [".yofut", ".yofut-extra"]
`)
		res = runYofut(t, dir, nil, "rules", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("跨目录重复规则 ID 应返回 2，实际 %d", res.Exit)
		}
		mustContains(t, "重复规则消息", res.Stdout+res.Stderr, "重复规则 ID")
	})

	t.Run("配置降级与发布资格冒用", func(t *testing.T) {
		dir := t.TempDir()
		writeSyntheticLocalProject(t, dir, "error", "MARK")
		cfgPath := filepath.Join(dir, ".yofut.toml")
		writeFile(t, dir, ".yofut.toml", mustRead(t, cfgPath)+"\n[rules]\n\"YF-GO-001\" = \"warn\"\n")
		res := runYofut(t, dir, nil, "check", "--format", "json", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("降级公共强制规则应返回 2，实际 %d", res.Exit)
		}
		rep := decodeReport(t, res.Stdout)
		mustContains(t, "降级消息", failureText(rep), "降级")

		// 恢复配置后测试本地预设冒用发布资格。
		writeSyntheticLocalProject(t, dir, "error", "MARK")
		writeFile(t, dir, ".yofut/profiles/demo/service.toml", `schema = 1
name = "demo/service"
extends = ["starter-go"]
rules = ["EX-API-001"]
release = true
`)
		res = runYofut(t, dir, nil, "rules", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("本地预设提升发布资格应返回 2，实际 %d %s%s", res.Exit, res.Stdout, res.Stderr)
		}
		mustContains(t, "发布资格消息", res.Stdout+res.Stderr, "不得提升发布资格")
	})
}

// mustRead 读取文件内容，失败时终止测试。
func mustRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// createDirLink 创建符号链接，Windows 不可用时回退为目录 junction。
func createDirLink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err == nil {
		return
	}
	if runtime.GOOS == "windows" {
		cmd := exec.Command("cmd", "/C", "mklink", "/J", link, target)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("创建链接失败: %v %s", err, out)
		}
		return
	}
	t.Fatalf("创建链接失败")
}

// TestL03LocalPathAndCommandSafety 验证路径越界、重叠、链接、空目录、未知字段与命令注入拒绝。
func TestL03LocalPathAndCommandSafety(t *testing.T) {
	writeBadConfig := func(t *testing.T, dirsTOML string) runResult {
		t.Helper()
		dir := t.TempDir()
		writeFile(t, dir, "service.go", "package service\n")
		writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"starter-go\"]\n\n[project]\nname = \"demo\"\ninclude = [\"**/*.go\"]\nexclude = []\n\n[policy]\ndirectories = "+dirsTOML+"\n")
		return runYofut(t, dir, nil, "rules", "--root", dir)
	}
	badCases := map[string]string{
		"上级越界":      `["../outside"]`,
		"绝对路径":      `["/etc/yofut"]`,
		"Windows盘符": `["C:/yofut"]`,
		"UNC路径":     `["\\\\server\\share\\yofut"]`,
		"项目根":       `["."]`,
		"反斜杠":       `[".yofut\\rules"]`,
	}
	for name, toml := range badCases {
		t.Run(name, func(t *testing.T) {
			res := writeBadConfig(t, toml)
			if res.Exit != 2 {
				t.Fatalf("%s 应返回 2，实际 %d 输出: %s%s", name, res.Exit, res.Stdout, res.Stderr)
			}
		})
	}

	t.Run("重叠与重复目录", func(t *testing.T) {
		for _, toml := range []string{`[".yofut", ".yofut"]`, `[".yofut", ".yofut/rules"]`} {
			res := writeBadConfig(t, toml)
			if res.Exit != 2 {
				t.Fatalf("重叠目录 %s 应返回 2，实际 %d", toml, res.Exit)
			}
			if res.Exit == 0 {
				mustContains(t, "重叠消息", res.Stdout+res.Stderr, "重叠")
			}
		}
	})

	t.Run("缺失与空目录", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"starter-go\"]\n\n[project]\nname = \"demo\"\ninclude = [\"**/*.go\"]\nexclude = []\n\n[policy]\ndirectories = [\".yofut\"]\n")
		res := runYofut(t, dir, nil, "rules", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("缺失策略目录应返回 2，实际 %d", res.Exit)
		}
		if err := os.MkdirAll(filepath.Join(dir, ".yofut/rules"), 0o755); err != nil {
			t.Fatal(err)
		}
		res = runYofut(t, dir, nil, "rules", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("空策略目录应返回 2，实际 %d", res.Exit)
		}
		mustContains(t, "空目录消息", res.Stdout+res.Stderr, "无有效规则")
	})

	t.Run("符号链接与junction绕过", func(t *testing.T) {
		dir := t.TempDir()
		outside := t.TempDir()
		writeFile(t, outside, "rules/api/EX-API-001.toml", localRuleTOML("EX-API-001", "error", "local.go.deny-call", "x", "x", "x", "fixtures/EX-API-001/hit", "fixtures/EX-API-001/pass", []string{"fmt.Println"}))
		writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"starter-go\"]\n\n[project]\nname = \"demo\"\ninclude = [\"**/*.go\"]\nexclude = []\n\n[policy]\ndirectories = [\".yofut\"]\n")
		if err := os.MkdirAll(filepath.Join(dir, ".yofut"), 0o755); err != nil {
			t.Fatal(err)
		}
		createDirLink(t, outside, filepath.Join(dir, ".yofut", "linked"))
		res := runYofut(t, dir, nil, "rules", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("策略目录含链接应返回 2，实际 %d %s%s", res.Exit, res.Stdout, res.Stderr)
		}
		mustContains(t, "链接消息", res.Stdout+res.Stderr, "链接")
	})

	t.Run("未知字段与命令注入拒绝", func(t *testing.T) {
		dir := t.TempDir()
		writeSyntheticLocalProject(t, dir, "error", "MARK")
		cfgPath := filepath.Join(dir, ".yofut.toml")
		writeFile(t, dir, ".yofut.toml", mustRead(t, cfgPath)+"\n[policy.extra]\ncommand = \"echo pwned\"\n")
		res := runYofut(t, dir, nil, "rules", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("policy 未知字段应返回 2，实际 %d", res.Exit)
		}
		writeSyntheticLocalProject(t, dir, "error", "MARK")
		sentinel := filepath.Join(dir, "pwned.txt")
		rulePath := filepath.Join(dir, ".yofut/rules/api/EX-API-001.toml")
		content := strings.Replace(mustRead(t, rulePath), "engine = \"go.types\"", "engine = \"shell.exec\"\ncommand = \"touch pwned.txt\"", 1)
		writeFile(t, dir, ".yofut/rules/api/EX-API-001.toml", content)
		res = runYofut(t, dir, nil, "rules", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("未知引擎与命令字段应返回 2，实际 %d", res.Exit)
		}
		if _, err := os.Stat(sentinel); err == nil {
			t.Fatal("配置声明不得启动外部程序")
		}
	})
}

// TestL04LocalLockLifecycle 验证本地规则/预设/夹具变更、移除 policy 的冻结失败与显式更新。
func TestL04LocalLockLifecycle(t *testing.T) {
	dir := newGoModule(t)
	writeSyntheticLocalProject(t, dir, "error", "MARK_L04")
	writeFile(t, dir, ".yofut/profiles/demo/extra.toml", `schema = 1
name = "demo/extra"
extends = ["starter-go"]
rules = ["EX-API-001"]
release = false
`)
	updateLockOK(t, dir)
	res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("初始冻结检查应成功，实际 %d\n%s", res.Exit, res.Stdout)
	}

	lockPath := filepath.Join(dir, ".yofut.lock")
	lockBefore, _ := os.ReadFile(lockPath)
	if !strings.Contains(string(lockBefore), `"localSources"`) {
		t.Fatal("启用本地规则后锁文件应包含 localSources 摘要")
	}
	if !strings.Contains(string(lockBefore), `"adaptersDigest"`) {
		t.Fatal("启用本地规则后锁文件应包含 adaptersDigest")
	}

	// 改动本地规则文件：冻结失败且不自动更新锁。
	rulePath := filepath.Join(dir, ".yofut/rules/api/EX-API-001.toml")
	writeFile(t, dir, ".yofut/rules/api/EX-API-001.toml", mustRead(t, rulePath)+"\n# 合成改动\n")
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("本地规则改动后冻结检查应返回 2，实际 %d", res.Exit)
	}
	rep := decodeReport(t, res.Stdout)
	mustContains(t, "规则漂移消息", failureText(rep), "规则摘要漂移")
	mustContains(t, "更新提示", failureText(rep), "lock --update")
	lockAfter, _ := os.ReadFile(lockPath)
	if string(lockBefore) != string(lockAfter) {
		t.Fatal("普通冻结检查不得自动更新锁文件")
	}
	mustContains(t, "显式更新差异", updateLockOK(t, dir).Stdout, "规则摘要漂移")

	// 删除未引用预设：预设摘要漂移。
	if err := os.Remove(filepath.Join(dir, ".yofut/profiles/demo/extra.toml")); err != nil {
		t.Fatal(err)
	}
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("删除预设后冻结检查应返回 2，实际 %d", res.Exit)
	}
	rep = decodeReport(t, res.Stdout)
	mustContains(t, "预设漂移消息", failureText(rep), "预设摘要漂移")
	updateLockOK(t, dir)

	// 修改夹具：夹具摘要漂移。
	writeFile(t, dir, ".yofut/fixtures/EX-API-001/hit/extra.txt", "changed")
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("夹具改动后冻结检查应返回 2，实际 %d", res.Exit)
	}
	rep = decodeReport(t, res.Stdout)
	mustContains(t, "夹具漂移消息", failureText(rep), "夹具摘要漂移")
	updateLockOK(t, dir)

	// 移除 policy 描述：配置与本地来源移除均触发冻结失败。
	writeFile(t, dir, ".yofut.toml", `schema = 1
extends = ["starter-go"]

[project]
name = "demo"
include = ["**/*.go"]
exclude = ["vendor/**"]
`)
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("移除 policy 后冻结检查应返回 2，实际 %d", res.Exit)
	}
	rep = decodeReport(t, res.Stdout)
	combined := failureText(rep)
	if !strings.Contains(combined, "漂移") || !strings.Contains(combined, "lock --update") {
		t.Fatalf("移除 policy 应报告漂移并提示显式更新: %s", combined)
	}

	// 旧锁兼容：未启用本地规则时不含扩展字段。
	fresh := newGoModule(t)
	writeFile(t, fresh, "service.go", "package service\n")
	initStarter(t, fresh)
	legacyLock := mustRead(t, filepath.Join(fresh, ".yofut.lock"))
	if strings.Contains(legacyLock, "localSources") || strings.Contains(legacyLock, "adaptersDigest") {
		t.Fatal("未启用本地规则时锁文件必须保持旧格式兼容")
	}
	res = runYofut(t, fresh, nil, "check", "--ci", "--frozen", "--format", "json", "--root", fresh)
	if res.Exit != 0 {
		t.Fatalf("旧格式锁冻结检查应成功，实际 %d", res.Exit)
	}
}

// TestL05LocalExecutionAndCapability 验证合成执行器 error/warn 退出码与缺失能力故障。
func TestL05LocalExecutionAndCapability(t *testing.T) {
	dir := newGoModule(t)
	writeSyntheticLocalProject(t, dir, "error", "MARK_L05")
	writeFile(t, dir, "service.go", "package service\n\nimport \"fmt\"\n\nfunc Run() { fmt.Println(\"hit\") }\n")
	updateLockOK(t, dir)
	res := runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 1 {
		t.Fatalf("本地 error 规则命中应返回 1，实际 %d\n%s", res.Exit, res.Stdout)
	}
	rep := decodeReport(t, res.Stdout)
	found := false
	for _, d := range rep.Diagnostics {
		if d.ID == "EX-API-001" {
			found = true
			if d.Severity != "error" {
				t.Fatalf("本地 error 规则诊断级别应为 error，实际 %s", d.Severity)
			}
		}
	}
	if !found {
		t.Fatalf("应命中本地规则 EX-API-001: %+v", rep.Diagnostics)
	}

	// 调整为 warn：重新锁定后命中仅返回 0。
	rulePath := filepath.Join(dir, ".yofut/rules/api/EX-API-001.toml")
	ruleContent := mustRead(t, rulePath)
	writeFile(t, dir, ".yofut/rules/api/EX-API-001.toml", strings.Replace(ruleContent, `severity = "error"`, `severity = "warn"`, 1))
	updateLockOK(t, dir)
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("本地 warn 规则命中应返回 0，实际 %d\n%s", res.Exit, res.Stdout)
	}
	rep = decodeReport(t, res.Stdout)
	if rep.Summary.Warn == 0 {
		t.Fatalf("warn 命中应计入摘要: %+v", rep.Summary)
	}

	// 缺失必需执行能力：声明 implemented 但检查器未登记，应 unsupported 并返回 2，不退回纯公共模式。
	writeFile(t, dir, ".yofut/rules/api/EX-API-002.toml", localRuleTOML("EX-API-002", "error", "local.missing-capability", "缺失能力", "合成", "合成", "fixtures/EX-API-001/hit", "fixtures/EX-API-001/pass", []string{"fmt.Println"}))
	writeFile(t, dir, ".yofut/profiles/demo/service.toml", `schema = 1
name = "demo/service"
extends = ["starter-go"]
rules = ["EX-API-001", "EX-API-002"]
release = false
`)
	updateLockOK(t, dir)
	res = runYofut(t, dir, nil, "check", "--ci", "--frozen", "--format", "json", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("缺失必需执行能力应返回 2，实际 %d\n%s", res.Exit, res.Stdout)
	}
	rep = decodeReport(t, res.Stdout)
	hasUnsupported := false
	for _, c := range rep.Coverage {
		if c.ID == "EX-API-002" && c.State == "unsupported" {
			hasUnsupported = true
		}
		if c.ID == "EX-API-002" && c.State == "passed" {
			t.Fatal("缺失执行能力不得虚假通过")
		}
	}
	if !hasUnsupported {
		t.Fatalf("缺失能力应标记 unsupported: %+v", rep.Coverage)
	}
	mustContains(t, "缺失能力原因", failureText(rep), "未登记可信执行器")
}

// TestL06PublicPrivateIsolation 验证合成私有标记不进入公共文档、内嵌资源与二进制。
func TestL06PublicPrivateIsolation(t *testing.T) {
	const marker = "SYNTHETIC_PRIVATE_MARKER_L06_9Q7Z"
	dir := t.TempDir()
	writeSyntheticLocalProject(t, dir, "error", marker)
	updateLockOK(t, dir)

	// 公共 docs generate 只取内嵌公共规则，不包含本地规则与标记。
	docsRoot := t.TempDir()
	res := runYofut(t, docsRoot, nil, "docs", "generate", "--root", docsRoot)
	if res.Exit != 0 {
		t.Fatalf("docs generate 失败: %d %s", res.Exit, res.Stderr)
	}
	doc := mustRead(t, filepath.Join(docsRoot, "docs", "rules.generated.md"))
	if strings.Contains(doc, marker) || strings.Contains(doc, "EX-API-001") {
		t.Fatal("公共文档不得包含本地规则或合成私有标记")
	}

	// 在包含本地规则的项目根执行 docs generate 仍只生成公共内容。
	res = runYofut(t, dir, nil, "docs", "generate", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("项目内 docs generate 失败: %d %s", res.Exit, res.Stderr)
	}
	projectDoc := mustRead(t, filepath.Join(dir, "docs", "rules.generated.md"))
	if strings.Contains(projectDoc, marker) || strings.Contains(projectDoc, "EX-API-001") {
		t.Fatal("项目根生成的公共规则页不得混入本地规则")
	}

	// 编译产物不得包含合成私有标记。
	binData, err := os.ReadFile(yofutBin(t))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(binData), marker) {
		t.Fatal("公共二进制不得内嵌本地规则合成标记")
	}
	// 仓库公共生成文档不得包含标记或本地规则前缀。
	repoDoc := mustRead(t, filepath.Join(repoRoot(t), "docs", "rules.generated.md"))
	if strings.Contains(repoDoc, marker) || strings.Contains(repoDoc, "EX-API-001") {
		t.Fatal("仓库公共规则参考页不得包含本地规则")
	}
}
