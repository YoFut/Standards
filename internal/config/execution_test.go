// 本文件验证执行隔离策略的默认值、合法取值与非法配置拒绝。
package config

import "testing"

func TestExecutionConfigDefaultsAndValidation(t *testing.T) {
	def := ExecutionConfig{}.WithDefaults()
	if def.Network != "deny" || def.DependencyDownload != "deny" || def.ToolchainAutoInstall != "deny" ||
		def.SourceFilesystem != "readonly" || def.BuildFilesystem != "isolated" || def.EnvironmentInherit != "allowlist" ||
		def.TimeoutSeconds != 300 || def.MaxProcesses != 16 || def.MaxOutputBytes == 0 {
		t.Fatalf("默认策略异常: %+v", def)
	}
	if err := def.Validate(); err != nil {
		t.Fatalf("默认策略应合法: %v", err)
	}
	bad := []ExecutionConfig{
		{Network: "open"},
		{DependencyDownload: "sometimes"},
		{ToolchainAutoInstall: "auto"},
		{SourceFilesystem: "write"},
		{BuildFilesystem: "mixed"},
		{EnvironmentInherit: "all"},
		{EnvironmentAllow: []string{"BAD=NAME"}},
		{EnvironmentAllow: []string{"A", "a"}},
		{TimeoutSeconds: -1},
		{MaxProcesses: 99999},
		{MaxOutputBytes: 10},
	}
	for i, e := range bad {
		if err := e.Validate(); err == nil {
			t.Fatalf("非法策略 #%d 应被拒绝: %+v", i, e)
		}
	}
	ok := ExecutionConfig{
		Network: "allowlist", DependencyDownload: "allow", ToolchainAutoInstall: "allow",
		SourceFilesystem: "writable", BuildFilesystem: "shared", EnvironmentInherit: "inherit",
		EnvironmentAllow: []string{"PATH", "TARGET"}, TimeoutSeconds: 60, MaxProcesses: 4, MaxOutputBytes: 1024,
	}
	if err := ok.Validate(); err != nil {
		t.Fatalf("合法策略被拒绝: %v", err)
	}
}

func TestExecutionConfigDefaultsNotMutateExplicitAllow(t *testing.T) {
	e := ExecutionConfig{EnvironmentAllow: []string{"PATH"}}
	got := e.WithDefaults()
	if len(got.EnvironmentAllow) != 1 || got.EnvironmentAllow[0] != "PATH" {
		t.Fatalf("显式 allowlist 不应被默认值覆盖: %v", got.EnvironmentAllow)
	}
}
