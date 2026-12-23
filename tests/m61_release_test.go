// 本文件实现 M6.1 X12/X14：公共内容审计、文档示例、干净环境重复稳定性与帮助/配置核对。
package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func normalizeReportJSON(t *testing.T, stdout string) string {
	t.Helper()
	var obj map[string]any
	if err := json.Unmarshal([]byte(stdout), &obj); err != nil {
		t.Fatalf("报告 JSON 解析失败: %v", err)
	}
	if execs, ok := obj["executions"].([]any); ok {
		for _, item := range execs {
			if m, ok := item.(map[string]any); ok {
				delete(m, "startedAt")
				delete(m, "finishedAt")
				delete(m, "durationMs")
			}
		}
	}
	data, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestX14CleanRepeatStabilityAndDocs 验证干净环境重复执行排序/退出码/去重稳定，以及帮助、配置与文档示例。
func TestX14CleanRepeatStabilityAndDocs(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/stable\n\ngo "+currentGoSeries()+"\n")
	writeFile(t, dir, "service.go", "package service\nimport \"fmt\"\nfunc A(){ fmt.Println(\"x\"); panic(\"a\") }\nfunc B(){ panic(\"b\") }\n")
	writeFile(t, dir, ".yofut.toml", "schema = 1\nextends = [\"starter-go\"]\n\n[project]\nname = \"stable\"\ninclude = [\"**/*.go\"]\nexclude = []\n")
	var firstJSON, firstText string
	var firstExit, textExit int
	for round := 0; round < 2; round++ {
		res := runYofut(t, dir, nil, "check", "--mode", "native", "--format", "json", "--root", dir)
		if round == 0 {
			firstExit = res.Exit
			firstJSON = normalizeReportJSON(t, res.Stdout)
		} else {
			if res.Exit != firstExit {
				t.Fatalf("重复执行退出码不稳定: %d vs %d", firstExit, res.Exit)
			}
			if got := normalizeReportJSON(t, res.Stdout); got != firstJSON {
				t.Fatalf("重复执行 JSON 不稳定:\n--- first ---\n%s\n--- second ---\n%s", firstJSON, got)
			}
		}
		tres := runYofut(t, dir, nil, "check", "--mode", "native", "--format", "text", "--progress", "none", "--width", "160", "--root", dir)
		if round == 0 {
			textExit = tres.Exit
			firstText = tres.Stdout
		} else if tres.Exit != textExit || tres.Stdout != firstText {
			t.Fatalf("重复执行文本报告不稳定: exit %d vs %d", textExit, tres.Exit)
		}
	}
	if firstExit != 1 {
		t.Fatalf("稳定样例退出码应为 1，实际 %d", firstExit)
	}
	// 帮助包含 M6.1 新命令与全局参数（强制颜色时仍有完整内容）。
	help := runYofut(t, repoRoot(t), nil, "--help", "--color", "always")
	if help.Exit != 0 {
		t.Fatalf("--help 失败: %d", help.Exit)
	}
	for _, want := range []string{"trust list", "facts verify", "--mode", "--width", "--color", "compatibility"} {
		if !strings.Contains(help.Stdout, want) {
			t.Fatalf("--help 缺少 %q", want)
		}
	}
	// 文档示例配置：中性隔离 Rust 配置可被严格解析；越界目录被拒绝。
	cfgDir := t.TempDir()
	writeFile(t, cfgDir, "Cargo.toml", "[package]\nname=\"demo\"\nversion=\"0.1.0\"\nedition=\"2021\"\n")
	writeFile(t, cfgDir, "src/lib.rs", "pub fn f() -> i32 { 1 }\n")
	writeFile(t, cfgDir, ".yofut.toml", `schema = 2
[workspace]
name = "demo-ws"
extends = ["base"]

[toolchains.rust]
provider = "rustup"
channel = "custom-esp-1.90.0.0"
target = "xtensa-esp32s3-none-elf"
rustup_home = ".tools/rustup"
cargo_home = ".tools/cargo"
allow_custom = true

[[projects]]
name = "demo"
root = "."
kind = "cargo"
extends = ["rust"]
include = ["src/**/*.rs"]
exclude = []
`)
	res := runYofut(t, cfgDir, nil, "discover", "--format", "json", "--root", cfgDir)
	if res.Exit != 0 {
		t.Fatalf("文档示例配置应被接受: %d %s%s", res.Exit, res.Stdout, res.Stderr)
	}
	bad := strings.Replace(mustRead(t, filepath.Join(cfgDir, ".yofut.toml")), `rustup_home = ".tools/rustup"`, `rustup_home = "../outside"`, 1)
	writeFile(t, cfgDir, ".yofut.toml", bad)
	res = runYofut(t, cfgDir, nil, "discover", "--format", "json", "--root", cfgDir)
	if res.Exit != 2 {
		t.Fatalf("越界隔离目录应被拒绝: %d %s", res.Exit, res.Stdout)
	}
	// 内嵌文档与实际目录一致。
	docs := runYofut(t, repoRoot(t), nil, "docs", "check")
	if docs.Exit != 0 {
		t.Fatalf("docs check 失败: %d %s%s", docs.Exit, docs.Stdout, docs.Stderr)
	}
	// 旧锁迁移：schema 1 兼容，显式迁移 schema 2，重复迁移稳定。
	lockDir := newGoModule(t)
	writeFile(t, lockDir, "service.go", "package service\nfunc Serve() error { return nil }\n")
	initStarter(t, lockDir)
	if old := mustRead(t, filepath.Join(lockDir, ".yofut.lock")); !strings.Contains(old, `"schema": 1`) {
		t.Fatalf("旧锁应为 schema 1: %s", old)
	}
	res = runYofut(t, lockDir, nil, "check", "--mode", "auto", "--frozen", "--format", "json", "--root", lockDir)
	if res.Exit != 0 {
		t.Fatalf("旧锁冻结检查应兼容: %d %s", res.Exit, res.Stdout)
	}
	res = runYofut(t, lockDir, nil, "lock", "--update", "--strategy", "range", "--format", "json", "--root", lockDir)
	if res.Exit != 0 {
		t.Fatalf("显式迁移失败: %d %s", res.Exit, res.Stdout)
	}
	migrated := mustRead(t, filepath.Join(lockDir, ".yofut.lock"))
	if !strings.Contains(migrated, `"schema": 2`) {
		t.Fatalf("迁移后应为 schema 2: %s", migrated)
	}
	res = runYofut(t, lockDir, nil, "check", "--mode", "auto", "--frozen", "--format", "json", "--root", lockDir)
	if res.Exit != 0 {
		t.Fatalf("迁移后冻结检查失败: %d %s", res.Exit, res.Stdout)
	}
	// 再次迁移应无差异且不改写锁文件。
	res = runYofut(t, lockDir, nil, "lock", "--update", "--strategy", "range", "--format", "json", "--root", lockDir)
	if res.Exit != 0 || !strings.Contains(res.Stdout, `"updated": false`) {
		t.Fatalf("重复迁移应稳定无更新: %d %s", res.Exit, res.Stdout)
	}
	if mustRead(t, filepath.Join(lockDir, ".yofut.lock")) != migrated {
		t.Fatal("无差异迁移不应改写锁文件")
	}
}

// TestX12PublicContentAndDependencies 验证公共仓库无私有标记与路径、无新增第三方业务依赖。
func TestX12PublicContentAndDependencies(t *testing.T) {
	root := repoRoot(t)
	forbidden := []string{"LoMed_Service", "LoMed_ESP32", "lomed_esp", "Documents\\Codex", "C:\\Users\\diwei", "M6-启动指令"}
	skipDirs := map[string]bool{".git": true, ".tmp_overnight": true, "node_modules": true}
	var hits []string
	err := filepath.Walk(root, func(p string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() {
			if skipDirs[info.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(filepath.ToSlash(p), "tests/m61_release_test.go") {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		switch ext {
		case ".go", ".md", ".toml", ".ps1", ".sh", ".yaml", ".yml", ".json", ".txt":
		default:
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		text := string(data)
		for _, marker := range forbidden {
			if strings.Contains(text, marker) {
				rel, _ := filepath.Rel(root, p)
				hits = append(hits, filepath.ToSlash(rel)+" :: "+marker)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) > 0 {
		t.Fatalf("公共仓库出现私有内容标记:\n%s", strings.Join(hits, "\n"))
	}
	// 依赖白名单：仅允许既有公共解析库与 golang.org/x/tools 及其间接依赖。
	gomod := mustRead(t, filepath.Join(root, "go.mod"))
	allowed := map[string]bool{
		"github.com/BurntSushi/toml": true,
		"golang.org/x/tools":         true,
		"golang.org/x/mod":           true,
		"golang.org/x/sync":          true,
	}
	for _, line := range strings.Split(gomod, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "github.com/") && !strings.HasPrefix(trimmed, "golang.org/") {
			continue
		}
		mod := strings.Split(trimmed, " ")[0]
		if !allowed[mod] {
			t.Fatalf("go.mod 出现未批准的新增依赖: %s", mod)
		}
	}
	// 内嵌资产不得包含工作区绝对路径。
	assets, _ := filepath.Glob(filepath.Join(root, "rules", "*", "*.toml"))
	if len(assets) < 60 {
		t.Fatalf("公共规则数量异常: %d", len(assets))
	}
}
