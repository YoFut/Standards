// 本文件提供 M6.3 阶段与证据验收的公共合成夹具。
package tests

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/facts"
)

// enableReleaseProfile 将合成项目预设改为 release=true 并生成精确锁。
func enableReleaseProfile(t *testing.T, dir string) {
	t.Helper()
	writeFile(t, dir, ".yofut/profiles/demo/plan.toml", "schema = 1\nname = \"demo/plan\"\nextends = []\nrules = [\"EX-PLAN-001\"]\nrelease = true\n")
	refreshLock(t, dir)
}

// refreshLock 在证据/输入变化后显式刷新精确锁。
func refreshLock(t *testing.T, dir string) {
	t.Helper()
	res := runYofut(t, dir, nil, "lock", "--update", "--strategy", "exact", "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("刷新精确锁失败: %d\n%s\n%s", res.Exit, res.Stdout, res.Stderr)
	}
}

// approveFixtureTool 将当前测试二进制批准为 fixture-tool，并返回实际摘要。
func approveFixtureTool(t *testing.T, dir string) string {
	t.Helper()
	bin := yofutBin(t)
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatalf("读取测试二进制失败: %v", err)
	}
	sum := sha256.Sum256(data)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	res := runYofut(t, dir, nil, "trust", "approve-tool", "fixture-tool", bin, "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("批准 fixture 工具失败: %d %s %s", res.Exit, res.Stdout, res.Stderr)
	}
	return digest
}

// approveCollector 批准测试采集器名称与摘要。
func approveCollector(t *testing.T, dir, name, digest string) {
	t.Helper()
	res := runYofut(t, dir, nil, "trust", "approve-collector", name, digest, "--root", dir)
	if res.Exit != 0 {
		t.Fatalf("批准采集器失败: %d %s %s", res.Exit, res.Stdout, res.Stderr)
	}
}

// sha256FileDigest 返回文件内容 sha256: 摘要。
func sha256FileDigest(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取文件失败 %s: %v", path, err)
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// strongEvidenceOptions 控制强绑定证据的构造变体。
type strongEvidenceOptions struct {
	RuleID          string
	Collector       string
	CollectorDigest string
	Tool            string
	ToolDigest      string
	Project         string
	Target          string
	Scenarios       []string
	Records         []map[string]any
	MutateRaw       func(map[string]any)
	MutateEnvelope  func(map[string]any)
	ArtifactPath    string
}

// writeStrongEvidence 写入含 request 强绑定的原始记录与证据包，返回证据路径。
func writeStrongEvidence(t *testing.T, dir string, opt strongEvidenceOptions) string {
	t.Helper()
	rulePath := filepath.Join(dir, ".yofut", "rules", "demo", opt.RuleID+".toml")
	planPath := filepath.Join(dir, ".yofut", "plans", opt.RuleID+".json")
	ruleDigest := sha256FileDigest(t, rulePath)
	planDigest := sha256FileDigest(t, planPath)
	srcDigest := computeFixtureSourceDigest(t, dir)
	rawRecords := make([]any, 0, len(opt.Records))
	for _, r := range opt.Records {
		rawRecords = append(rawRecords, r)
	}
	factsObj := map[string]any{"records": rawRecords}
	request := map[string]any{
		"rule": opt.RuleID, "ruleDigest": ruleDigest, "sourceDigest": srcDigest,
		"project": opt.Project, "target": opt.Target, "planDigest": planDigest, "scenarios": opt.Scenarios,
	}
	raw := map[string]any{"request": request, "facts": factsObj}
	if opt.MutateRaw != nil {
		opt.MutateRaw(raw)
	}
	artRel := opt.ArtifactPath
	if artRel == "" {
		artRel = ".yofut/evidence/artifacts/" + opt.RuleID + ".json"
	}
	artBytes, _ := json.MarshalIndent(raw, "", "  ")
	writeFile(t, dir, artRel, string(artBytes))
	artDigest := sha256Hex(artBytes)
	env := map[string]any{
		"schema": 1, "rule": opt.RuleID, "ruleDigest": ruleDigest,
		"collector": opt.Collector, "collectorDigest": opt.CollectorDigest,
		"project": opt.Project, "target": opt.Target, "sourceDigest": srcDigest,
		"tool": opt.Tool, "toolDigest": opt.ToolDigest,
		"scenarios": opt.Scenarios,
		"artifact":  map[string]any{"path": artRel, "digest": artDigest},
		"facts":     factsObj,
	}
	if opt.MutateEnvelope != nil {
		opt.MutateEnvelope(env)
	}
	envBytes, _ := json.MarshalIndent(env, "", "  ")
	rel := ".yofut/evidence/" + opt.RuleID + ".json"
	writeFile(t, dir, rel, string(envBytes))
	return filepath.Join(dir, filepath.FromSlash(rel))
}

// computeFixtureSourceDigest 使用 config.MatchFiles 计算与执行器一致的目标源码摘要。
func computeFixtureSourceDigest(t *testing.T, dir string) string {
	t.Helper()
	cfg, _, err := config.Load(dir)
	if err != nil {
		t.Fatalf("加载夹具配置失败: %v", err)
	}
	excludes := append(append([]string{}, cfg.Project.Exclude...), config.BusinessExcludePatterns(cfg)...)
	files, err := config.MatchFiles(dir, cfg.Project.Include, excludes)
	if err != nil {
		t.Fatalf("匹配夹具源码失败: %v", err)
	}
	rels := make([]string, 0, len(files))
	for _, f := range files {
		rels = append(rels, filepath.ToSlash(f.Rel))
	}
	sort.Strings(rels)
	d, err := facts.SourceDigest(dir, rels)
	if err != nil {
		t.Fatalf("计算夹具源码摘要失败: %v", err)
	}
	return d
}
