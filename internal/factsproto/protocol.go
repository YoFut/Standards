// Package factsproto 定义 YoFut 统一事实协议 v1：严格 JSON 解析、语义校验、
// 能力状态、确定性摘要、事实合并与适配器调用协议。
//
// 文件类型：协议模型与校验
//
// 用法：
//
//	facts, issues := factsproto.Parse(data, factsproto.DefaultLimits())
//	sum := facts.Digest()
package factsproto

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

const (
	// SchemaVersion 表示当前事实协议版本。
	SchemaVersion = 1
	// ProtocolName 表示适配器声明的协议标识。
	ProtocolName = "yofut.facts/v1"
)

// CapabilityStatus 表示单项能力状态。
type CapabilityStatus string

const (
	StatusComplete    CapabilityStatus = "complete"
	StatusPartial     CapabilityStatus = "partial"
	StatusUnavailable CapabilityStatus = "unavailable"
	StatusUnsupported CapabilityStatus = "unsupported"
	StatusFailed      CapabilityStatus = "failed"
)

// validStatuses 是协议允许的能力状态集合。
var validStatuses = map[string]bool{
	string(StatusComplete):    true,
	string(StatusPartial):     true,
	string(StatusUnavailable): true,
	string(StatusUnsupported): true,
	string(StatusFailed):      true,
}

// AllowedLanguages 是事实协议允许的语言标识。
var allowedLanguages = map[string]bool{
	"go": true, "rust": true, "c": true, "cpp": true,
	"typescript": true, "javascript": true,
}

// Adapter 表示事实产出适配器身份。
type Adapter struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Protocol string `json:"protocol"`
}

// Toolchain 表示产出事实所用的工具链身份。
type Toolchain struct {
	Name       string `json:"name"`
	Version    string `json:"version,omitempty"`
	RawVersion string `json:"rawVersion,omitempty"`
	Digest     string `json:"digest"`
	Path       string `json:"path,omitempty"`
	Source     string `json:"source,omitempty"`
}

// Context 记录影响语义的构建上下文；不同语言按需填充字段。
type Context struct {
	Root            string         `json:"root,omitempty"`
	Target          string         `json:"target,omitempty"`
	Edition         string         `json:"edition,omitempty"`
	Profile         string         `json:"profile,omitempty"`
	Features        []string       `json:"features,omitempty"`
	Standard        string         `json:"standard,omitempty"`
	Compiler        string         `json:"compiler,omitempty"`
	Environment     string         `json:"environment,omitempty"`
	ModulePath      string         `json:"modulePath,omitempty"`
	GoVersion       string         `json:"goVersion,omitempty"`
	GOOS            string         `json:"goos,omitempty"`
	GOARCH          string         `json:"goarch,omitempty"`
	BuildTags       []string       `json:"buildTags,omitempty"`
	CGO             bool           `json:"cgo,omitempty"`
	GoWorkDigest    string         `json:"goWorkDigest,omitempty"`
	ReplaceDigest   string         `json:"replaceDigest,omitempty"`
	TSVersion       string         `json:"tsVersion,omitempty"`
	NodeVersion     string         `json:"nodeVersion,omitempty"`
	VueTSCVersion   string         `json:"vueTscVersion,omitempty"`
	TSConfigDigest  string         `json:"tsconfigDigest,omitempty"`
	ConfigDigest    string         `json:"configDigest,omitempty"`
	DefinesDigest   string         `json:"definesDigest,omitempty"`
	IncludeDigest   string         `json:"includeDigest,omitempty"`
	ArgumentsDigest string         `json:"argumentsDigest,omitempty"`
	SDKDigest       string         `json:"sdkDigest,omitempty"`
	Ext             map[string]any `json:"ext,omitempty"`
}

// Capabilities 描述适配器在声明范围内可提供的能力。
type Capabilities struct {
	Syntax             string `json:"syntax,omitempty"`
	NativeDiagnostics  string `json:"nativeDiagnostics,omitempty"`
	TypeInformation    string `json:"typeInformation,omitempty"`
	ResolvedSymbols    string `json:"resolvedSymbols,omitempty"`
	ResolvedCalls      string `json:"resolvedCalls,omitempty"`
	CallGraph          string `json:"callGraph,omitempty"`
	ConstantEvaluation string `json:"constantEvaluation,omitempty"`
	ArrayBoundKind     string `json:"arrayBoundKind,omitempty"`
	Dataflow           string `json:"dataflow,omitempty"`
}

