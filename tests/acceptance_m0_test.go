// 本文件实现 M0 验收 A01、A02、A03。
package tests

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	standards "github.com/YoFut/Standards"
	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/runner"
)

// TestA01RuleCatalogValidation 验证正常规则目录完整可查，坏规则与继承环返回明确错误。
func TestA01RuleCatalogValidation(t *testing.T) {
	cat, err := catalog.Load(standards.Assets)
	if err != nil {
		t.Fatalf("内嵌规则目录加载失败: %v", err)
	}
	if len(cat.Rules) != 62 {
		t.Fatalf("规则总数应为 62，实际 %d", len(cat.Rules))
	}
	// 验证目录、实现注册、夹具与生成文档一致，并保留初始规则。
	for _, required := range []string{"YF-GO-001", "YF-GO-009"} {
		if _, ok := cat.RuleByID(required); !ok {
			t.Fatalf("初始规则 %s 缺失", required)
		}
	}
	for _, id := range cat.RuleOrder {
		r, ok := cat.RuleByID(id)
		if !ok || r.ID != id {
			t.Fatalf("规则 %s 无法逐条查询", id)
		}
		if r.Status != "implemented" && r.Status != "partial" {
			t.Fatalf("公共规则 %s 尚未实现: %s", id, r.Status)
		}
		if r.Status == "partial" && len(r.Uncovered) == 0 {
			t.Fatalf("partial 规则 %s 必须列出未覆盖条件", id)
		}
		if !runner.CheckImplemented(r.Check) || !catalog.EngineImplemented(r.Engine) {
			t.Fatalf("规则 %s 缺少可信执行器: engine=%s check=%s", id, r.Engine, r.Check)
		}
		for _, dir := range []string{r.Positive, r.Negative} {
			files, ferr := cat.RuleFixtureFiles(r, dir)
			if ferr != nil || len(files) == 0 {
				t.Fatalf("规则 %s 夹具 %s 不可读取: %v", id, dir, ferr)
			}
		}
	}
	docs := cat.RenderDocs()
	if !strings.Contains(docs, "- 规则总数：62") {
		t.Fatal("生成文档索引总数与目录不一致")
	}
	root := repoRoot(t)

	t.Run("重复ID", func(t *testing.T) {
		dir := t.TempDir()
		copyTree(t, filepath.Join(root, "rules"), filepath.Join(dir, "rules"))
		copyTree(t, filepath.Join(root, "presets"), filepath.Join(dir, "presets"))
		copyTree(t, filepath.Join(root, "fixtures"), filepath.Join(dir, "fixtures"))
		src, err := os.ReadFile(filepath.Join(root, "rules", "go", "YF-GO-009.toml"))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, dir, "rules/db/YF-GO-009.toml", string(src))
		_, err = catalog.Load(os.DirFS(dir))
		if err == nil {
			t.Fatal("重复规则 ID 应加载失败")
		}
		mustContains(t, "重复ID错误", err.Error(), "重复规则 ID")
		mustContains(t, "重复ID错误", err.Error(), "rules/")
	})

	t.Run("未知字段", func(t *testing.T) {
		dir := t.TempDir()
		copyTree(t, filepath.Join(root, "rules"), filepath.Join(dir, "rules"))
		copyTree(t, filepath.Join(root, "presets"), filepath.Join(dir, "presets"))
		copyTree(t, filepath.Join(root, "fixtures"), filepath.Join(dir, "fixtures"))
		src, err := os.ReadFile(filepath.Join(root, "rules", "go", "YF-GO-002.toml"))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, dir, "rules/go/YF-GO-002.toml", string(src)+"\nextra_field = true\n")
		_, err = catalog.Load(os.DirFS(dir))
		if err == nil {
			t.Fatal("未知字段应加载失败")
		}
		mustContains(t, "未知字段错误", err.Error(), "未知字段")
		mustContains(t, "未知字段错误", err.Error(), "rules/go/YF-GO-002.toml:")
		mustContains(t, "未知字段错误", err.Error(), "extra_field")
	})

	t.Run("错误等级", func(t *testing.T) {
		dir := t.TempDir()
		copyTree(t, filepath.Join(root, "rules"), filepath.Join(dir, "rules"))
		copyTree(t, filepath.Join(root, "presets"), filepath.Join(dir, "presets"))
		copyTree(t, filepath.Join(root, "fixtures"), filepath.Join(dir, "fixtures"))
		src, err := os.ReadFile(filepath.Join(root, "rules", "go", "YF-GO-002.toml"))
		if err != nil {
			t.Fatal(err)
		}
		bad := strings.Replace(string(src), `severity = "error"`, `severity = "warning"`, 1)
		writeFile(t, dir, "rules/go/YF-GO-002.toml", bad)
		_, err = catalog.Load(os.DirFS(dir))
		if err == nil {
			t.Fatal("错误等级应加载失败")
		}
		mustContains(t, "错误等级消息", err.Error(), "severity")
		mustContains(t, "错误等级消息", err.Error(), "warning")
		mustContains(t, "错误等级消息", err.Error(), "rules/go/YF-GO-002.toml")
	})

	t.Run("继承环", func(t *testing.T) {
		dir := t.TempDir()
		copyTree(t, filepath.Join(root, "rules"), filepath.Join(dir, "rules"))
		copyTree(t, filepath.Join(root, "presets"), filepath.Join(dir, "presets"))
		copyTree(t, filepath.Join(root, "fixtures"), filepath.Join(dir, "fixtures"))
		writeFile(t, dir, "presets/cycle-a.toml", "schema = 1\nname = \"cycle-a\"\nextends = [\"cycle-b\"]\nrules = []\nrelease = true\n")
		writeFile(t, dir, "presets/cycle-b.toml", "schema = 1\nname = \"cycle-b\"\nextends = [\"cycle-a\"]\nrules = []\nrelease = true\n")
		_, err := catalog.Load(os.DirFS(dir))
		if err == nil {
			t.Fatal("继承环应加载失败")
		}
		mustContains(t, "继承环消息", err.Error(), "继承环")
		mustContains(t, "继承环消息", err.Error(), "cycle-a")
		mustContains(t, "继承环消息", err.Error(), "presets/")
	})

	t.Run("坏项目配置返回2", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, ".yofut.toml", "schema = 1\nunknown_key = 1\n")
		res := runYofut(t, dir, nil, "rules", "--root", dir)
		if res.Exit != 2 {
			t.Fatalf("坏配置应返回 2，实际 %d，输出: %s%s", res.Exit, res.Stdout, res.Stderr)
		}
		mustContains(t, "坏配置输出", res.Stdout+res.Stderr, "未知字段")
	})
}

