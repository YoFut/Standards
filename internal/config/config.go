// Package config 加载项目配置与锁文件，提供路径匹配、摘要计算和例外文件校验。
//
// 文件类型：项目配置、锁与文件访问边界
//
// 用法：
//
//	cfg, raw, err := config.Load(root)
//	files, err := config.MatchFiles(root, cfg.Project.Include, cfg.Project.Exclude)
//	lock, err := config.ReadLock(root)
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/YoFut/Standards/internal/catalog"
)

const (
	// SchemaVersion 表示旧版配置文件结构版本。
	SchemaVersion = 1
	// SchemaVersionM6 表示多工程工作区配置结构版本。
	SchemaVersionM6 = 2
	// ConfigFileName 表示项目配置文件名称。
	ConfigFileName = ".yofut.toml"
	// LockFileName 表示项目锁文件名称。
	LockFileName = ".yofut.lock"
	// ExceptionsFileName 表示例外审批文件名称。
	ExceptionsFileName = ".yofut.exceptions.toml"
	// BaselineFileName 表示基线文件名称。
	BaselineFileName = ".yofut.baseline.json"
)

// Project 表示项目的源码范围声明。
type Project struct {
	Name    string   `toml:"name"`
	Include []string `toml:"include"`
	Exclude []string `toml:"exclude"`
}

// Policy 表示本地规则来源声明，仅允许声明式目录，不包含命令或插件。
type Policy struct {
	Directories []string `toml:"directories"`
}

// WorkspaceConfig 表示 schema 2 的工作区级声明。
type WorkspaceConfig struct {
	Name    string   `toml:"name"`
	Extends []string `toml:"extends"`
}

// ProjectConfig 表示 schema 2 的单个工程目标声明。
type ProjectConfig struct {
	Name      string            `toml:"name"`
	Root      string            `toml:"root"`
	Kind      string            `toml:"kind"`
	Extends   []string          `toml:"extends"`
	Include   []string          `toml:"include"`
	Exclude   []string          `toml:"exclude"`
	Toolchain map[string]string `toml:"toolchain"`
	Rules     map[string]string `toml:"rules"`
}

// ToolchainConfig 表示工作区级隔离工具链声明（如 [toolchains.rust]）。
//
// 仅声明可信来源与隔离目录；不包含命令、脚本或下载地址。
type ToolchainConfig struct {
	Provider    string `toml:"provider"`
	Channel     string `toml:"channel"`
	Target      string `toml:"target"`
	Path        string `toml:"path"`
	RustupHome  string `toml:"rustup_home"`
	CargoHome   string `toml:"cargo_home"`
	AllowCustom bool   `toml:"allow_custom"`
}

// Config 表示 .yofut.toml 的完整语义（schema 1 单工程或 schema 2 多工程）。
type Config struct {
	Schema     int                        `toml:"schema"`
	Extends    []string                   `toml:"extends"`
	Workspace  WorkspaceConfig            `toml:"workspace"`
	Project    Project                    `toml:"project"`
	Projects   []ProjectConfig            `toml:"projects"`
	Rules      map[string]string          `toml:"rules"`
	Policy     Policy                     `toml:"policy"`
	Toolchains map[string]ToolchainConfig `toml:"toolchains"`
	Execution  ExecutionConfig            `toml:"execution"`
}

// IsSchema2 判断配置是否采用 M6 多工程 schema。
func (c *Config) IsSchema2() bool {
	return c != nil && c.Schema == SchemaVersionM6
}

// Target 返回 schema 2 的工程目标列表；schema 1 返回单工程包装。
func (c *Config) Targets() []ProjectConfig {
	if c == nil {
		return nil
	}
	if c.IsSchema2() {
		out := make([]ProjectConfig, len(c.Projects))
		copy(out, c.Projects)
		return out
	}
	root := "."
	return []ProjectConfig{{
		Name:    c.Project.Name,
		Root:    root,
		Kind:    "generic",
		Extends: append([]string{}, c.Extends...),
		Include: append([]string{}, c.Project.Include...),
		Exclude: append([]string{}, c.Project.Exclude...),
		Rules:   c.Rules,
	}}
}