// Coverage 描述文件覆盖范围；discovered = analyzed + excluded + unknown。
type Coverage struct {
	DiscoveredFiles int      `json:"discoveredFiles"`
	AnalyzedFiles   int      `json:"analyzedFiles"`
	ExcludedFiles   int      `json:"excludedFiles"`
	UnknownFiles    int      `json:"unknownFiles"`
	Packages        []string `json:"packages,omitempty"`
	UnknownReasons  []string `json:"unknownReasons,omitempty"`
}

// Location 表示从 1 开始的源码位置。
type Location struct {
	Path   string `json:"path"`
	Line   int    `json:"line,omitempty"`
	Column int    `json:"column,omitempty"`
}

// Diagnostic 表示一条原生工具或适配器诊断。
type Diagnostic struct {
	ID         string `json:"id,omitempty"`
	Severity   string `json:"severity"`
	Path       string `json:"path"`
	Line       int    `json:"line,omitempty"`
	Column     int    `json:"column,omitempty"`
	EndLine    int    `json:"endLine,omitempty"`
	EndColumn  int    `json:"endColumn,omitempty"`
	Code       string `json:"code,omitempty"`
	Message    string `json:"message"`
	Tool       string `json:"tool,omitempty"`
	Confidence string `json:"confidence,omitempty"`
	RawDigest  string `json:"rawDigest,omitempty"`
}

// SymbolSource 表示符号来源归类。
type SymbolSource struct {
	Kind    string `json:"kind"`
	Package string `json:"package,omitempty"`
}

// Symbol 表示解析后的符号事实。
type Symbol struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	QualifiedName string        `json:"qualifiedName,omitempty"`
	Kind          string        `json:"kind"`
	Language      string        `json:"language,omitempty"`
	Type          string        `json:"type,omitempty"`
	ReceiverType  string        `json:"receiverType,omitempty"`
	Declaration   *Location     `json:"declaration,omitempty"`
	Source        *SymbolSource `json:"source,omitempty"`
	Attributes    []string      `json:"attributes,omitempty"`
}