// TestA02EmbeddedCatalogOutsideRepo 验证二进制位于中文目录且项目目录外仍可读取内嵌规则。
func TestA02EmbeddedCatalogOutsideRepo(t *testing.T) {
	cnDir := filepath.Join(t.TempDir(), "中文 路径项目")
	if err := os.MkdirAll(cnDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 将二进制复制到中文路径，验证自身路径与工作目录都无关源码目录。
	binData, err := os.ReadFile(yofutBin(t))
	if err != nil {
		t.Fatal(err)
	}
	binName := "yofut"
	if strings.HasSuffix(yofutBin(t), ".exe") {
		binName += ".exe"
	}
	copied := filepath.Join(cnDir, binName)
	if err := os.WriteFile(copied, binData, 0o755); err != nil {
		t.Fatal(err)
	}
	res := runBinary(t, copied, cnDir, nil, "rules", "--root", cnDir)
	if res.Exit != 0 {
		t.Fatalf("项目目录外 rules 应成功: exit=%d stdout=%s stderr=%s", res.Exit, res.Stdout, res.Stderr)
	}
	mustContains(t, "rules 输出", res.Stdout, "YF-GO-009")
	mustContains(t, "rules 输出", res.Stdout, "YF-BASE-001")

	res = runBinary(t, copied, cnDir, nil, "explain", "YF-GO-009", "--root", cnDir)
	if res.Exit != 0 {
		t.Fatalf("项目目录外 explain 应成功: exit=%d stdout=%s stderr=%s", res.Exit, res.Stdout, res.Stderr)
	}
	mustContains(t, "explain 输出", res.Stdout, "直接打印绕过统一日志处理")
	mustContains(t, "explain 输出", res.Stdout, "改用项目批准的结构化日志")
	mustContains(t, "explain 输出", res.Stdout, "fixtures/YF-GO-009/hit")

	res = runBinary(t, copied, cnDir, nil, "explain", "YF-NO-999", "--root", cnDir)
	if res.Exit != 2 {
		t.Fatalf("未知规则 ID 应返回 2，实际 %d", res.Exit)
	}
	mustContains(t, "未知 ID 输出", res.Stdout+res.Stderr, "未知规则 ID")
}

// TestA03DocsGenerateDeterministic 验证规则页两次生成字节一致、手改可检出漂移且不修改文件。
func TestA03DocsGenerateDeterministic(t *testing.T) {
	dir := t.TempDir()
	res := runYofut(t, dir, nil, "docs", "generate", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("docs generate 失败: exit=%d stderr=%s", res.Exit, res.Stderr)
	}
	target := filepath.Join(dir, "docs", "rules.generated.md")
	first, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	res = runYofut(t, dir, nil, "docs", "generate", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("二次 docs generate 失败: exit=%d stderr=%s", res.Exit, res.Stderr)
	}
	second, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Fatal("两次 docs generate 结果字节不一致")
	}
	content := string(first)
	mustContains(t, "规则页索引", content, "规则总数：62")
	mustContains(t, "规则页覆盖率", content, "按语言覆盖率")
	mustContains(t, "规则页边界", content, "例外必须精确到规则、文件、符号和指纹")
	if strings.Contains(content, repoRoot(t)) {
		t.Fatal("规则页不应包含绝对路径")
	}

	modified := content + "\n手工改动\n"
	if err := os.WriteFile(target, []byte(modified), 0o644); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(target)
	res = runYofut(t, dir, nil, "docs", "check", "--root", dir)
	if res.Exit != 2 {
		t.Fatalf("docs check 应检出漂移并返回 2，实际 %d，输出: %s%s", res.Exit, res.Stdout, res.Stderr)
	}
	mustContains(t, "漂移消息", res.Stdout+res.Stderr, "漂移")
	after, _ := os.ReadFile(target)
	if string(before) != string(after) {
		t.Fatal("docs check 失败时不得修改原文件")
	}

	// 仓库内生成的规则页必须与规则目录一致。
	res = runYofut(t, repoRoot(t), nil, "docs", "check", "--root", repoRoot(t))
	if res.Exit != 0 {
		t.Fatalf("仓库规则页校验失败: exit=%d stdout=%s stderr=%s", res.Exit, res.Stdout, res.Stderr)
	}
}

