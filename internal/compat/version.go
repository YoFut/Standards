// Package compat 实现 M6 版本范围、项目约束筛选、工具选择与兼容矩阵生成。
//
// 文件类型：版本策略与兼容性模型
//
// 依赖方向：仅依赖标准库与 TOML 解析库，不启动外部进程、不访问网络。
package compat

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Version 表示稳定版本号（主版本.次版本.修订号）。
type Version struct {
	Major int
	Minor int
	Patch int
	Raw   string
}

// String 返回规范化版本串。
func (v Version) String() string {
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
}

// Compare 按数字元组比较版本，1.100 大于 1.99，1.27.10 大于 1.27.9。
func (v Version) Compare(other Version) int {
	if v.Major != other.Major {
		return cmpInt(v.Major, other.Major)
	}
	if v.Minor != other.Minor {
		return cmpInt(v.Minor, other.Minor)
	}
	return cmpInt(v.Patch, other.Patch)
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

var strictVersionPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,2}$`)

// ParseVersion 解析 2 段或 3 段数字版本，拒绝前导 v、预览后缀与畸形值。
func ParseVersion(s string) (Version, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Version{}, fmt.Errorf("版本为空")
	}
	if strings.ContainsAny(s, "-+_ ") {
		return Version{}, fmt.Errorf("版本 %q 含非稳定或非法字符", s)
	}
	if !strictVersionPattern.MatchString(s) {
		return Version{}, fmt.Errorf("版本 %q 格式非法", s)
	}
	parts := strings.Split(s, ".")
	if len(parts) > 3 {
		return Version{}, fmt.Errorf("版本 %q 段数过多", s)
	}
	nums := [3]int{}
	for i, p := range parts {
		if len(p) > 1 && strings.HasPrefix(p, "0") {
			return Version{}, fmt.Errorf("版本 %q 含非法前导零", s)
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return Version{}, fmt.Errorf("版本 %q 数字无效", s)
		}
		nums[i] = n
	}
	return Version{Major: nums[0], Minor: nums[1], Patch: nums[2], Raw: s}, nil
}

// extractVersionPattern 匹配任意工具输出中的稳定版本候选项。
var extractVersionPattern = regexp.MustCompile(`[0-9]+\.[0-9]+(?:\.[0-9]+)?`)

// ExtractVersion 从工具版本输出中提取首个稳定版本号。
//
// 参数 raw 为工具原始版本行，例如 "go version go1.22.2 windows/amd64"、
// "rustc 1.96.0 (ac68faa20 2026-05-25)"、"gcc.exe (...) 15.2.0"、
// "clippy 0.1.96"；保留原始版本用于报告。
func ExtractVersion(raw string) (Version, error) {
	if strings.TrimSpace(raw) == "" {
		return Version{}, fmt.Errorf("版本输出为空")
	}
	// 排除明显预览标记的整行。
	lower := strings.ToLower(raw)
	if strings.Contains(lower, "alpha") || strings.Contains(lower, "beta") || strings.Contains(lower, "preview") || strings.Contains(lower, "rc") {
		return Version{}, fmt.Errorf("版本输出 %q 属于预览通道，不参与稳定选择", truncate(raw, 120))
	}
	// 优先匹配带 go 前缀（如 go1.27.5）的稳定版本。
	if m := regexp.MustCompile(`\bgo([0-9]+\.[0-9]+(?:\.[0-9]+)?)\b`).FindStringSubmatch(raw); m != nil {
		return ParseVersion(m[1])
	}
	m := extractVersionPattern.FindString(raw)
	if m == "" {
		return Version{}, fmt.Errorf("版本输出 %q 不含可识别版本号", truncate(raw, 120))
	}
	return ParseVersion(m)
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

// PolicyKind 表示版本策略类型。
type PolicyKind string

const (
	PolicyAuto   PolicyKind = "auto"
	PolicySeries PolicyKind = "series"
	PolicyMajor  PolicyKind = "major"
	PolicyExact  PolicyKind = "exact"
)

// Policy 表示一条版本范围策略。系列按数字元组解释。
type Policy struct {
	Kind  PolicyKind
	Major int
	Minor int
	Patch int
	Raw   string
}

// ParsePolicy 解析配置中的版本策略字符串。
//
// 支持："auto"、"1.27"/"1.27.x"（同义，规范化为 1.27.x）、"7.x"、
// "7.1"（仅 7.1.x）、"1.26.9"（精确单一版本）。拒绝裸数字、空串、
// 比较表达式与预览版本。
func ParsePolicy(s string) (Policy, error) {
	raw := strings.TrimSpace(s)
	if raw == "" {
		return Policy{}, fmt.Errorf("版本策略不能为空")
	}
	if raw == "auto" {
		return Policy{Kind: PolicyAuto, Raw: raw}, nil
	}
	if strings.ContainsAny(raw, "<>=~^* ,|+-_@\\") || strings.Contains(raw, " ") {
		return Policy{}, fmt.Errorf("版本策略 %q 含不支持的运算符或字符", raw)
	}
	parts := strings.Split(raw, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return Policy{}, fmt.Errorf("版本策略 %q 必须为 主版本.x、主版本.次版本、主版本.次版本.x 或三段精确版本", raw)
	}
	for _, p := range parts {
		if p == "x" || p == "X" {
			continue
		}
		if p == "" || len(p) > 1 && strings.HasPrefix(p, "0") {
			return Policy{}, fmt.Errorf("版本策略 %q 含非法数字段 %q", raw, p)
		}
		if _, err := strconv.Atoi(p); err != nil {
			return Policy{}, fmt.Errorf("版本策略 %q 含非法段 %q", raw, p)
		}
	}
	parseNum := func(p string) int {
		n, _ := strconv.Atoi(p)
		return n
	}
	switch {
	case len(parts) == 2:
		if parts[0] == "x" || parts[0] == "X" {
			return Policy{}, fmt.Errorf("版本策略 %q 主版本不能为 x", raw)
		}
		if parts[1] == "x" || parts[1] == "X" {
			return Policy{Kind: PolicyMajor, Major: parseNum(parts[0]), Raw: raw}, nil
		}
		return Policy{Kind: PolicySeries, Major: parseNum(parts[0]), Minor: parseNum(parts[1]), Raw: raw}, nil
	case len(parts) == 3:
		if parts[0] == "x" || parts[0] == "X" || parts[1] == "x" || parts[1] == "X" || parts[2] == "x" || parts[2] == "X" {
			if parts[2] == "x" || parts[2] == "X" {
				if parts[1] == "x" || parts[1] == "X" {
					return Policy{Kind: PolicyMajor, Major: parseNum(parts[0]), Raw: raw}, nil
				}
				return Policy{Kind: PolicySeries, Major: parseNum(parts[0]), Minor: parseNum(parts[1]), Raw: raw}, nil
			}
			return Policy{}, fmt.Errorf("版本策略 %q 通配位置非法", raw)
		}
		return Policy{Kind: PolicyExact, Major: parseNum(parts[0]), Minor: parseNum(parts[1]), Patch: parseNum(parts[2]), Raw: raw}, nil
	}
	return Policy{}, fmt.Errorf("版本策略 %q 无法解析", raw)
}

// Canonical 返回规范化策略文本，1.27 与 1.27.x 均规范化为 1.27.x。
func (p Policy) Canonical() string {
	switch p.Kind {
	case PolicyAuto:
		return "auto"
	case PolicyMajor:
		return fmt.Sprintf("%d.x", p.Major)
	case PolicySeries:
		return fmt.Sprintf("%d.%d.x", p.Major, p.Minor)
	case PolicyExact:
		return fmt.Sprintf("%d.%d.%d", p.Major, p.Minor, p.Patch)
	default:
		return ""
	}
}

// Match 判断稳定版本是否落入策略范围。
func (p Policy) Match(v Version) bool {
	switch p.Kind {
	case PolicyAuto:
		return true
	case PolicyMajor:
		return v.Major == p.Major
	case PolicySeries:
		return v.Major == p.Major && v.Minor == p.Minor
	case PolicyExact:
		return v.Major == p.Major && v.Minor == p.Minor && v.Patch == p.Patch
	default:
		return false
	}
}

// Digest 返回规范化策略的稳定摘要；同系列写法（1.27 与 1.27.x）摘要一致。
func (p Policy) Digest() string {
	sum := sha256.Sum256([]byte("policy:" + p.Canonical()))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Desc 返回用于错误与报告的约束描述。
func (p Policy) Desc() string {
	switch p.Kind {
	case PolicyAuto:
		return "auto"
	case PolicyMajor:
		return fmt.Sprintf("%d.x 稳定系列", p.Major)
	case PolicySeries:
		return fmt.Sprintf("%d.%d.x 系列", p.Major, p.Minor)
	case PolicyExact:
		return fmt.Sprintf("精确版本 %d.%d.%d", p.Major, p.Minor, p.Patch)
	default:
		return "未知策略"
	}
}

// Candidate 表示一个可查本机工具候选。
type Candidate struct {
	Tool      string
	Source    string
	Priority  int // 越小优先级越高：0 项目锁定、1 批准本地、2 用户安装、3 缓存、4 系统
	Path      string
	Digest    string
	Raw       string
	Version   Version
	Verified  bool
	Approved  bool
	Platform  string
	PreRewind bool // 仅实验/诊断用途的候选不得进入稳定选择
}

// Selection 表示一次版本求解结果与淘汰原因。
type Selection struct {
	Selected   *Candidate
	Rejections []string
	Reason     string
}

// Select 按策略与项目最低版本要求从候选中选择工具。
//
// 优先级顺序：受保护精确约束（项目要求）-> 候选优先级 -> 已验证稳定系列 ->
// 最高兼容稳定版本 -> 来源键稳定消歧。任何候选都不能突破项目最低版本。
func Select(tool string, policy Policy, projectMin *Version, candidates []Candidate) Selection {
	res := Selection{}
	resolved := make([]Candidate, 0, len(candidates))
	seen := map[string]bool{}
	for _, c := range candidates {
		key := c.Source + "|" + c.Path + "|" + c.Version.String()
		if seen[key] {
			continue
		}
		seen[key] = true
		if !c.Approved {
			res.Rejections = append(res.Rejections, fmt.Sprintf("%s %s@%s 不可信或未授权（未批准）", c.Source, c.Path, c.Version.String()))
			continue
		}
		if c.PreRewind {
			res.Rejections = append(res.Rejections, fmt.Sprintf("%s %s 属于预览/实验通道", c.Source, c.Version.String()))
			continue
		}
		if c.Version.Major == 0 && c.Version.Minor == 0 && c.Version.Patch == 0 {
			res.Rejections = append(res.Rejections, fmt.Sprintf("%s 版本无法识别", c.Source))
			continue
		}
		if projectMin != nil && c.Version.Compare(*projectMin) < 0 {
			res.Rejections = append(res.Rejections, fmt.Sprintf("%s 版本 %s 低于项目最低要求 %s", c.Source, c.Version.String(), projectMin.String()))
			continue
		}
		if policy.Kind != PolicyAuto && !policy.Match(c.Version) {
			res.Rejections = append(res.Rejections, fmt.Sprintf("%s 版本 %s 不满足策略 %s", c.Source, c.Version.String(), policy.Desc()))
			continue
		}
		resolved = append(resolved, c)
	}
	if len(resolved) == 0 {
		res.Reason = fmt.Sprintf("未找到满足 %s 策略 %s 的可用工具", tool, policy.Desc())
		if projectMin != nil {
			res.Reason += "，项目最低要求 " + projectMin.String()
		}
		if len(res.Rejections) > 0 {
			res.Reason += "；" + strings.Join(res.Rejections, "；")
		}
		return res
	}
	sort.SliceStable(resolved, func(i, j int) bool {
		a, b := resolved[i], resolved[j]
		if policy.Kind == PolicyAuto && a.Verified != b.Verified {
			return a.Verified
		}
		if a.Priority != b.Priority {
			return a.Priority < b.Priority
		}
		if c := a.Version.Compare(b.Version); c != 0 {
			return c > 0
		}
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		return a.Path < b.Path
	})
	chosen := resolved[0]
	res.Selected = &chosen
	return res
}

// ToolPolicy 表示锁中按工具记录的策略条目。
type ToolPolicy struct {
	Tool      string `json:"tool"`
	Policy    string `json:"policy"`
	Digest    string `json:"digest"`
	Mandatory bool   `json:"mandatory,omitempty"`
}
