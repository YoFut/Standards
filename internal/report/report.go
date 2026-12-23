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

// EvidenceCoverage 表示规则所需的文件覆盖摘要。
type EvidenceCoverage struct {
	DiscoveredFiles int `json:"discoveredFiles,omitempty"`
	AnalyzedFiles   int `json:"analyzedFiles,omitempty"`
	UnknownFiles    int `json:"unknownFiles,omitempty"`
}

// Coverage 表示单条规则在某个工程/目标上的覆盖状态。
type Coverage struct {
	ID                  string            `json:"id"`
	State               string            `json:"state"`
	Files               int               `json:"files"`
	Reason              string            `json:"reason,omitempty"`
	Project             string            `json:"project,omitempty"`
	Target              string            `json:"target,omitempty"`
	Language            string            `json:"language,omitempty"`
	Engine              string            `json:"engine,omitempty"`
	Evidence            string            `json:"evidence,omitempty"`
	Source              string            `json:"source,omitempty"`
	ReasonCode          string            `json:"reasonCode,omitempty"`
	Category            string            `json:"category,omitempty"`
	Stage               string            `json:"stage,omitempty"`
	ActiveSteps         int               `json:"activeSteps,omitempty"`
	DeferredSteps       int               `json:"deferredSteps,omitempty"`
	Steps               []PlanStepStatus  `json:"steps,omitempty"`
	Verdict             string            `json:"verdict,omitempty"`
	AnalysisStatus      string            `json:"analysisStatus,omitempty"`
	RequiredEvidence    []string          `json:"requiredEvidence,omitempty"`
	EvidenceLevel       string            `json:"evidenceLevel,omitempty"`
	MissingCapabilities []string          `json:"missingCapabilities,omitempty"`
	EvidenceCoverage    *EvidenceCoverage `json:"evidenceCoverage,omitempty"`
}

// PlanStepStatus 表示计划规则单步骤在当前阶段的执行状态。
type PlanStepStatus struct {
	Index  int      `json:"index"`
	Op     string   `json:"op"`
	Cases  []string `json:"cases,omitempty"`
	Stage  string   `json:"stage"`
	State  string   `json:"state"`
	Reason string   `json:"reason,omitempty"`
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
	Verdict        string `json:"verdict,omitempty"`
}

// Summary 表示诊断与故障计数。
type Summary struct {
	Forbid          int `json:"forbid"`
	Error           int `json:"error"`
	Warn            int `json:"warn"`
	Failures        int `json:"failures"`
	Violations      int `json:"violations"`
	Planned         int `json:"planned"`
	Partial         int `json:"partial"`
	NotRun          int `json:"notRun"`
	ExecutionFailed int `json:"executionFailed"`
	Deferred        int `json:"deferred"`
	Candidate       int `json:"candidate,omitempty"`
	Unknown         int `json:"unknown,omitempty"`
}

// VerdictCounts 按规则判定状态统计数量（双状态模型之一）。
type VerdictCounts struct {
	Pass          int `json:"pass"`
	Violation     int `json:"violation"`
	Candidate     int `json:"candidate"`
	Unknown       int `json:"unknown"`
	NotApplicable int `json:"notApplicable"`
	Waived        int `json:"waived"`
}

// ExecutionStatusCounts 按分析执行状态统计数量（双状态模型之一）。
type ExecutionStatusCounts struct {
	Complete          int `json:"complete"`
	Partial           int `json:"partial"`
	Unsupported       int `json:"unsupported"`
	ToolchainMismatch int `json:"toolchainMismatch"`
	Untrusted         int `json:"untrusted"`
	Failed            int `json:"failed"`
}

