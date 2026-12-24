// 本文件定义规则能力标识空间与能力状态映射：把规则 requires 解析到事实协议能力。
package factsproto

import (
	"fmt"
	"strings"
)

const (
	CapFileExists               = "file.exists"
	CapSyntaxAST                = "syntax.ast"
	CapNativeCompileDiagnostics = "native.compile_diagnostics"
	CapCallResolved             = "call.resolved"
	CapReceiverType             = "receiver.type"
	CapResolvedSymbols          = "symbols.resolved"
	CapConstantEvaluation       = "constant.evaluation"
	CapArrayBoundKind           = "array.bound_kind"
	CapTargetContext            = "target.context"
	CapCallGraph                = "call.graph"
	CapDataflowProvenance       = "dataflow.provenance"
	CapEvidenceBound            = "evidence.bound"
	CapSourceProductionScope    = "source.production_scope"
)

// canonicalBases 把规则能力标识的写法规范化到协议基础能力。
var canonicalBases = map[string]string{
	"file.exists":                CapFileExists,
	"syntax.ast":                 CapSyntaxAST,
	"syntax":                     CapSyntaxAST,
	"native.compile_diagnostics": CapNativeCompileDiagnostics,
	"compile_diagnostics":        CapNativeCompileDiagnostics,
	"call.resolved":              CapCallResolved,
	"call_resolved":              CapCallResolved,
	"receiver.type":              CapReceiverType,
	"receiver_type":              CapReceiverType,
	"symbols.resolved":           CapResolvedSymbols,
	"symbols_resolved":           CapResolvedSymbols,
	"constant.evaluation":        CapConstantEvaluation,
	"constant_evaluation":        CapConstantEvaluation,
	"array.bound_kind":           CapArrayBoundKind,
	"array_bound_kind":           CapArrayBoundKind,
	"target.context":             CapTargetContext,
	"target_context":             CapTargetContext,
	"call.graph":                 CapCallGraph,
	"call_graph":                 CapCallGraph,
	"dataflow.provenance":        CapDataflowProvenance,
	"dataflow_provenance":        CapDataflowProvenance,
	"evidence.bound":             CapEvidenceBound,
	"evidence_bound":             CapEvidenceBound,
	"source.production_scope":    CapSourceProductionScope,
	"production_scope":           CapSourceProductionScope,
}

// capabilityLanguages 是允许的语言前缀别名。
var capabilityLanguages = map[string]string{
	"any":        "*",
	"go":         "go",
	"rust":       "rust",
	"c":          "c",
	"cpp":        "cpp",
	"ts":         "typescript",
	"js":         "javascript",
	"typescript": "typescript",
	"javascript": "javascript",
}

// ParseCapabilityID 解析能力标识，返回规范语言前缀（通用标识为空）、规范基础能力。
func ParseCapabilityID(id string) (lang, base string, ok bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", "", false
	}
	if b, found := canonicalBases[id]; found {
		return "", b, true
	}
	idx := strings.Index(id, ".")
	if idx <= 0 || idx == len(id)-1 {
		return "", "", false
	}
	prefix := id[:idx]
	rest := id[idx+1:]
	normLang, langOK := capabilityLanguages[prefix]
	if !langOK {
		return "", "", false
	}
	b, found := canonicalBases[rest]
	if !found {
		return "", "", false
	}
	if normLang == "*" {
		normLang = ""
	}
	return normLang, b, true
}

// ValidateCapabilityID 校验能力标识是否合法。
func ValidateCapabilityID(id string) error {
	if _, _, ok := ParseCapabilityID(id); !ok {
		return fmt.Errorf("未知能力标识 %q", id)
	}
	return nil
}

// StatusRank 返回能力状态的强度排序（数值越大越完整）。
func StatusRank(s string) int {
	switch s {
	case string(StatusComplete):
		return 4
	case string(StatusPartial):
		return 3
	case string(StatusUnsupported):
		return 2
	case string(StatusUnavailable), "":
		return 1
	case string(StatusFailed):
		return 0
	default:
		return 0
	}
}

// NormalizeStatus 把空状态视为 unavailable；非法状态视为 failed。
func NormalizeStatus(s string) string {
	if s == "" {
		return string(StatusUnavailable)
	}
	if validStatuses[s] {
		return s
	}
	return string(StatusFailed)
}

