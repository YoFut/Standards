// Package report 定义 yofut 的结构化报告、JSON 输出与中文文本渲染。
//
// 文件类型：报告模型与输出层
//
// 用法：
//
//	rep := report.New("check")
//	rep.Diagnostics = append(rep.Diagnostics, ...)
//	rep.Finalize(releaseEligible)
//	data, _ := rep.JSON()
package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Coverage 表示单条规则在某个工程/目标上的覆盖状态。
type Coverage struct {
	ID         string `json:"id"`
	State      string `json:"state"`
	Files      int    `json:"files"`
	Reason     string `json:"reason,omitempty"`
	Project    string `json:"project,omitempty"`
	Target     string `json:"target,omitempty"`
	Language   string `json:"language,omitempty"`
	Engine     string `json:"engine,omitempty"`
	Evidence   string `json:"evidence,omitempty"`
	Source     string `json:"source,omitempty"`
	ReasonCode string `json:"reasonCode,omitempty"`
}

// Diagnostic 表示一条规则违规诊断，位置从 1 开始，列为 UTF-8 字节位置。
type Diagnostic struct {
	ID             string `json:"id"`
	Severity       string `json:"severity"`
	Path           string `json:"path"`
	Line           int    `json:"line,omitempty"`
	Column         int    `json:"column,omitempty"`
	Symbol         string `json:"symbol,omitempty"`
	Message        string `json:"message"`
	Remedy         string `json:"remedy"`
	Engine         string `json:"engine"`
	Project        string `json:"project,omitempty"`
	Target         string `json:"target,omitempty"`
	EvidenceSource string `json:"evidenceSource,omitempty"`
}

// Summary 表示诊断与故障计数。
type Summary struct {
	Forbid   int `json:"forbid"`
	Error    int `json:"error"`
	Warn     int `json:"warn"`
	Failures int `json:"failures"`
}

// Tool 表示报告记录的检查工具版本与摘要。
type Tool struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Digest  string `json:"digest,omitempty"`
}

// Failure 表示调用、配置、锁、覆盖、工具或内部故障。
type Failure struct {
	Kind       string `json:"kind"`
	Rule       string `json:"rule,omitempty"`
	Path       string `json:"path,omitempty"`
	Message    string `json:"message"`
	Project    string `json:"project,omitempty"`
	Target     string `json:"target,omitempty"`
	ReasonCode string `json:"reasonCode,omitempty"`
}

// ProjectSummary 表示报告中的工程归属摘要。
type ProjectSummary struct {
	Name    string   `json:"name"`
	Root    string   `json:"root"`
	Kind    string   `json:"kind"`
	Targets []string `json:"targets"`
	Presets []string `json:"presets"`
}

// TargetSummary 表示报告中的检查目标摘要。
type TargetSummary struct {
	Name      string            `json:"name"`
	Project   string            `json:"project"`
	Root      string            `json:"root"`
	Kind      string            `json:"kind"`
	Languages []string          `json:"languages"`
	Files     int               `json:"files"`
	Presets   []string          `json:"presets"`
	Toolchain map[string]string `json:"toolchain,omitempty"`
	Ambiguous bool              `json:"ambiguous,omitempty"`
	Ownership string            `json:"ownership,omitempty"`
}

// ResolutionEntry 表示一次工具版本求解与选择记录。
type ResolutionEntry struct {
	Target      string   `json:"target,omitempty"`
	Tool        string   `json:"tool"`
	Requirement string   `json:"requirement"`
	Policy      string   `json:"policy"`
	Selected    string   `json:"selected,omitempty"`
	Version     string   `json:"version,omitempty"`
	Digest      string   `json:"digest,omitempty"`
	Source      string   `json:"source,omitempty"`
	Status      string   `json:"status"`
	Reason      string   `json:"reason,omitempty"`
	Rejections  []string `json:"rejections,omitempty"`
}

