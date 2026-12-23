// 本文件定义适配器调用协议（请求/响应、清单协商）与内置合成适配器。
package factsproto

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// ExecutionPolicy 是适配器请求携带的执行策略声明。
type ExecutionPolicy struct {
	Network               string   `json:"network,omitempty"`
	DependencyDownload    string   `json:"dependencyDownload,omitempty"`
	ToolchainAutoInstall  string   `json:"toolchainAutoInstall,omitempty"`
	SourceFilesystem      string   `json:"sourceFilesystem,omitempty"`
	BuildFilesystem       string   `json:"buildFilesystem,omitempty"`
	EnvironmentInherit    string   `json:"environmentInherit,omitempty"`
	EnvironmentAllow      []string `json:"environmentAllow,omitempty"`
	TimeoutSeconds        int      `json:"timeoutSeconds,omitempty"`
	MaxProcesses          int      `json:"maxProcesses,omitempty"`
	MaxOutputBytes        int      `json:"maxOutputBytes,omitempty"`
}

// AdapterRequest 表示 yofut 发送给适配器的请求。
type AdapterRequest struct {
	SchemaVersion         int             `json:"schemaVersion"`
	WorkspaceRoot         string          `json:"workspaceRoot"`
	Project               string          `json:"project,omitempty"`
	Target                string          `json:"target,omitempty"`
	Language              string          `json:"language"`
	Files                 []string        `json:"files,omitempty"`
	ConfigDigest          string          `json:"configDigest,omitempty"`
	RequestedCapabilities []string        `json:"requestedCapabilities,omitempty"`
	ExecutionPolicy       ExecutionPolicy `json:"executionPolicy"`
	OutputPath            string          `json:"outputPath,omitempty"`
}

// Validate 校验适配器请求。
func (r *AdapterRequest) Validate() []string {
	var issues []string
	if r.SchemaVersion != SchemaVersion {
		issues = append(issues, fmt.Sprintf("schemaVersion 值 %d 不受支持，应为 %d", r.SchemaVersion, SchemaVersion))
	}
	if !allowedLanguages[r.Language] {
		issues = append(issues, "language 值非法: "+r.Language)
	}
	if strings.TrimSpace(r.WorkspaceRoot) == "" {
		issues = append(issues, "workspaceRoot 不能为空")
	}
	for _, c := range r.RequestedCapabilities {
		if err := ValidateCapabilityID(c); err != nil {
			issues = append(issues, "requestedCapabilities 含"+err.Error())
		}
	}
	return issues
}

// AdapterResponse 表示适配器返回结果；失败必须显式分类，不能以空事实冒充通过。
type AdapterResponse struct {
	SchemaVersion int         `json:"schemaVersion"`
	Facts         *Facts      `json:"facts,omitempty"`
	ExitCode      int         `json:"exitCode"`
	ParseStatus   string      `json:"parseStatus,omitempty"`
	FailureCode   string      `json:"failureCode,omitempty"`
	Reason        string      `json:"reason,omitempty"`
	Stderr        string      `json:"stderr,omitempty"`
}

// Validate 校验响应结构与失败分类；ok=false 时结论必须按失败处理。
func (r *AdapterResponse) Validate() (issues []string, ok bool) {
	if r.SchemaVersion != SchemaVersion {
		issues = append(issues, fmt.Sprintf("响应 schemaVersion 值 %d 不受支持，应为 %d", r.SchemaVersion, SchemaVersion))
	}
	if r.ExitCode != 0 {
		issues = append(issues, fmt.Sprintf("适配器退出码非 0: %d", r.ExitCode))
	}
	if r.ParseStatus == "failed" || r.FailureCode != "" {
		issues = append(issues, "适配器声明失败: "+(r.FailureCode+r.Reason))
	}
	if r.Facts == nil {
		issues = append(issues, "适配器响应缺少 facts")
	} else {
		issues = append(issues, r.Facts.Validate()...)
	}
	return issues, len(issues) == 0
}

// AdapterManifest 表示适配器声明的协议版本、语言与能力。
type AdapterManifest struct {
	Name               string   `json:"name"`
	Version            string   `json:"version"`
	Protocol           string   `json:"protocol"`
	Languages          []string `json:"languages"`
	Capabilities       []string `json:"capabilities,omitempty"`
	SupportedToolchain []string `json:"supportedToolchain,omitempty"`
}