// WeakestStatus 返回多个能力状态中最弱的一项（按缺失优先级）。
func WeakestStatus(statuses ...string) string {
	weakest := string(StatusComplete)
	for _, s := range statuses {
		s = NormalizeStatus(s)
		if StatusRank(s) < StatusRank(weakest) {
			weakest = s
		}
	}
	return weakest
}

// Complete 判断能力状态是否达到完整证明。
func Complete(status string) bool {
	return status == string(StatusComplete)
}

// CapabilityResult 表示一项规则能力的解析结果。
type CapabilityResult struct {
	ID     string
	Status string
	Reason string
}

// CapabilityStatusFor 根据事实与外部证据状态解析规则能力要求的状态。
//
// 参数：
//   - capID：规则声明的能力标识
//   - facts：同一语言适配器产出的事实；nil 表示没有事实来源
//   - hasEvidence：是否存在已绑定生产证据（供 evidence.bound 使用）
//
// 返回状态与原因；语言前缀与事实语言不匹配视为 unavailable。
func CapabilityStatusFor(capID string, facts *Facts, hasEvidence bool) (string, string) {
	lang, base, ok := ParseCapabilityID(capID)
	if !ok {
		return string(StatusFailed), "能力标识非法: " + capID
	}
	if base == CapEvidenceBound {
		if hasEvidence {
			return string(StatusComplete), "已绑定生产证据"
		}
		return string(StatusUnavailable), "缺少已绑定生产证据"
	}
	if base == CapFileExists || base == CapSourceProductionScope {
		return string(StatusComplete), "内置文件与范围事实"
	}
	if facts == nil {
		return string(StatusUnavailable), "无对应语言的事实来源"
	}
	if lang != "" && facts.Language != lang {
		return string(StatusUnavailable), "事实语言 " + facts.Language + " 与能力语言 " + lang + " 不匹配"
	}
	switch base {
	case CapSyntaxAST:
		return NormalizeStatus(facts.Capabilities.Syntax), "语法能力状态"
	case CapNativeCompileDiagnostics:
		return NormalizeStatus(facts.Capabilities.NativeDiagnostics), "原生诊断能力状态"
	case CapCallResolved:
		return NormalizeStatus(facts.Capabilities.ResolvedCalls), "调用目标解析能力状态"
	case CapReceiverType:
		return NormalizeStatus(facts.Capabilities.TypeInformation), "类型信息能力状态"
	case CapResolvedSymbols:
		return NormalizeStatus(facts.Capabilities.ResolvedSymbols), "符号解析能力状态"
	case CapConstantEvaluation:
		return NormalizeStatus(facts.Capabilities.ConstantEvaluation), "常量求值能力状态"
	case CapArrayBoundKind:
		if strings.TrimSpace(facts.Capabilities.ArrayBoundKind) != "" {
			return NormalizeStatus(facts.Capabilities.ArrayBoundKind), "数组边界事实能力状态"
		}
		typeStatus := NormalizeStatus(facts.Capabilities.TypeInformation)
		constStatus := NormalizeStatus(facts.Capabilities.ConstantEvaluation)
		s := WeakestStatus(typeStatus, constStatus)
		return s, "数组边界需要类型信息与常量求值能力"
	case CapTargetContext:
		if facts.Context.Target != "" || facts.Context.Compiler != "" ||
			(facts.Context.GOOS != "" && facts.Context.GOARCH != "") {
			return string(StatusComplete), "目标上下文已记录"
		}
		return string(StatusUnavailable), "缺少目标平台/编译器上下文"
	case CapCallGraph:
		return NormalizeStatus(facts.Capabilities.CallGraph), "调用图能力状态"
	case CapDataflowProvenance:
		return NormalizeStatus(facts.Capabilities.Dataflow), "数据流能力状态"
	default:
		return string(StatusFailed), "未实现的能力映射: " + base
	}
}

// CapabilityResults 计算规则的多个能力要求；任一不完整则返回缺失列表。
func CapabilityResults(capIDs []string, facts *Facts, hasEvidence bool) (results []CapabilityResult, missing []string) {
	for _, id := range capIDs {
		status, reason := CapabilityStatusFor(id, facts, hasEvidence)
		results = append(results, CapabilityResult{ID: id, Status: status, Reason: reason})
		if !Complete(status) {
			missing = append(missing, id)
		}
	}
	return results, missing
}
