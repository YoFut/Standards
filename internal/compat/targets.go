// 本文件解析 compatibility/targets.toml 并生成可重复的兼容矩阵。
package compat

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// ToolTarget 表示单个工具的系列目标、样本与能力。
type ToolTarget struct {
	Series       []string `toml:"series"`
	Samples      []string `toml:"samples"`
	Capabilities []string `toml:"capabilities"`
}

// Targets 表示 compatibility/targets.toml 的完整结构。
type Targets struct {
	Schema    int                   `toml:"schema"`
	Reviewed  string                `toml:"reviewed"`
	Strategy  string                `toml:"strategy"`
	Channel   string                `toml:"channel"`
	Platforms []string              `toml:"platforms"`
	Tools     map[string]ToolTarget `toml:"tools"`
}

// LoadTargets 从内嵌资源读取并严格校验目标矩阵。
func LoadTargets(fsys fs.FS) (*Targets, error) {
	data, err := fs.ReadFile(fsys, "compatibility/targets.toml")
	if err != nil {
		return nil, fmt.Errorf("读取 compatibility/targets.toml 失败: %w", err)
	}
	var t Targets
	md, err := toml.Decode(string(data), &t)
	if err != nil {
		return nil, fmt.Errorf("compatibility/targets.toml 解析失败: %v", err)
	}
	if und := md.Undecoded(); len(und) > 0 {
		return nil, fmt.Errorf("compatibility/targets.toml 含未知字段 %q", und[0].String())
	}
	if err := ValidateTargets(&t); err != nil {
		return nil, err
	}
	return &t, nil
}

// ValidateTargets 校验矩阵结构、系列语法、样本合法性与能力声明。
func ValidateTargets(t *Targets) error {
	if t == nil {
		return fmt.Errorf("兼容目标为空")
	}
	if t.Schema != 1 {
		return fmt.Errorf("compatibility/targets.toml 字段 schema 必须为 1")
	}
	if strings.TrimSpace(t.Reviewed) == "" {
		return fmt.Errorf("compatibility/targets.toml 缺少 reviewed")
	}
	if t.Strategy != "range" && t.Strategy != "exact" {
		return fmt.Errorf("compatibility/targets.toml 字段 strategy 必须为 range 或 exact")
	}
	if t.Channel != "stable" {
		return fmt.Errorf("compatibility/targets.toml 字段 channel 仅允许 stable")
	}
	if len(t.Platforms) == 0 {
		return fmt.Errorf("compatibility/targets.toml 缺少 platforms")
	}
	for _, pl := range t.Platforms {
		if !strings.Contains(pl, "/") {
			return fmt.Errorf("平台键 %q 格式应为 os/arch", pl)
		}
	}
	if len(t.Tools) == 0 {
		return fmt.Errorf("compatibility/targets.toml 缺少 tools")
	}
	toolNames := make([]string, 0, len(t.Tools))
	for name := range t.Tools {
		toolNames = append(toolNames, name)
	}
	sort.Strings(toolNames)
	for _, name := range toolNames {
		tt := t.Tools[name]
		if len(tt.Series) == 0 {
			return fmt.Errorf("工具 %s 缺少 series", name)
		}
		seriesSeen := map[string]bool{}
		var parsedSeries []Policy
		for _, s := range tt.Series {
			p, err := ParsePolicy(s)
			if err != nil {
				return fmt.Errorf("工具 %s 系列 %q 非法: %w", name, s, err)
			}
			if p.Kind == PolicyAuto {
				return fmt.Errorf("工具 %s 系列不能为 auto", name)
			}
			canon := p.Canonical()
			if seriesSeen[canon] {
				return fmt.Errorf("工具 %s 系列 %q 重复", name, canon)
			}
			seriesSeen[canon] = true
			parsedSeries = append(parsedSeries, p)
		}
		if len(tt.Samples) == 0 {
			return fmt.Errorf("工具 %s 缺少 samples", name)
		}
		for _, sample := range tt.Samples {
			sp, err := ParsePolicy(sample)
			if err != nil {
				return fmt.Errorf("工具 %s 样本 %q 非法: %w", name, sample, err)
			}
			if sp.Kind == PolicyAuto {
				return fmt.Errorf("工具 %s 样本不能为 auto", name)
			}
			matched := false
			for _, series := range parsedSeries {
				if policiesOverlap(series, sp) {
					matched = true
					break
				}
			}
			if !matched {
				return fmt.Errorf("工具 %s 样本 %q 不落入任何声明系列", name, sample)
			}
		}
		if len(tt.Capabilities) == 0 {
			return fmt.Errorf("工具 %s 缺少 capabilities", name)
		}
	}
	return nil
}

// policiesOverlap 判断两个版本策略是否存在交集。
func policiesOverlap(a, b Policy) bool {
	if a.Kind == PolicyAuto || b.Kind == PolicyAuto {
		return true
	}
	// 用边界探测：将更窄的一方展开为区间判断。
	check := func(narrow, wide Policy) bool {
		switch narrow.Kind {
		case PolicyExact:
			return wide.Match(Version{Major: narrow.Major, Minor: narrow.Minor, Patch: narrow.Patch})
		case PolicySeries:
			return wide.Match(Version{Major: narrow.Major, Minor: narrow.Minor, Patch: 0})
		case PolicyMajor:
			return wide.Match(Version{Major: narrow.Major, Minor: 0, Patch: 0})
		}
		return false
	}
	return check(a, b) || check(b, a)
}

