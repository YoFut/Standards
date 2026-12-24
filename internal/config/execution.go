// 本文件定义并校验工具执行隔离策略（.yofut.toml [execution]）。
package config

import (
	"fmt"
	"strings"
)

// ExecutionConfig 表示工具执行隔离策略声明；零值按默认安全策略解释。
type ExecutionConfig struct {
	Network              string   `toml:"network"`
	DependencyDownload   string   `toml:"dependencyDownload"`
	ToolchainAutoInstall string   `toml:"toolchainAutoInstall"`
	SourceFilesystem     string   `toml:"sourceFilesystem"`
	BuildFilesystem      string   `toml:"buildFilesystem"`
	EnvironmentInherit   string   `toml:"environmentInherit"`
	EnvironmentAllow     []string `toml:"environmentAllow"`
	TimeoutSeconds       int      `toml:"timeoutSeconds"`
	MaxProcesses         int      `toml:"maxProcesses"`
	MaxOutputBytes       int      `toml:"maxOutputBytes"`
}

// DefaultEnvironmentAllow 是 allowlist 模式的默认继承变量集合（仅路径/工具链定位，不含凭据）。
func DefaultEnvironmentAllow() []string {
	return []string{
		"PATH", "HOME", "USER", "LOGNAME", "USERPROFILE", "SystemRoot", "windir", "ComSpec", "PATHEXT",
		"TEMP", "TMP", "TMPDIR", "LOCALAPPDATA", "APPDATA", "ProgramFiles", "ProgramFiles(x86)", "ProgramData",
		"TARGET", "CC", "CXX", "CFLAGS", "CXXFLAGS",
		"RUSTUP_HOME", "CARGO_HOME", "RUSTUP_TOOLCHAIN", "CARGO_TARGET_DIR", "CARGO_BUILD_TARGET", "RUSTC",
		"GOPATH", "GOMODCACHE", "GOCACHE", "GOROOT", "GOOS", "GOARCH", "CGO_ENABLED",
		"PLATFORMIO_PACKAGES_DIR", "LANG", "LC_ALL", "TZ",
	}
}

// WithDefaults 返回补齐默认值后的策略；不做取值合法性校验。
func (e ExecutionConfig) WithDefaults() ExecutionConfig {
	out := e
	if out.Network == "" {
		out.Network = "deny"
	}
	if out.DependencyDownload == "" {
		out.DependencyDownload = "deny"
	}
	if out.ToolchainAutoInstall == "" {
		out.ToolchainAutoInstall = "deny"
	}
	if out.SourceFilesystem == "" {
		out.SourceFilesystem = "readonly"
	}
	if out.BuildFilesystem == "" {
		out.BuildFilesystem = "isolated"
	}
	if out.EnvironmentInherit == "" {
		out.EnvironmentInherit = "allowlist"
	}
	if len(out.EnvironmentAllow) == 0 {
		out.EnvironmentAllow = DefaultEnvironmentAllow()
	}
	if out.TimeoutSeconds == 0 {
		out.TimeoutSeconds = 300
	}
	if out.MaxProcesses == 0 {
		out.MaxProcesses = 16
	}
	if out.MaxOutputBytes == 0 {
		out.MaxOutputBytes = 4 * 1024 * 1024
	}
	return out
}

// Validate 校验执行策略取值；未知枚举、非法变量名与越界数值均拒绝。
func (e ExecutionConfig) Validate() error {
	cur := e
	cur.Network = defaultIfEmpty(cur.Network, "deny")
	cur.DependencyDownload = defaultIfEmpty(cur.DependencyDownload, "deny")
	cur.ToolchainAutoInstall = defaultIfEmpty(cur.ToolchainAutoInstall, "deny")
	cur.SourceFilesystem = defaultIfEmpty(cur.SourceFilesystem, "readonly")
	cur.BuildFilesystem = defaultIfEmpty(cur.BuildFilesystem, "isolated")
	cur.EnvironmentInherit = defaultIfEmpty(cur.EnvironmentInherit, "allowlist")
	cur.TimeoutSeconds = defaultIntIfZero(cur.TimeoutSeconds, 300)
	cur.MaxProcesses = defaultIntIfZero(cur.MaxProcesses, 16)
	cur.MaxOutputBytes = defaultIntIfZero(cur.MaxOutputBytes, 4*1024*1024)
	checkEnum := func(field, v string, allowed ...string) error {
		for _, a := range allowed {
			if v == a {
				return nil
			}
		}
		return fmt.Errorf("字段 execution.%s 值 %q 不是 %s 之一", field, v, strings.Join(allowed, "、"))
	}
	if err := checkEnum("network", cur.Network, "deny", "allowlist"); err != nil {
		return err
	}
	if err := checkEnum("dependencyDownload", cur.DependencyDownload, "deny", "allow"); err != nil {
		return err
	}
	if err := checkEnum("toolchainAutoInstall", cur.ToolchainAutoInstall, "deny", "allow"); err != nil {
		return err
	}
	if err := checkEnum("sourceFilesystem", cur.SourceFilesystem, "readonly", "writable"); err != nil {
		return err
	}
	if err := checkEnum("buildFilesystem", cur.BuildFilesystem, "isolated", "shared"); err != nil {
		return err
	}
	if err := checkEnum("environmentInherit", cur.EnvironmentInherit, "allowlist", "inherit"); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, name := range e.EnvironmentAllow {
		if name == "" || strings.TrimSpace(name) != name || strings.ContainsAny(name, "=\x00") {
			return fmt.Errorf("字段 execution.environmentAllow 含非法变量名 %q", name)
		}
		for _, r := range name {
			if !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '(' || r == ')') {
				return fmt.Errorf("字段 execution.environmentAllow 含非法变量名 %q", name)
			}
		}
		if seen[strings.ToUpper(name)] {
			return fmt.Errorf("字段 execution.environmentAllow 变量重复: %q", name)
		}
		seen[strings.ToUpper(name)] = true
	}
	if cur.TimeoutSeconds < 1 || cur.TimeoutSeconds > 86400 {
		return fmt.Errorf("字段 execution.timeoutSeconds 必须在 1..86400 之间")
	}
	if cur.MaxProcesses < 1 || cur.MaxProcesses > 1024 {
		return fmt.Errorf("字段 execution.maxProcesses 必须在 1..1024 之间")
	}
	if cur.MaxOutputBytes < 1024 || cur.MaxOutputBytes > 64*1024*1024 {
		return fmt.Errorf("字段 execution.maxOutputBytes 必须在 1024..67108864 之间")
	}
	return nil
}

func defaultIfEmpty(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func defaultIntIfZero(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}
