// 本文件验证 schema 2 范围/精确锁与旧锁兼容（W13 核心语义）。
package config

import (
	"strings"
	"testing"
)

func testConfigV2(t *testing.T) *Config {
	t.Helper()
	cfg := &Config{
		Schema:    SchemaVersionM6,
		Workspace: WorkspaceConfig{Name: "demo", Extends: []string{"base"}},
		Projects: []ProjectConfig{
			{Name: "api", Root: ".", Kind: "go-module", Extends: []string{"go"}, Include: []string{"**/*.go"}, Exclude: []string{"web/**"}, Toolchain: map[string]string{"go": "1.27"}},
			{Name: "ui", Root: ".", Kind: "vite", Extends: []string{"typescript"}, Include: []string{"**/*.ts"}, Toolchain: map[string]string{"typescript": "7.x", "node": "24.x"}},
		},
	}
	return cfg
}

func TestLockV2RangePatchStability(t *testing.T) {
	cfg := testConfigV2(t)
	targets, err := BuildTargetLocks(cfg)
	if err != nil {
		t.Fatal(err)
	}
	rules := "sha256:" + strings.Repeat("a", 64)
	configDigest := "sha256:" + strings.Repeat("b", 64)
	tools := []ToolLock{{Name: "go", Version: "go version go1.27.4 windows/amd64"}}
	platforms := map[string]PlatformLock{"windows/amd64": {Tools: map[string]string{"go": "sha256:" + strings.Repeat("c", 64)}}}
	base, err := NewLockV2("0.1.0-dev", "0.1", rules, rules, configDigest, "range", targets, tools, platforms)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := UnmarshalLock(raw)
	if err != nil {
		t.Fatalf("范围锁应可严格解析: %v", err)
	}
	if parsed.Schema != LockSchemaVersionM6 || parsed.Strategy != "range" || len(parsed.Tools) != 0 {
		t.Fatalf("范围锁不应固定补丁版本: %+v", parsed)
	}
	// 同系列补丁变化不产生漂移。
	wantPatch, _ := NewLockV2("0.1.0-dev", "0.1", rules, rules, configDigest, "range", targets,
		[]ToolLock{{Name: "go", Version: "go version go1.27.9 windows/amd64"}},
		map[string]PlatformLock{"windows/amd64": {Tools: map[string]string{"go": "sha256:" + strings.Repeat("d", 64)}}})
	if diffs := CompareLock(base, wantPatch); len(diffs) != 0 {
		t.Fatalf("范围锁同系列补丁不应漂移: %v", diffs)
	}
	// 1.27 与 1.27.x 产生相同目标策略摘要。
	cfgCanon := testConfigV2(t)
	cfgCanon.Projects[0].Toolchain["go"] = "1.27.x"
	targetsCanon, _ := BuildTargetLocks(cfgCanon)
	if targets[0].PolicyDigest != targetsCanon[0].PolicyDigest {
		t.Fatal("1.27 与 1.27.x 应产生相同目标策略摘要")
	}
	// 规则内容/配置/目标漂移必须检出。
	cfgChanged := testConfigV2(t)
	cfgChanged.Projects[0].Include = []string{"src/**/*.go"}
	targetsChanged, _ := BuildTargetLocks(cfgChanged)
	wantTarget, _ := NewLockV2("0.1.0-dev", "0.1", rules, rules, configDigest, "range", targetsChanged, nil, nil)
	if diffs := CompareLock(base, wantTarget); len(diffs) == 0 || !strings.Contains(strings.Join(diffs, ";"), "api") {
		t.Fatalf("目标作用域变化应漂移: %v", diffs)
	}
	wantRules, _ := NewLockV2("0.1.0-dev", "0.1", "sha256:"+strings.Repeat("e", 64), rules, configDigest, "range", targets, nil, nil)
	if diffs := CompareLock(base, wantRules); len(diffs) == 0 {
		t.Fatal("规则摘要变化应漂移")
	}
	wantConfig, _ := NewLockV2("0.1.0-dev", "0.1", rules, rules, "sha256:"+strings.Repeat("f", 64), "range", targets, nil, nil)
	if diffs := CompareLock(base, wantConfig); len(diffs) == 0 {
		t.Fatal("配置摘要变化应漂移")
	}
}

func TestLockV2ExactAndLegacyMigration(t *testing.T) {
	cfg := testConfigV2(t)
	targets, _ := BuildTargetLocks(cfg)
	rules := "sha256:" + strings.Repeat("a", 64)
	mkExact := func(version, digest string) *Lock {
		l, err := NewLockV2("0.1.0-dev", "0.1", rules, rules, "sha256:"+strings.Repeat("b", 64), "exact", targets,
			[]ToolLock{{Name: "go", Version: version}},
			map[string]PlatformLock{"windows/amd64": {Tools: map[string]string{"go": digest}}})
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	locked := mkExact("go version go1.27.4 windows/amd64", "sha256:"+strings.Repeat("c", 64))
	if err := locked.Validate(); err != nil {
		t.Fatalf("精确锁应有效: %v", err)
	}
	changedVersion := mkExact("go version go1.27.5 windows/amd64", "sha256:"+strings.Repeat("c", 64))
	if diffs := CompareLock(locked, changedVersion); len(diffs) == 0 {
		t.Fatal("精确锁补丁变化必须漂移")
	}
	changedDigest := mkExact("go version go1.27.4 windows/amd64", "sha256:"+strings.Repeat("d", 64))
	if diffs := CompareLock(locked, changedDigest); len(diffs) == 0 {
		t.Fatal("精确锁工具摘要变化必须漂移")
	}
	// 旧 schema 1 锁保持此前精确语义，且不能被范围锁静默替代。
	legacy := &Lock{Schema: SchemaVersion, CLIVersion: "0.1.0-dev", RulesVersion: "0.1",
		RulesDigest: rules, PresetsDigest: rules, ConfigDigest: "sha256:" + strings.Repeat("b", 64),
		Tools:     []ToolLock{{Name: "go", Version: "go version go1.22.2 windows/amd64"}},
		Platforms: map[string]PlatformLock{"windows/amd64": {Tools: map[string]string{"go": "sha256:" + strings.Repeat("c", 64)}}},
	}
	rangeLock, _ := NewLockV2("0.1.0-dev", "0.1", rules, rules, "sha256:"+strings.Repeat("b", 64), "range", targets, nil, nil)
	if diffs := CompareLock(legacy, rangeLock); len(diffs) == 0 {
		t.Fatal("旧锁与 schema 2 范围锁之间必须显式迁移并报告差异")
	}
	// 畸形策略锁拒绝。
	badRaw := strings.Replace(string(mustMarshal(t, locked)), `"1.27.x"`, `"1.27"`, 1)
	if _, err := UnmarshalLock([]byte(badRaw)); err == nil {
		t.Fatal("未规范化的策略值应被拒绝")
	}
}

func mustMarshal(t *testing.T, l *Lock) []byte {
	t.Helper()
	b, err := l.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return b
}