// Observation 表示某个平台/工具/版本的真实探测或测试记录。
type Observation struct {
	Platform string
	Tool     string
	Version  string
	Status   string // verified/failed/unverified；仅 verified/failed 计为实测记录
	Source   string
	Note     string
}

// RenderMatrix 生成确定性 Markdown 兼容矩阵。
//
// 每个工具的每个系列列出目标样本与状态：已实测、真实失败、未实测分开记录；
// 未完成的组合不因文档声明或存在适配器而被标为通过。
func RenderMatrix(t *Targets, observations []Observation) string {
	var b strings.Builder
	b.WriteString("# 兼容性矩阵（自动生成）\n\n")
	fmt.Fprintf(&b, "目标复核日期：%s；策略：%s；通道：%s；平台：%s。\n\n",
		t.Reviewed, t.Strategy, t.Channel, strings.Join(t.Platforms, "、"))
	b.WriteString("状态说明：仅当存在与样本匹配的真实执行记录时才标记“已实测”或“真实失败”；其余保持“未实测”。文档声明与适配器存在不计为通过。\n\n")
	toolNames := make([]string, 0, len(t.Tools))
	for name := range t.Tools {
		toolNames = append(toolNames, name)
	}
	sort.Strings(toolNames)
	for _, tool := range toolNames {
		tt := t.Tools[tool]
		fmt.Fprintf(&b, "## %s\n\n", tool)
		b.WriteString("| 系列 | 样本 | 状态 | 平台 / 版本 | 能力 | 说明 |\n|---|---|---|---|---|---|\n")
		for _, seriesRaw := range tt.Series {
			series, _ := ParsePolicy(seriesRaw)
			for _, sampleRaw := range tt.Samples {
				sample, err := ParsePolicy(sampleRaw)
				if err != nil || !policiesOverlap(series, sample) {
					continue
				}
				status := "未实测"
				detail := "-"
				note := "待验"
				var matched []Observation
				for _, ob := range observations {
					if ob.Tool != tool {
						continue
					}
					v, verr := ExtractVersion(ob.Version)
					if verr != nil || !sample.Match(v) || !series.Match(v) {
						continue
					}
					matched = append(matched, ob)
				}
				if len(matched) > 0 {
					sort.SliceStable(matched, func(i, j int) bool {
						if matched[i].Platform != matched[j].Platform {
							return matched[i].Platform < matched[j].Platform
						}
						return matched[i].Version < matched[j].Version
					})
					var details []string
					hasFail := false
					hasVerified := false
					hasDetected := false
					for _, ob := range matched {
						if ob.Status == "failed" {
							hasFail = true
							details = append(details, ob.Platform+" "+ob.Version+" 失败")
						} else if ob.Status == "verified" {
							hasVerified = true
							details = append(details, ob.Platform+" "+ob.Version+" 通过")
						} else if ob.Status == "detected" {
							hasDetected = true
							details = append(details, ob.Platform+" "+ob.Version+" 仅探测")
						}
					}
					switch {
					case hasFail && !hasVerified:
						status = "真实失败"
					case hasVerified && !hasFail:
						status = "已实测"
					case hasVerified && hasFail:
						status = "已实测（部分失败）"
					case hasDetected:
						status = "未实测（仅探测）"
					}
					detail = strings.Join(details, "；")
					if matched[0].Source != "" {
						note = matched[0].Source
					}
					if matched[0].Note != "" {
						note = matched[0].Note
					}
				}
				fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n",
					series.Canonical(), sample.Canonical(), status, detail, strings.Join(tt.Capabilities, "、"), note)
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}

// AdapterDigest 计算适配器协议摘要；系列与能力参与摘要，补丁样本不参与。
func AdapterDigest(t *Targets) string {
	var lines []string
	lines = append(lines, "schema="+fmt.Sprint(t.Schema), "strategy="+t.Strategy, "channel="+t.Channel)
	for _, pl := range t.Platforms {
		lines = append(lines, "platform="+pl)
	}
	toolNames := make([]string, 0, len(t.Tools))
	for name := range t.Tools {
		toolNames = append(toolNames, name)
	}
	sort.Strings(toolNames)
	for _, name := range toolNames {
		tt := t.Tools[name]
		var series []string
		for _, s := range tt.Series {
			if p, err := ParsePolicy(s); err == nil {
				series = append(series, p.Canonical())
			}
		}
		sort.Strings(series)
		caps := append([]string{}, tt.Capabilities...)
		sort.Strings(caps)
		lines = append(lines, "tool="+name+"|series="+strings.Join(series, ",")+"|caps="+strings.Join(caps, ","))
	}
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return "sha256:" + hex.EncodeToString(sum[:])
}