// Load 读取并校验项目配置，拒绝未知字段与越界匹配模式。
//
// 参数：
//   - root：项目根目录
//
// 返回：配置对象与原始文件内容；缺失、语法错误或校验失败时返回错误。
func Load(root string) (*Config, []byte, error) {
	p := filepath.Join(root, ConfigFileName)
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, fmt.Errorf("未找到项目配置 %s", ConfigFileName)
		}
		return nil, nil, fmt.Errorf("读取 %s 失败: %w", ConfigFileName, err)
	}
	var cfg Config
	if err := catalog.DecodeTOMLStrict(data, ConfigFileName, &cfg); err != nil {
		return nil, data, err
	}
	if cfg.Schema != SchemaVersion && cfg.Schema != SchemaVersionM6 {
		return nil, data, fmt.Errorf("%s: 字段 schema 值 %d 不受支持，应为 %d 或 %d", ConfigFileName, cfg.Schema, SchemaVersion, SchemaVersionM6)
	}
	if cfg.Schema == SchemaVersionM6 {
		if err := validateConfigV2(root, &cfg); err != nil {
			return nil, data, fmt.Errorf("%s: %w", ConfigFileName, err)
		}
	} else {
		if err := validateConfigV1(&cfg); err != nil {
			return nil, data, fmt.Errorf("%s: %w", ConfigFileName, err)
		}
	}
	if err := cfg.Execution.Validate(); err != nil {
		return nil, data, fmt.Errorf("%s: %w", ConfigFileName, err)
	}
	return &cfg, data, nil
}

// validateConfigV1 校验旧版单工程配置，保持既有语义。
func validateConfigV1(cfg *Config) error {
	if len(cfg.Extends) == 0 {
		return fmt.Errorf("字段 extends 不能为空")
	}
	if strings.TrimSpace(cfg.Project.Name) == "" {
		return fmt.Errorf("字段 project.name 不能为空")
	}
	if len(cfg.Project.Include) == 0 {
		return fmt.Errorf("字段 project.include 不能为空")
	}
	if err := ValidatePatterns(cfg.Project.Include, "project.include"); err != nil {
		return err
	}
	if err := ValidatePatterns(cfg.Project.Exclude, "project.exclude"); err != nil {
		return err
	}
	for rid, sev := range cfg.Rules {
		if !catalog.IsSeverity(sev) {
			return fmt.Errorf("规则 %s 的目标级别 %q 不是 forbid、error、warn、off 之一", rid, sev)
		}
	}
	if len(cfg.Toolchains) > 0 {
		return fmt.Errorf("字段 toolchains 仅支持 schema 2 多工程配置")
	}
	if _, err := ValidatePolicyDirSyntax(cfg.Policy.Directories, "policy.directories"); err != nil {
		return err
	}
	return nil
}

// RenderInitialConfig 生成 init 使用的确定性配置文本。
//
// 参数：
//   - projectName：项目名称
//   - presetName：显式选择的预设名称
//
// 返回：使用 LF 换行的 .yofut.toml 内容。
func RenderInitialConfig(projectName, presetName string) string {
	return fmt.Sprintf(`schema = 1
extends = [%s]

[project]
name = %s
include = ["**/*.go"]
exclude = ["vendor/**"]
`, quoteTOML(presetName), quoteTOML(projectName))
}

// quoteTOML 将字符串编码为合法的 TOML 基本字符串。
func quoteTOML(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// ValidatePatterns 校验匹配模式列表，拒绝绝对路径、反斜杠与 .. 越界。
func ValidatePatterns(patterns []string, field string) error {
	for _, p := range patterns {
		if _, err := CompilePattern(p); err != nil {
			return fmt.Errorf("字段 %s 模式 %q 无效: %w", field, p, err)
		}
	}
	return nil
}
