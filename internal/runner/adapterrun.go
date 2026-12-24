// 本文件实现通用外部语义适配器执行：标准输入请求、标准输出事实协议、能力协商与失败分类。
package runner

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/YoFut/Standards/internal/factsproto"
	"github.com/YoFut/Standards/internal/report"
)

// adapterRunResult 表示一次外部适配器调用的结果与执行证据。
type adapterRunResult struct {
	Response  *factsproto.AdapterResponse
	Execution report.Execution
}

// runExternalAdapter 以受控方式执行一个已批准的外部适配器。
//
// 参数：
//   - ctx：调用上下文
//   - root：项目根目录
//   - opt：执行选项（策略、工具审批）
//   - ts：适配器工具选择（Path 必填，Available 必须为 true）
//   - manifest：适配器声明的协议/语言/能力
//   - req：适配器请求
//
// 返回：响应与执行证据；协商失败、工具不可用、超时、输出损坏或协议无效时
// Response 为 nil 且执行记录带明确失败分类，绝不把空事实当作通过。
func runExternalAdapter(ctx context.Context, root string, opt Options, ts ToolSelection, manifest factsproto.AdapterManifest, req factsproto.AdapterRequest) adapterRunResult {
	started := time.Now()
	exec := report.Execution{
		Tool: manifest.Name, Operation: "adapter", RequestedMode: opt.analysisMode(), ActualMode: "native",
		Adapter:   manifest.Name + "/" + manifest.Version,
		StartedAt: started.UTC().Format(time.RFC3339Nano),
	}
	finish := func() report.Execution {
		exec.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		exec.DurationMs = time.Since(started).Milliseconds()
		return exec
	}
	fail := func(code, reason string) adapterRunResult {
		exec.ParseStatus = "failed"
		exec.FailureCode = code
		exec.Reason = reason
		return adapterRunResult{Execution: finish()}
	}
	if issues := manifest.Validate(); len(issues) > 0 {
		return fail("invalid_manifest", "适配器清单无效: "+strings.Join(issues, "；"))
	}
	if !ts.Available || strings.TrimSpace(ts.Path) == "" {
		exec.ParseStatus = "skipped"
		exec.FailureCode = "tool_not_installed"
		exec.Reason = ts.Reason
		if exec.Reason == "" {
			exec.Reason = "适配器未批准或路径缺失"
		}
		return adapterRunResult{Execution: finish()}
	}
	langOK := false
	for _, lang := range manifest.Languages {
		if lang == req.Language {
			langOK = true
			break
		}
	}
	if !langOK {
		return fail("unsupported", "适配器不支持请求语言: "+req.Language)
	}
	if missing := factsproto.Negotiate(manifest, req.RequestedCapabilities); len(missing) > 0 {
		return fail("unsupported", "适配器不支持请求能力: "+strings.Join(missing, "、"))
	}
	if issues := req.Validate(); len(issues) > 0 {
		return fail("invalid_request", "适配器请求无效: "+strings.Join(issues, "；"))
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return fail("invalid_request", "编码适配器请求失败: "+err.Error())
	}
	pol := executionPolicyFor(opt)
	timeout := time.Duration(pol.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = defaultToolTimeout()
	}
	er := runExternal(ctx, externalSpec{
		Path: ts.Path, Args: ts.Args, Dir: root, Env: envForPolicy(pol),
		Stdin: string(payload), Timeout: timeout, OutputLimit: pol.MaxOutputBytes, Policy: &pol,
	})
	exec.ToolVersion = ts.Version
	exec.ToolDigest = ts.Digest
	exec.Entry = ts.Path
	exec.Source = ts.Source
	exec.Runtime = ts.RuntimePath
	exec.RuntimeDigest = ts.RuntimeDigest
	if er.StartErr != nil {
		return fail("tool_not_installed", "启动适配器失败: "+er.StartErr.Error())
	}
	if er.TimedOut {
		return fail("tool_timeout", "适配器执行超时")
	}
	if er.OutputExceeded {
		return fail("output_limit", "适配器输出超过上限")
	}
	resp, issues := factsproto.DecodeAdapterResponse([]byte(er.Output))
	if resp == nil {
		exec.ExitCode = er.ExitCode
		return fail("corrupt_output", "适配器输出不符合事实协议: "+truncateText(strings.Join(issues, "；"), 200))
	}
	exec.ExitCode = er.ExitCode
	if resp.ExitCode != 0 || resp.FailureCode != "" || resp.Facts == nil {
		exec.ParseStatus = "failed"
		exec.FailureCode = resp.FailureCode
		if exec.FailureCode == "" {
			exec.FailureCode = "tool_crashed"
		}
		exec.Reason = truncateText(resp.Reason, 240)
		return adapterRunResult{Response: nil, Execution: finish()}
	}
	if len(issues) > 0 {
		return fail("corrupt_output", "适配器输出不符合事实协议: "+truncateText(strings.Join(issues, "；"), 200))
	}
	if resp.Facts.Language != req.Language {
		return fail("protocol_mismatch", "适配器返回语言与请求不一致: "+resp.Facts.Language+" != "+req.Language)
	}
	exec.ParseStatus = "ok_json"
	exec.OutputDigest = resp.Facts.Digest()
	exec.ContextDigests = factsContextDigests(resp.Facts)
	exec.Capabilities = factsCapabilityMap(resp.Facts)
	exec.ValidDiagnostics = len(resp.Facts.Diagnostics)
	exec.Files = len(req.Files)
	return adapterRunResult{Response: resp, Execution: finish()}
}