// TestCatalogResolveInheritance 验证多路径同规则只出现一次、级别不变与降级拒绝。
func TestCatalogResolveInheritance(t *testing.T) {
	cat, err := catalog.Load(standards.Assets)
	if err != nil {
		t.Fatal(err)
	}
	sel, err := cat.Resolve([]string{"backend-go"}, nil)
	if err != nil {
		t.Fatalf("解析 backend-go 失败: %v", err)
	}
	if len(sel.Rules) != 22 {
		t.Fatalf("backend-go 去重后应有 22 条规则（base 6 + go 9 + db 7），实际 %d", len(sel.Rules))
	}
	seen := map[string]bool{}
	for _, sr := range sel.Rules {
		if seen[sr.Rule.ID] {
			t.Fatalf("规则 %s 重复出现", sr.Rule.ID)
		}
		seen[sr.Rule.ID] = true
	}
	if _, err := cat.Resolve([]string{"backend-go"}, map[string]string{"YF-BASE-001": "warn"}); err == nil {
		t.Fatal("forbid 规则降级应被拒绝")
	}
	if _, err := cat.Resolve([]string{"starter-go"}, map[string]string{"YF-GO-009": "off"}); err != nil {
		t.Fatalf("warn 规则应允许按配置调整: %v", err)
	}
	if _, err := cat.Resolve([]string{"unknown-preset"}, nil); err == nil {
		t.Fatal("未知预设应被拒绝")
	}
}

// 公共发布只能携带通用规则、预设与合成夹具。
func TestPublicAssets(t *testing.T) {
	err := fs.WalkDir(standards.Assets, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		parts := strings.Split(name, "/")
		switch {
		case len(parts) == 3 && parts[0] == "rules" && strings.HasPrefix(parts[2], "YF-") && strings.HasSuffix(name, ".toml"):
		case len(parts) == 2 && parts[0] == "presets" && strings.HasSuffix(name, ".toml"):
		case len(parts) >= 3 && parts[0] == "fixtures" && strings.HasPrefix(parts[1], "YF-"):
		case name == "compatibility/targets.toml":
		default:
			t.Errorf("非公共资源被嵌入: %s", name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