// Capability 表示目标所需能力的探测结果。
type Capability struct {
	Target    string `json:"target,omitempty"`
	Tool      string `json:"tool"`
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Available bool   `json:"available"`
	Optional  bool   `json:"optional,omitempty"`
	Version   string `json:"version,omitempty"`
	Digest    string `json:"digest,omitempty"`
	Source    string `json:"source,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// Evidence 表示规则执行所依据的证据来源与分析层级。
type Evidence struct {
	Target string `json:"target,omitempty"`
	Rule   string `json:"rule,omitempty"`
	Engine string `json:"engine,omitempty"`
	Kind   string `json:"kind"`
	Level  string `json:"level"`
	Source string `json:"source,omitempty"`
	Path   string `json:"path,omitempty"`
	Detail string `json:"detail,omitempty"`
	Native bool   `json:"native,omitempty"`
}

// Skipped 表示被跳过或未执行的规则项。
type Skipped struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// Counters 表示例外或基线命中计数。
type Counters struct {
	Hits int `json:"hits"`
}

// Report 表示 yofut check/lint 的单个 JSON/文本报告。
type Report struct {
	Schema          int               `json:"schema"`
	Mode            string            `json:"mode"`
	AnalysisMode    string            `json:"analysisMode,omitempty"`
	ReleaseEligible bool              `json:"releaseEligible"`
	ExitCode        int               `json:"exitCode"`
	Coverage        []Coverage        `json:"coverage"`
	Diagnostics     []Diagnostic      `json:"diagnostics"`
	Summary         Summary           `json:"summary"`
	Tools           []Tool            `json:"tools"`
	LockDigest      string            `json:"lockDigest,omitempty"`
	Failures        []Failure         `json:"failures"`
	Skipped         []Skipped         `json:"skipped"`
	Exceptions      Counters          `json:"exceptions"`
	Baseline        Counters          `json:"baseline"`
	Projects        []ProjectSummary  `json:"projects,omitempty"`
	Targets         []TargetSummary   `json:"targets,omitempty"`
	Resolution      []ResolutionEntry `json:"resolution,omitempty"`
	Capabilities    []Capability      `json:"capabilities,omitempty"`
	Evidence        []Evidence        `json:"evidence,omitempty"`
	Notice          string            `json:"notice,omitempty"`
}

// New 创建初始化好空数组的报告对象。
func New(mode string) *Report {
	return &Report{
		Schema:       1,
		Mode:         mode,
		AnalysisMode: "auto",
		Coverage:     []Coverage{},
		Diagnostics:  []Diagnostic{},
		Tools:        []Tool{},
		Failures:     []Failure{},
		Skipped:      []Skipped{},
	}
}

// AddFailure 追加一条故障记录。
func (r *Report) AddFailure(kind, rule, path, message string) {
	r.Failures = append(r.Failures, Failure{Kind: kind, Rule: rule, Path: path, Message: message})
}

// Sort 按契约对覆盖项与诊断排序。
//
// 诊断按路径、行、列、ID、符号排序；覆盖与跳过项按规则 ID 排序。
func (r *Report) Sort() {
	sort.SliceStable(r.Coverage, func(i, j int) bool {
		a, b := r.Coverage[i], r.Coverage[j]
		if a.Project != b.Project {
			return a.Project < b.Project
		}
		if a.Target != b.Target {
			return a.Target < b.Target
		}
		return a.ID < b.ID
	})
	sort.SliceStable(r.Diagnostics, func(i, j int) bool {
		a, b := r.Diagnostics[i], r.Diagnostics[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Column != b.Column {
			return a.Column < b.Column
		}
		if a.ID != b.ID {
			return a.ID < b.ID
		}
		if a.Symbol != b.Symbol {
			return a.Symbol < b.Symbol
		}
		if a.Project != b.Project {
			return a.Project < b.Project
		}
		return a.Target < b.Target
	})
	sort.SliceStable(r.Skipped, func(i, j int) bool {
		return r.Skipped[i].ID < r.Skipped[j].ID
	})
	sort.SliceStable(r.Projects, func(i, j int) bool { return r.Projects[i].Name < r.Projects[j].Name })
	sort.SliceStable(r.Targets, func(i, j int) bool {
		if r.Targets[i].Project != r.Targets[j].Project {
			return r.Targets[i].Project < r.Targets[j].Project
		}
		return r.Targets[i].Name < r.Targets[j].Name
	})
	sort.SliceStable(r.Resolution, func(i, j int) bool {
		a, b := r.Resolution[i], r.Resolution[j]
		if a.Target != b.Target {
			return a.Target < b.Target
		}
		if a.Tool != b.Tool {
			return a.Tool < b.Tool
		}
		return a.Policy < b.Policy
	})
	sort.SliceStable(r.Capabilities, func(i, j int) bool {
		a, b := r.Capabilities[i], r.Capabilities[j]
		if a.Tool != b.Tool {
			return a.Tool < b.Tool
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Target < b.Target
	})
	sort.SliceStable(r.Evidence, func(i, j int) bool {
		a, b := r.Evidence[i], r.Evidence[j]
		if a.Target != b.Target {
			return a.Target < b.Target
		}
		if a.Rule != b.Rule {
			return a.Rule < b.Rule
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Path < b.Path
	})
	sort.SliceStable(r.Failures, func(i, j int) bool {
		a, b := r.Failures[i], r.Failures[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Rule != b.Rule {
			return a.Rule < b.Rule
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Message < b.Message
	})
}

// Finalize 计算计数与退出码，退出码优先级为 2 > 1 > 0。
func (r *Report) Finalize(releaseEligible bool) {
	r.Sort()
	r.Summary = Summary{}
	for _, d := range r.Diagnostics {
		switch d.Severity {
		case "forbid":
			r.Summary.Forbid++
		case "error":
			r.Summary.Error++
		case "warn":
			r.Summary.Warn++
		}
	}
	r.Summary.Failures = len(r.Failures)
	r.ReleaseEligible = releaseEligible
	switch {
	case len(r.Failures) > 0:
		r.ExitCode = 2
	case r.Summary.Forbid > 0 || r.Summary.Error > 0:
		r.ExitCode = 1
	default:
		r.ExitCode = 0
	}
}

// JSON 输出单个 JSON 对象，不混入日志，且不转义中文。
func (r *Report) JSON() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(r); err != nil {
		return nil, fmt.Errorf("编码报告失败: %w", err)
	}
	return buf.Bytes(), nil
}

// Text 渲染中文文本报告。
func (r *Report) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "模式: %s\n", r.Mode)
	if r.AnalysisMode != "" {
		fmt.Fprintf(&b, "分析模式: %s\n", r.AnalysisMode)
	}
	if r.Notice != "" {
		fmt.Fprintf(&b, "说明: %s\n", r.Notice)
	}
	fmt.Fprintf(&b, "退出码: %d（forbid=%d, error=%d, warn=%d, failures=%d）\n",
		r.ExitCode, r.Summary.Forbid, r.Summary.Error, r.Summary.Warn, r.Summary.Failures)
	if r.LockDigest != "" {
		fmt.Fprintf(&b, "锁摘要: %s\n", r.LockDigest)
	}
	if len(r.Tools) > 0 {
		b.WriteString("工具:\n")
		for _, t := range r.Tools {
			fmt.Fprintf(&b, "  %s: %s\n", t.Name, t.Version)
		}
	}
	b.WriteString("规则覆盖:\n")
	for _, c := range r.Coverage {
		if c.Reason != "" {
			fmt.Fprintf(&b, "  %s: %s，文件 %d，%s\n", c.ID, c.State, c.Files, c.Reason)
		} else {
			fmt.Fprintf(&b, "  %s: %s，文件 %d\n", c.ID, c.State, c.Files)
		}
	}
	if len(r.Targets) > 0 {
		b.WriteString("目标:\n")
		for _, t := range r.Targets {
			fmt.Fprintf(&b, "  %s（%s/%s，%s，文件 %d）\n", t.Name, t.Project, t.Kind, t.Root, t.Files)
		}
	}
	if len(r.Capabilities) > 0 {
		b.WriteString("能力:\n")
		for _, c := range r.Capabilities {
			state := "不可用"
			if c.Available {
				state = "可用"
			}
			opt := ""
			if c.Optional {
				opt = "（可选增强）"
			}
			fmt.Fprintf(&b, "  %s %s: %s%s", c.Tool, c.Name, state, opt)
			if c.Reason != "" {
				fmt.Fprintf(&b, "，%s", c.Reason)
			}
			b.WriteString("\n")
		}
	}
	if len(r.Diagnostics) > 0 {
		b.WriteString("诊断:\n")
		for _, d := range r.Diagnostics {
			loc := d.Path
			if d.Line > 0 {
				loc = fmt.Sprintf("%s:%d:%d", d.Path, d.Line, d.Column)
			}
			sym := ""
			if d.Symbol != "" {
				sym = d.Symbol + " "
			}
			fmt.Fprintf(&b, "  %s [%s] %s %s: %s；修复: %s\n", loc, d.Severity, d.ID, sym, d.Message, d.Remedy)
		}
	}
	if len(r.Skipped) > 0 {
		b.WriteString("跳过项:\n")
		for _, s := range r.Skipped {
			fmt.Fprintf(&b, "  %s: %s\n", s.ID, s.Reason)
		}
	}
	if len(r.Failures) > 0 {
		b.WriteString("失败:\n")
		for _, f := range r.Failures {
			extra := ""
			if f.Rule != "" {
				extra += " 规则=" + f.Rule
			}
			if f.Path != "" {
				extra += " 路径=" + f.Path
			}
			fmt.Fprintf(&b, "  [%s]%s %s\n", f.Kind, extra, f.Message)
		}
	}
	fmt.Fprintf(&b, "例外命中: %d，基线命中: %d\n", r.Exceptions.Hits, r.Baseline.Hits)
	return b.String()
}