// CallTarget 表示一次调用的解析目标状态。
type CallTarget struct {
	Status   string `json:"status"`
	SymbolID string `json:"symbolId,omitempty"`
	Source   string `json:"source,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// CallEdge 表示调用图中一条有向边；动态/接口分派以 status=dynamic 保留未知。
type CallEdge struct {
	From   string   `json:"from"`
	To     string   `json:"to"`
	Site   Location `json:"site,omitempty"`
	Status string   `json:"status"`
}

// Call 表示调用点及其目标解析结果。
type Call struct {
	Site         Location   `json:"site"`
	CalleeName   string     `json:"calleeName"`
	ReceiverType string     `json:"receiverType,omitempty"`
	Target       CallTarget `json:"target"`
	Arguments    int        `json:"arguments,omitempty"`
	Reason       string     `json:"reason,omitempty"`
}

// TypeFact 表示类型、常量或数组边界等语义事实。
type TypeFact struct {
	Path         string `json:"path"`
	Line         int    `json:"line,omitempty"`
	Column       int    `json:"column,omitempty"`
	Expression   string `json:"expression,omitempty"`
	Type         string `json:"type,omitempty"`
	Kind         string `json:"kind,omitempty"`
	BoundKind    string `json:"boundKind,omitempty"`
	Value        *int64 `json:"value,omitempty"`
	ToolEvidence string `json:"toolEvidence,omitempty"`
}

// Constant 表示编译期常量求值结果。
type Constant struct {
	Path         string `json:"path"`
	Line         int    `json:"line,omitempty"`
	Column       int    `json:"column,omitempty"`
	Name         string `json:"name,omitempty"`
	Expression   string `json:"expression,omitempty"`
	Kind         string `json:"kind,omitempty"`
	Value        *int64 `json:"value,omitempty"`
	ToolEvidence string `json:"toolEvidence,omitempty"`
}

// FlowEndpoint 表示数据流端点。
type FlowEndpoint struct {
	Symbol string    `json:"symbol,omitempty"`
	API    string    `json:"api,omitempty"`
	Site   *Location `json:"site,omitempty"`
}

// Guard 表示数据流上的保护条件及是否证明成立。
type Guard struct {
	Name   string `json:"name"`
	Proven bool   `json:"proven"`
}

// Dataflow 表示一条源到汇的数据流证明。
type Dataflow struct {
	Source FlowEndpoint `json:"source"`
	Sink   FlowEndpoint `json:"sink"`
	Path   []Location   `json:"path,omitempty"`
	Guards []Guard      `json:"guards,omitempty"`
	Status string       `json:"status"`
}

// UnknownEdge 表示未解析或动态分派等未知边。
type UnknownEdge struct {
	Kind    string   `json:"kind"`
	Site    Location `json:"site"`
	Detail  string   `json:"detail,omitempty"`
	Affects []string `json:"affects,omitempty"`
}

// Issue 表示冲突或适配器层问题。
type Issue struct {
	Kind    string   `json:"kind"`
	Path    string   `json:"path,omitempty"`
	Line    int      `json:"line,omitempty"`
	Column  int      `json:"column,omitempty"`
	Detail  string   `json:"detail,omitempty"`
	Affects []string `json:"affects,omitempty"`
}

// Facts 表示单个适配器对单个语言目标输出的事实集合。
type Facts struct {
	SchemaVersion int           `json:"schemaVersion"`
	Language      string        `json:"language"`
	Adapter       Adapter       `json:"adapter"`
	Toolchain     Toolchain     `json:"toolchain"`
	Context       Context       `json:"context"`
	Capabilities  Capabilities  `json:"capabilities"`
	Coverage      Coverage      `json:"coverage"`
	Diagnostics   []Diagnostic  `json:"diagnostics"`
	Symbols       []Symbol      `json:"symbols"`
	Types         []TypeFact    `json:"types"`
	Calls         []Call        `json:"calls"`
	CallTargets   []CallTarget  `json:"callTargets"`
	CallGraph     []CallEdge    `json:"callGraph,omitempty"`
	Constants     []Constant    `json:"constants"`
	Dataflow      []Dataflow    `json:"dataflow"`
	UnknownEdges  []UnknownEdge `json:"unknownEdges"`
	Issues        []Issue       `json:"issues"`
}

// New 创建带合法版本与空数组的 Facts。
func New(language string) *Facts {
	return &Facts{
		SchemaVersion: SchemaVersion,
		Language:      language,
		Diagnostics:   []Diagnostic{},
		Symbols:       []Symbol{},
		Types:         []TypeFact{},
		Calls:         []Call{},
		CallTargets:   []CallTarget{},
		CallGraph:     []CallEdge{},
		Constants:     []Constant{},
		Dataflow:      []Dataflow{},
		UnknownEdges:  []UnknownEdge{},
		Issues:        []Issue{},
	}
}

// Validate 返回协议与语义问题列表；为空表示通过。
func (f *Facts) Validate() []string {
	var issues []string
	add := func(format string, args ...any) {
		if len(issues) < 128 {
			issues = append(issues, fmt.Sprintf(format, args...))
		}
	}
	if f == nil {
		return []string{"事实对象为空"}
	}
	if f.SchemaVersion != SchemaVersion {
		add("schemaVersion 值 %d 不受支持，应为 %d", f.SchemaVersion, SchemaVersion)
	}
	if !allowedLanguages[f.Language] {
		add("language 值 %q 不受支持", f.Language)
	}
	if strings.TrimSpace(f.Adapter.Name) == "" {
		add("adapter.name 不能为空")
	}
	if strings.TrimSpace(f.Adapter.Version) == "" {
		add("adapter.version 不能为空")
	}
	if f.Adapter.Protocol != ProtocolName {
		add("adapter.protocol 值 %q 不受支持，应为 %q", f.Adapter.Protocol, ProtocolName)
	}
	if strings.TrimSpace(f.Toolchain.Name) == "" {
		add("toolchain.name 不能为空")
	}
	if !validToolchainDigest(f.Toolchain.Digest) {
		add("toolchain.digest 非法: %q", f.Toolchain.Digest)
	}
	if strings.TrimSpace(f.Context.Root) == "" {
		add("context.root 不能为空")
	}
	for _, key := range sortedKeys(f.Context.Ext) {
		if !strings.HasPrefix(key, "ext.") {
			add("context.ext 键 %q 必须使用 ext. 命名空间", key)
		}
	}
	f.Capabilities.validate(add)
	if err := f.Coverage.validate(); err != "" {
		add("%s", err)
	}
	for i, d := range f.Diagnostics {
		if d.Severity != "error" && d.Severity != "warning" && d.Severity != "note" {
			add("diagnostics[%d].severity 值 %q 非法", i, d.Severity)
		}
		if strings.TrimSpace(d.Path) == "" {
			add("diagnostics[%d].path 不能为空", i)
		}
		if d.Line < 0 || d.Column < 0 {
			add("diagnostics[%d] 位置不能为负", i)
		}
		if d.EndLine > 0 && d.Line > 0 && d.EndLine < d.Line {
			add("diagnostics[%d] endLine 小于 line", i)
		}
		if d.Confidence != "" && d.Confidence != "high" && d.Confidence != "medium" && d.Confidence != "low" {
			add("diagnostics[%d].confidence 值 %q 非法", i, d.Confidence)
		}
		if strings.TrimSpace(d.Message) == "" {
			add("diagnostics[%d].message 不能为空", i)
		}
	}
	for i, s := range f.Symbols {
		if strings.TrimSpace(s.ID) == "" || strings.TrimSpace(s.Name) == "" {
			add("symbols[%d] 缺少 id 或 name", i)
		}
		if !validSymbolKinds[s.Kind] {
			add("symbols[%d].kind 值 %q 非法", i, s.Kind)
		}
		if s.Language != "" && !allowedLanguages[s.Language] {
			add("symbols[%d].language 值 %q 非法", i, s.Language)
		}
	}
	for i, t := range f.Types {
		if strings.TrimSpace(t.Path) == "" {
			add("types[%d].path 不能为空", i)
		}
		if t.BoundKind != "" && t.BoundKind != "compile_time_constant" && t.BoundKind != "runtime_value" && t.BoundKind != "unknown" {
			add("types[%d].boundKind 值 %q 非法", i, t.BoundKind)
		}
	}
	for i, e := range f.CallGraph {
		if strings.TrimSpace(e.From) == "" || strings.TrimSpace(e.To) == "" {
			add("callGraph[%d] 缺少 from 或 to", i)
		}
		if !validCallStatus[e.Status] {
			add("callGraph[%d].status 值 %q 非法", i, e.Status)
		}
	}
	for i, c := range f.Calls {
		if strings.TrimSpace(c.Site.Path) == "" || strings.TrimSpace(c.CalleeName) == "" {
			add("calls[%d] 缺少 site.path 或 calleeName", i)
		}
		if !validCallStatus[c.Target.Status] {
			add("calls[%d].target.status 值 %q 非法", i, c.Target.Status)
		}
		if c.Arguments < 0 {
			add("calls[%d].arguments 不能为负", i)
		}
	}
	for i, u := range f.UnknownEdges {
		if !validUnknownKinds[u.Kind] {
			add("unknownEdges[%d].kind 值 %q 非法", i, u.Kind)
		}
		if strings.TrimSpace(u.Site.Path) == "" {
			add("unknownEdges[%d].site.path 不能为空", i)
		}
	}
	for i, d := range f.Dataflow {
		if d.Status != "proven" && d.Status != "partial" && d.Status != "unknown" {
			add("dataflow[%d].status 值 %q 非法", i, d.Status)
		}
	}
	for i, is := range f.Issues {
		if strings.TrimSpace(is.Kind) == "" {
			add("issues[%d].kind 不能为空", i)
		}
	}
	return issues
}

var validSymbolKinds = map[string]bool{
	"function": true, "method": true, "type": true, "field": true,
	"module": true, "interface": true, "constant": true, "variable": true,
	"struct": true, "enum": true, "trait": true, "class": true,
}

var validCallStatus = map[string]bool{
	"resolved": true, "ambiguous": true, "dynamic": true, "external": true, "unresolved": true,
}

var validUnknownKinds = map[string]bool{
	"unresolved_call": true, "dynamic_dispatch": true, "macro_unexpanded": true,
	"tool_limit": true, "parse_error": true, "conflict": true,
}

func validToolchainDigest(s string) bool {
	if strings.HasPrefix(s, "builtin:") && len(strings.TrimPrefix(s, "builtin:")) > 0 {
		return true
	}
	return validSha256(s)
}

func validSha256(s string) bool {
	if !strings.HasPrefix(s, "sha256:") || len(s) != len("sha256:")+64 {
		return false
	}
	for _, r := range strings.TrimPrefix(s, "sha256:") {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	return true
}

func (c *Capabilities) validate(add func(string, ...any)) {
	check := func(name, v string) {
		if v == "" {
			return
		}
		if !validStatuses[v] {
			add("capabilities.%s 值 %q 非法", name, v)
		}
	}
	check("syntax", c.Syntax)
	check("nativeDiagnostics", c.NativeDiagnostics)
	check("typeInformation", c.TypeInformation)
	check("resolvedSymbols", c.ResolvedSymbols)
	check("resolvedCalls", c.ResolvedCalls)
	check("callGraph", c.CallGraph)
	check("constantEvaluation", c.ConstantEvaluation)
	check("arrayBoundKind", c.ArrayBoundKind)
	check("dataflow", c.Dataflow)
}

func (c *Coverage) validate() string {
	if c.DiscoveredFiles < 0 || c.AnalyzedFiles < 0 || c.ExcludedFiles < 0 || c.UnknownFiles < 0 {
		return "coverage 计数不能为负"
	}
	sum := c.AnalyzedFiles + c.ExcludedFiles + c.UnknownFiles
	if sum != c.DiscoveredFiles {
		return fmt.Sprintf("coverage 不守恒: analyzed(%d)+excluded(%d)+unknown(%d) != discovered(%d)",
			c.AnalyzedFiles, c.ExcludedFiles, c.UnknownFiles, c.DiscoveredFiles)
	}
	if c.UnknownFiles > 0 && len(c.UnknownReasons) == 0 {
		return "coverage.unknownFiles > 0 时必须提供 unknownReasons"
	}
	return ""
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Normalize 对切片进行稳定排序并去重，保证确定性输出与摘要。
func (f *Facts) Normalize() {
	if f == nil {
		return
	}
	sort.SliceStable(f.Context.Features, func(i, j int) bool { return f.Context.Features[i] < f.Context.Features[j] })
	sort.SliceStable(f.Context.BuildTags, func(i, j int) bool { return f.Context.BuildTags[i] < f.Context.BuildTags[j] })
	sort.SliceStable(f.Coverage.Packages, func(i, j int) bool { return f.Coverage.Packages[i] < f.Coverage.Packages[j] })
	sort.SliceStable(f.Coverage.UnknownReasons, func(i, j int) bool { return f.Coverage.UnknownReasons[i] < f.Coverage.UnknownReasons[j] })
	f.Coverage.Packages = dedupe(f.Coverage.Packages)
	f.Coverage.UnknownReasons = dedupe(f.Coverage.UnknownReasons)

	f.Diagnostics = dedupeDiagnostics(f.Diagnostics)
	sort.SliceStable(f.Diagnostics, func(i, j int) bool {
		a, b := f.Diagnostics[i], f.Diagnostics[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Column != b.Column {
			return a.Column < b.Column
		}
		if a.Code != b.Code {
			return a.Code < b.Code
		}
		return a.Message < b.Message
	})
	f.Symbols = dedupeSymbols(f.Symbols)
	sort.SliceStable(f.Symbols, func(i, j int) bool { return f.Symbols[i].ID < f.Symbols[j].ID })
	for i := range f.Symbols {
		sort.Strings(f.Symbols[i].Attributes)
	}
	sort.SliceStable(f.Types, func(i, j int) bool {
		a, b := f.Types[i], f.Types[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Column != b.Column {
			return a.Column < b.Column
		}
		return a.Expression < b.Expression
	})
	f.Calls = dedupeCalls(f.Calls)
	f.CallGraph = dedupeCallEdges(f.CallGraph)
	sort.SliceStable(f.CallGraph, func(i, j int) bool {
		a, b := f.CallGraph[i], f.CallGraph[j]
		if a.From != b.From {
			return a.From < b.From
		}
		if a.To != b.To {
			return a.To < b.To
		}
		if a.Site.Path != b.Site.Path {
			return a.Site.Path < b.Site.Path
		}
		if a.Site.Line != b.Site.Line {
			return a.Site.Line < b.Site.Line
		}
		return a.Status < b.Status
	})
	sort.SliceStable(f.Calls, func(i, j int) bool {
		a, b := f.Calls[i], f.Calls[j]
		if a.Site.Path != b.Site.Path {
			return a.Site.Path < b.Site.Path
		}
		if a.Site.Line != b.Site.Line {
			return a.Site.Line < b.Site.Line
		}
		if a.Site.Column != b.Site.Column {
			return a.Site.Column < b.Site.Column
		}
		if a.CalleeName != b.CalleeName {
			return a.CalleeName < b.CalleeName
		}
		return a.Target.SymbolID < b.Target.SymbolID
	})
	sort.SliceStable(f.Constants, func(i, j int) bool {
		a, b := f.Constants[i], f.Constants[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Name < b.Name
	})
	sort.SliceStable(f.Dataflow, func(i, j int) bool {
		a, b := f.Dataflow[i], f.Dataflow[j]
		if a.Source.Symbol != b.Source.Symbol {
			return a.Source.Symbol < b.Source.Symbol
		}
		return a.Sink.API < b.Sink.API
	})
	f.UnknownEdges = dedupeUnknown(f.UnknownEdges)
	sort.SliceStable(f.UnknownEdges, func(i, j int) bool {
		a, b := f.UnknownEdges[i], f.UnknownEdges[j]
		if a.Site.Path != b.Site.Path {
			return a.Site.Path < b.Site.Path
		}
		if a.Site.Line != b.Site.Line {
			return a.Site.Line < b.Site.Line
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Detail < b.Detail
	})
	f.Issues = dedupeIssues(f.Issues)
	sort.SliceStable(f.Issues, func(i, j int) bool {
		a, b := f.Issues[i], f.Issues[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Detail < b.Detail
	})
	if len(f.Diagnostics) == 0 {
		f.Diagnostics = []Diagnostic{}
	}
	if len(f.Symbols) == 0 {
		f.Symbols = []Symbol{}
	}
	if len(f.Types) == 0 {
		f.Types = []TypeFact{}
	}
	if len(f.Calls) == 0 {
		f.Calls = []Call{}
	}
	if len(f.CallTargets) == 0 {
		f.CallTargets = []CallTarget{}
	}
	if len(f.CallGraph) == 0 {
		f.CallGraph = []CallEdge{}
	}
	if len(f.Constants) == 0 {
		f.Constants = []Constant{}
	}
	if len(f.Dataflow) == 0 {
		f.Dataflow = []Dataflow{}
	}
	if len(f.UnknownEdges) == 0 {
		f.UnknownEdges = []UnknownEdge{}
	}
	if len(f.Issues) == 0 {
		f.Issues = []Issue{}
	}
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := in[:0]
	for _, s := range in {
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func dedupeDiagnostics(in []Diagnostic) []Diagnostic {
	seen := map[string]bool{}
	out := make([]Diagnostic, 0, len(in))
	for _, d := range in {
		key := fmt.Sprintf("%s|%s|%d|%d|%s|%s|%s", d.Path, d.Severity, d.Line, d.Column, d.Code, d.ID, d.Message)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, d)
	}
	return out
}

func dedupeSymbols(in []Symbol) []Symbol {
	seen := map[string]bool{}
	out := make([]Symbol, 0, len(in))
	for _, s := range in {
		if seen[s.ID] {
			continue
		}
		seen[s.ID] = true
		out = append(out, s)
	}
	return out
}

func dedupeCallEdges(in []CallEdge) []CallEdge {
	seen := map[string]bool{}
	out := make([]CallEdge, 0, len(in))
	for _, e := range in {
		key := fmt.Sprintf("%s|%s|%s|%d|%d|%s", e.From, e.To, e.Site.Path, e.Site.Line, e.Site.Column, e.Status)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, e)
	}
	return out
}

func dedupeCalls(in []Call) []Call {
	seen := map[string]bool{}
	out := make([]Call, 0, len(in))
	for _, c := range in {
		key := fmt.Sprintf("%s|%d|%d|%s|%s|%s", c.Site.Path, c.Site.Line, c.Site.Column, c.CalleeName, c.Target.Status, c.Target.SymbolID)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c)
	}
	return out
}

func dedupeUnknown(in []UnknownEdge) []UnknownEdge {
	seen := map[string]bool{}
	out := make([]UnknownEdge, 0, len(in))
	for _, u := range in {
		key := fmt.Sprintf("%s|%d|%d|%s|%s", u.Site.Path, u.Site.Line, u.Site.Column, u.Kind, u.Detail)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, u)
	}
	return out
}

func dedupeIssues(in []Issue) []Issue {
	seen := map[string]bool{}
	out := make([]Issue, 0, len(in))
	for _, u := range in {
		key := fmt.Sprintf("%s|%s|%d|%s", u.Kind, u.Path, u.Line, u.Detail)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, u)
	}
	return out
}

// Digest 返回规范化事实 JSON 的确定性 SHA-256 摘要（含 sha256: 前缀）。
func (f *Facts) Digest() string {
	if f == nil {
		return ""
	}
	clone := *f
	clone.Normalize()
	data, err := json.Marshal(&clone)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}