// AnalysisStatusEntry 表示某个能力的分析执行状态与覆盖摘要。
type AnalysisStatusEntry struct {
	Project         string `json:"project,omitempty"`
	Target          string `json:"target,omitempty"`
	Language        string `json:"language,omitempty"`
	Capability      string `json:"capability"`
	Status          string `json:"status"`
	DiscoveredFiles int    `json:"discoveredFiles,omitempty"`
	AnalyzedFiles   int    `json:"analyzedFiles,omitempty"`
	UnknownFiles    int    `json:"unknownFiles,omitempty"`
	Reason          string `json:"reason,omitempty"`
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
	Candidates  []string `json:"candidates,omitempty"`
	// M6.2 候选汇总：默认只展示最佳候选、符合条件数与拒绝数，拒绝明细仅在 verbose/doctor/JSON 展开。
	CandidateCount int    `json:"candidateCount,omitempty"`
	EligibleCount  int    `json:"eligibleCount,omitempty"`
	RejectedCount  int    `json:"rejectedCount,omitempty"`
	BestCandidate  string `json:"bestCandidate,omitempty"`
	BestStatus     string `json:"bestStatus,omitempty"`
	NextStep       string `json:"nextStep,omitempty"`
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

// ExecutionPolicyEvidence 记录本次执行实际生效/未生效的隔离限制。
type ExecutionPolicyEvidence struct {
	Network              string   `json:"network,omitempty"`
	DependencyDownload   string   `json:"dependencyDownload,omitempty"`
	ToolchainAutoInstall string   `json:"toolchainAutoInstall,omitempty"`
	SourceReadonly       bool     `json:"sourceReadonly,omitempty"`
	BuildIsolated        bool     `json:"buildIsolated,omitempty"`
	EnvironmentInherit   string   `json:"environmentInherit,omitempty"`
	EnvironmentAllow     []string `json:"environmentAllow,omitempty"`
	TimeoutSeconds       int      `json:"timeoutSeconds,omitempty"`
	MaxOutputBytes       int      `json:"maxOutputBytes,omitempty"`
	Enforced             []string `json:"enforced,omitempty"`
	NotEnforced          []string `json:"notEnforced,omitempty"`
}

// Execution 记录一次外部工具执行的可审计证据（不包含原始输出）。
type Execution struct {
	Project          string   `json:"project,omitempty"`
	Target           string   `json:"target,omitempty"`
	Rule             string   `json:"rule,omitempty"`
	Tool             string   `json:"tool"`
	Operation        string   `json:"operation"`
	RequestedMode    string   `json:"requestedMode,omitempty"`
	ActualMode       string   `json:"actualMode,omitempty"`
	ToolVersion      string   `json:"toolVersion,omitempty"`
	ToolDigest       string   `json:"toolDigest,omitempty"`
	Runtime          string   `json:"runtime,omitempty"`
	RuntimeDigest    string   `json:"runtimeDigest,omitempty"`
	Entry            string   `json:"entry,omitempty"`
	Source           string   `json:"source,omitempty"`
	ToolchainTarget  string   `json:"toolchainTarget,omitempty"`
	Args             []string `json:"args,omitempty"`
	Includes         []string `json:"includes,omitempty"`
	Macros           []string `json:"macros,omitempty"`
	Files            int      `json:"files"`
	StartedAt        string   `json:"startedAt,omitempty"`
	FinishedAt       string   `json:"finishedAt,omitempty"`
	DurationMs       int64    `json:"durationMs,omitempty"`
	ExitCode         int      `json:"exitCode"`
	ParseStatus      string   `json:"parseStatus"`
	ValidDiagnostics int      `json:"validDiagnostics"`
	FailureCode      string                   `json:"failureCode,omitempty"`
	Reason           string                   `json:"reason,omitempty"`
	Adapter          string                   `json:"adapter,omitempty"`
	ContextDigests   map[string]string        `json:"contextDigests,omitempty"`
	Capabilities     map[string]string        `json:"capabilities,omitempty"`
	Policy           *ExecutionPolicyEvidence `json:"policy,omitempty"`
	OutputDigest     string                   `json:"outputDigest,omitempty"`
}

// ToolchainObservation 表示工程生态与工具链解析摘要（用于终端树与 JSON）。
type ToolchainObservation struct {
	Project      string   `json:"project,omitempty"`
	Target       string   `json:"target,omitempty"`
	Ecosystem    string   `json:"ecosystem"`
	Environment  string   `json:"environment,omitempty"`
	MCU          string   `json:"mcu,omitempty"`
	Architecture string   `json:"architecture,omitempty"`
	Toolchain    string   `json:"toolchain,omitempty"`
	Compiler     string   `json:"compiler,omitempty"`
	Channel      string   `json:"channel,omitempty"`
	RustTarget   string   `json:"rustTarget,omitempty"`
	Provider     string   `json:"provider,omitempty"`
	Kind         string   `json:"kind,omitempty"`
	Approved     bool     `json:"approved"`
	Active       bool     `json:"active,omitempty"`
	Edges        []string `json:"edges,omitempty"`
}

// ToolWarning 表示聚合后的工具链提示（同一工具/原因只输出一次）。
type ToolWarning struct {
	Project string `json:"project,omitempty"`
	Target  string `json:"target,omitempty"`
	Engine  string `json:"engine"`
	Tool    string `json:"tool,omitempty"`
	Title   string `json:"title"`
	Detail  string `json:"detail,omitempty"`
	Impact  string `json:"impact,omitempty"`
	Count   int    `json:"count,omitempty"`
}

// Degraded 表示 auto 模式因可选增强缺失而保留基础结果并降级的记录。
type Degraded struct {
	Project string `json:"project,omitempty"`
	Target  string `json:"target,omitempty"`
	Tool    string `json:"tool"`
	Reason  string `json:"reason"`
}

// Report 表示 yofut check/lint 的单个 JSON/文本报告。
type Report struct {
	Schema          int                    `json:"schema"`
	Mode            string                 `json:"mode"`
	Stage           string                 `json:"stage,omitempty"`
	StageCounts     *StageCounts           `json:"stageCounts,omitempty"`
	AnalysisMode    string                 `json:"analysisMode,omitempty"`
	ReleaseEligible bool                   `json:"releaseEligible"`
	ExitCode        int                    `json:"exitCode"`
	Coverage        []Coverage             `json:"coverage"`
	Diagnostics     []Diagnostic           `json:"diagnostics"`
	Summary         Summary                `json:"summary"`
	Tools           []Tool                 `json:"tools"`
	LockDigest      string                 `json:"lockDigest,omitempty"`
	Failures        []Failure              `json:"failures"`
	Skipped         []Skipped              `json:"skipped"`
	Exceptions      Counters               `json:"exceptions"`
	Baseline        Counters               `json:"baseline"`
	Projects        []ProjectSummary       `json:"projects,omitempty"`
	Targets         []TargetSummary        `json:"targets,omitempty"`
	Resolution      []ResolutionEntry      `json:"resolution,omitempty"`
	Capabilities    []Capability           `json:"capabilities,omitempty"`
	Evidence        []Evidence             `json:"evidence,omitempty"`
	Executions      []Execution            `json:"executions,omitempty"`
	Degraded        []Degraded             `json:"degraded,omitempty"`
	Observations          []ToolchainObservation `json:"observations,omitempty"`
	Warnings              []ToolWarning          `json:"warnings,omitempty"`
	Notice                string                 `json:"notice,omitempty"`
	AnalysisStatus        []AnalysisStatusEntry  `json:"analysisStatus,omitempty"`
	VerdictCounts         *VerdictCounts         `json:"verdictCounts,omitempty"`
	ExecutionStatusCounts *ExecutionStatusCounts `json:"executionStatusCounts,omitempty"`
}

// StageCounts 按规则与步骤统计当前阶段活动/延期数量。
type StageCounts struct {
	Stage         string `json:"stage,omitempty"`
	RulesActive   int    `json:"rulesActive"`
	RulesDeferred int    `json:"rulesDeferred"`
	StepsActive   int    `json:"stepsActive"`
	StepsDeferred int    `json:"stepsDeferred"`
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
	sort.SliceStable(r.Executions, func(i, j int) bool {
		a, b := r.Executions[i], r.Executions[j]
		if a.Target != b.Target {
			return a.Target < b.Target
		}
		if a.Tool != b.Tool {
			return a.Tool < b.Tool
		}
		if a.Operation != b.Operation {
			return a.Operation < b.Operation
		}
		return a.StartedAt < b.StartedAt
	})
	sort.SliceStable(r.Observations, func(i, j int) bool {
		a, b := r.Observations[i], r.Observations[j]
		if a.Target != b.Target {
			return a.Target < b.Target
		}
		if a.Ecosystem != b.Ecosystem {
			return a.Ecosystem < b.Ecosystem
		}
		return a.Environment < b.Environment
	})
	sort.SliceStable(r.Warnings, func(i, j int) bool {
		a, b := r.Warnings[i], r.Warnings[j]
		if a.Target != b.Target {
			return a.Target < b.Target
		}
		if a.Engine != b.Engine {
			return a.Engine < b.Engine
		}
		return a.Title < b.Title
	})
	sort.SliceStable(r.Degraded, func(i, j int) bool {
		a, b := r.Degraded[i], r.Degraded[j]
		if a.Target != b.Target {
			return a.Target < b.Target
		}
		if a.Tool != b.Tool {
			return a.Tool < b.Tool
		}
		return a.Reason < b.Reason
	})
}

// Finalize 计算计数与退出码，退出码优先级为 2 > 1 > 0。
func (r *Report) Finalize(releaseEligible bool) {
	r.dedupe()
	r.Sort()
	r.Summary = Summary{}
	for _, d := range r.Diagnostics {
		if d.Verdict == "candidate" {
			r.Summary.Candidate++
			continue
		}
		switch d.Severity {
		case "forbid":
			r.Summary.Forbid++
		case "error":
			r.Summary.Error++
		case "warn":
			r.Summary.Warn++
		}
	}
	r.Summary.Violations = len(r.Diagnostics) - r.Summary.Candidate
	r.VerdictCounts = nil
	r.ExecutionStatusCounts = nil
	verdicts := &VerdictCounts{}
	execStatus := &ExecutionStatusCounts{}
	hasVerdict := false
	hasExecStatus := false
	for i := range r.Coverage {
		c := &r.Coverage[i]
		category := c.Category
		if category == "" {
			switch c.State {
			case "partial":
				category = "partial"
			case "findings":
				category = "violation"
			case "passed":
				category = "passed"
			case "failed":
				category = "execution_failed"
			case "unsupported":
				if strings.Contains(c.Reason, "计划中") || strings.Contains(c.Reason, "planned") {
					category = "planned"
				} else {
					category = "not_executed"
				}
			case "deferred":
				category = "deferred"
			case "skipped", "not_applicable":
				category = "not_executed"
			}
		}
		c.Category = category
		switch category {
		case "planned":
			r.Summary.Planned++
		case "partial":
			r.Summary.Partial++
		case "not_executed":
			r.Summary.NotRun++
		case "execution_failed":
			r.Summary.ExecutionFailed++
		case "deferred":
			r.Summary.Deferred++
		}
		if c.Verdict != "" {
			hasVerdict = true
			switch c.Verdict {
			case "pass":
				verdicts.Pass++
			case "violation":
				verdicts.Violation++
			case "candidate":
				verdicts.Candidate++
			case "unknown":
				verdicts.Unknown++
				r.Summary.Unknown++
			case "not_applicable":
				verdicts.NotApplicable++
			case "waived":
				verdicts.Waived++
			}
		}
		if c.AnalysisStatus != "" {
			hasExecStatus = true
			switch c.AnalysisStatus {
			case "complete":
				execStatus.Complete++
			case "partial":
				execStatus.Partial++
			case "unsupported":
				execStatus.Unsupported++
			case "toolchain_mismatch":
				execStatus.ToolchainMismatch++
			case "untrusted":
				execStatus.Untrusted++
			case "failed":
				execStatus.Failed++
			}
		}
	}
	if hasVerdict {
		r.VerdictCounts = verdicts
	}
	if hasExecStatus {
		r.ExecutionStatusCounts = execStatus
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
	// 发布资格与退出码严格一致：退出码非 0 时不得声明可发布。
	if r.ExitCode != 0 {
		r.ReleaseEligible = false
	}
}

// dedupe 去除完全重复的故障、覆盖、跳过、诊断、降级与执行记录，保持稳定顺序。
func (r *Report) dedupe() {
	seenFail := map[string]bool{}
	fails := make([]Failure, 0, len(r.Failures))
	for _, f := range r.Failures {
		key := strings.Join([]string{f.Kind, f.Rule, f.Path, f.Message, f.Project, f.Target, f.ReasonCode}, "|")
		if seenFail[key] {
			continue
		}
		seenFail[key] = true
		fails = append(fails, f)
	}
	r.Failures = fails
	seenCov := map[string]bool{}
	covs := make([]Coverage, 0, len(r.Coverage))
	for _, c := range r.Coverage {
		key := strings.Join([]string{c.Project, c.Target, c.ID}, "|")
		if seenCov[key] {
			continue
		}
		seenCov[key] = true
		covs = append(covs, c)
	}
	r.Coverage = covs
	seenDiag := map[string]bool{}
	diags := make([]Diagnostic, 0, len(r.Diagnostics))
	for _, d := range r.Diagnostics {
		key := strings.Join([]string{d.ID, d.Severity, d.Path, fmt.Sprint(d.Line), fmt.Sprint(d.Column), strings.ReplaceAll(d.Symbol, "::", "."), d.Project, d.Target}, "|")
		if seenDiag[key] {
			continue
		}
		seenDiag[key] = true
		diags = append(diags, d)
	}
	r.Diagnostics = diags
	seenSkip := map[string]bool{}
	skips := make([]Skipped, 0, len(r.Skipped))
	for _, sk := range r.Skipped {
		key := sk.ID + "|" + sk.Reason
		if seenSkip[key] {
			continue
		}
		seenSkip[key] = true
		skips = append(skips, sk)
	}
	r.Skipped = skips
	seenDeg := map[string]bool{}
	degs := make([]Degraded, 0, len(r.Degraded))
	for _, d := range r.Degraded {
		key := d.Project + "|" + d.Target + "|" + d.Tool + "|" + d.Reason
		if seenDeg[key] {
			continue
		}
		seenDeg[key] = true
		degs = append(degs, d)
	}
	r.Degraded = degs
	seenExec := map[string]bool{}
	execs := make([]Execution, 0, len(r.Executions))
	for _, e := range r.Executions {
		key := strings.Join([]string{e.Project, e.Target, e.Rule, e.Tool, e.Operation, e.ActualMode, e.ToolVersion, e.ToolDigest, e.Entry, e.ParseStatus, fmt.Sprint(e.ExitCode), fmt.Sprint(e.ValidDiagnostics)}, "|")
		if seenExec[key] {
			continue
		}
		seenExec[key] = true
		execs = append(execs, e)
	}
	r.Executions = execs
	seenObs := map[string]bool{}
	obs := make([]ToolchainObservation, 0, len(r.Observations))
	for _, o := range r.Observations {
		key := o.Target + "|" + o.Ecosystem + "|" + o.Environment + "|" + o.MCU + "|" + o.Channel + "|" + o.RustTarget + "|" + fmt.Sprint(o.Approved)
		if seenObs[key] {
			continue
		}
		seenObs[key] = true
		obs = append(obs, o)
	}
	r.Observations = obs
	seenWarn := map[string]bool{}
	warns := make([]ToolWarning, 0, len(r.Warnings))
	for _, w := range r.Warnings {
		key := w.Target + "|" + w.Engine + "|" + w.Title + "|" + w.Detail
		if seenWarn[key] {
			continue
		}
		seenWarn[key] = true
		warns = append(warns, w)
	}
	r.Warnings = warns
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
	if r.Summary.Candidate > 0 || r.Summary.Unknown > 0 {
		fmt.Fprintf(&b, "双状态摘要: candidate=%d, unknown=%d\n", r.Summary.Candidate, r.Summary.Unknown)
	}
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
		verdict := ""
		if c.Verdict != "" {
			verdict = "，判定=" + c.Verdict
		}
		if c.Reason != "" {
			fmt.Fprintf(&b, "  %s: %s，文件 %d%s，%s\n", c.ID, c.State, c.Files, verdict, c.Reason)
		} else {
			fmt.Fprintf(&b, "  %s: %s，文件 %d%s\n", c.ID, c.State, c.Files, verdict)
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
