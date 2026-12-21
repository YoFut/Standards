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

// Coverage 表示单条规则的覆盖状态。
type Coverage struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Files  int    `json:"files"`
	Reason string `json:"reason,omitempty"`
}

// Diagnostic 表示一条规则违规诊断，位置从 1 开始，列为 UTF-8 字节位置。
type Diagnostic struct {
	ID       string `json:"id"`
	Severity string `json:"severity"`
	Path     string `json:"path"`
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
	Symbol   string `json:"symbol,omitempty"`
	Message  string `json:"message"`
	Remedy   string `json:"remedy"`
	Engine   string `json:"engine"`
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
	Kind    string `json:"kind"`
	Rule    string `json:"rule,omitempty"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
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
	Schema          int          `json:"schema"`
	Mode            string       `json:"mode"`
	ReleaseEligible bool         `json:"releaseEligible"`
	ExitCode        int          `json:"exitCode"`
	Coverage        []Coverage   `json:"coverage"`
	Diagnostics     []Diagnostic `json:"diagnostics"`
	Summary         Summary      `json:"summary"`
	Tools           []Tool       `json:"tools"`
	LockDigest      string       `json:"lockDigest,omitempty"`
	Failures        []Failure    `json:"failures"`
	Skipped         []Skipped    `json:"skipped"`
	Exceptions      Counters     `json:"exceptions"`
	Baseline        Counters     `json:"baseline"`
	Notice          string       `json:"notice,omitempty"`
}

// New 创建初始化好空数组的报告对象。
func New(mode string) *Report {
	return &Report{
		Schema:      1,
		Mode:        mode,
		Coverage:    []Coverage{},
		Diagnostics: []Diagnostic{},
		Tools:       []Tool{},
		Failures:    []Failure{},
		Skipped:     []Skipped{},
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
		return r.Coverage[i].ID < r.Coverage[j].ID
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
		return a.Symbol < b.Symbol
	})
	sort.SliceStable(r.Skipped, func(i, j int) bool {
		return r.Skipped[i].ID < r.Skipped[j].ID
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