// Validate 校验适配器清单。
func (m *AdapterManifest) Validate() []string {
	var issues []string
	if strings.TrimSpace(m.Name) == "" {
		issues = append(issues, "adapter.name 不能为空")
	}
	if strings.TrimSpace(m.Version) == "" {
		issues = append(issues, "adapter.version 不能为空")
	}
	if m.Protocol != ProtocolName {
		issues = append(issues, fmt.Sprintf("adapter.protocol 值 %q 不受支持", m.Protocol))
	}
	if len(m.Languages) == 0 {
		issues = append(issues, "adapter.languages 不能为空")
	}
	for _, lang := range m.Languages {
		if !allowedLanguages[lang] {
			issues = append(issues, "adapter.languages 含未知语言: "+lang)
		}
	}
	for _, c := range m.Capabilities {
		if err := ValidateCapabilityID(c); err != nil {
			issues = append(issues, "adapter.capabilities 含"+err.Error())
		}
	}
	return issues
}

// Negotiate 返回无法由清单声明满足的请求能力。
func Negotiate(m AdapterManifest, requested []string) (missing []string) {
	supported := map[string]bool{}
	for _, c := range m.Capabilities {
		_, base, ok := ParseCapabilityID(c)
		if ok {
			supported[base] = true
		} else {
			supported[c] = true
		}
	}
	for _, req := range requested {
		_, base, ok := ParseCapabilityID(req)
		if !ok || !supported[base] {
			missing = append(missing, req)
		}
	}
	return missing
}

// DecodeAdapterRequest 严格解析适配器请求 JSON。
func DecodeAdapterRequest(data []byte) (*AdapterRequest, []string) {
	var req AdapterRequest
	if issues := decodeStrict(data, &req); len(issues) > 0 {
		return nil, issues
	}
	if issues := req.Validate(); len(issues) > 0 {
		return &req, issues
	}
	return &req, nil
}

// DecodeAdapterResponse 严格解析适配器响应 JSON 并校验事实协议。
func DecodeAdapterResponse(data []byte) (*AdapterResponse, []string) {
	var resp AdapterResponse
	if issues := decodeStrict(data, &resp); len(issues) > 0 {
		return nil, issues
	}
	issues, ok := resp.Validate()
	if !ok {
		return &resp, issues
	}
	if resp.Facts != nil {
		resp.Facts.Normalize()
	}
	return &resp, nil
}

// SyntheticOptions 控制内置合成适配器的输出，用于无编译器的确定性测试。
type SyntheticOptions struct {
	Capabilities Capabilities
	Coverage     *Coverage
	Diagnostics  []Diagnostic
	Calls        []Call
	Types        []TypeFact
	Constants    []Constant
	UnknownEdges []UnknownEdge
	FailWith     string
	ToolDigest   string
	Context      Context
}

// RunSyntheticAdapter 以请求输入运行内置合成适配器；不访问文件系统或网络。
func RunSyntheticAdapter(req AdapterRequest, opts SyntheticOptions) AdapterResponse {
	if issues := req.Validate(); len(issues) > 0 {
		return AdapterResponse{SchemaVersion: SchemaVersion, ExitCode: 2, ParseStatus: "failed", FailureCode: "invalid_request", Reason: strings.Join(issues, "；")}
	}
	if opts.FailWith != "" {
		return AdapterResponse{SchemaVersion: SchemaVersion, ExitCode: 1, ParseStatus: "failed", FailureCode: opts.FailWith, Reason: "合成适配器按配置失败: " + opts.FailWith}
	}
	f := New(req.Language)
	f.Adapter = Adapter{Name: "synthetic", Version: "1.0.0", Protocol: ProtocolName}
	digest := opts.ToolDigest
	if digest == "" {
		sum := sha256.Sum256([]byte("synthetic:" + req.Language))
		digest = "sha256:" + hex.EncodeToString(sum[:])
	}
	f.Toolchain = Toolchain{Name: "synthetic-" + req.Language, Version: "builtin", Digest: digest, Source: "builtin"}
	ctx := opts.Context
	if ctx.Root == "" {
		ctx.Root = req.WorkspaceRoot
	}
	if ctx.Target == "" {
		ctx.Target = req.Target
	}
	f.Context = ctx
	f.Capabilities = opts.Capabilities
	if f.Capabilities.Syntax == "" {
		f.Capabilities.Syntax = string(StatusComplete)
	}
	cov := Coverage{DiscoveredFiles: len(req.Files), AnalyzedFiles: len(req.Files)}
	if opts.Coverage != nil {
		cov = *opts.Coverage
	}
	f.Coverage = cov
	f.Diagnostics = append(f.Diagnostics, opts.Diagnostics...)
	f.Calls = append(f.Calls, opts.Calls...)
	f.Types = append(f.Types, opts.Types...)
	f.Constants = append(f.Constants, opts.Constants...)
	f.UnknownEdges = append(f.UnknownEdges, opts.UnknownEdges...)
	f.Normalize()
	return AdapterResponse{SchemaVersion: SchemaVersion, Facts: f, ParseStatus: "ok"}
}