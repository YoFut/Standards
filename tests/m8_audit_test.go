// 本文件验证 M8 规则证据台账：除显式遗留规则外，公共规则必须声明最低证据。
package tests

import (
	"testing"

	standards "github.com/YoFut/Standards"
	"github.com/YoFut/Standards/internal/catalog"
	"github.com/YoFut/Standards/internal/factsproto"
)

// m8LegacyRules 是仍保留 M7 遗留行为、尚未迁移的公共规则；新增遗留项必须同时更新 docs/m8-rule-audit.md。
var m8LegacyRules = map[string]string{
	"YF-RS-003":    "词法模块规则，缺少 Rust 语义适配器等价事实",
	"YF-RS-008":    "规则栈数组阈值与 Clippy 默认阈值不一致，需语义数组大小事实",
	"YF-C-001":     "C 词法调用匹配，缺少结构化调用事实",
	"YF-C-002":     "C 词法解析匹配，缺少结构化调用事实",
	"YF-C-006":     "C 结构位域扫描，缺少结构化 AST 事实",
	"YF-C-007":     "C 栈用量文件解析，缺少目标栈语义事实",
	"YF-CPP-001":   "C++ 词法/结构扫描，未消费 Clang AST 事实",
	"YF-CPP-002":   "C++ 词法/结构扫描，未消费 Clang AST 事实",
	"YF-CPP-003":   "C++ 词法/结构扫描，未消费 Clang AST 事实",
	"YF-TS-001":    "TS 配置词法检查，待 TS 语义检测器迁移",
	"YF-TS-002":    "TS 类型使用需 Compiler API 事实",
	"YF-TS-003":    "TS 索引访问需类型/可空事实",
	"YF-TS-004":    "TS 配置选项需语义检测器",
	"YF-TS-005":    "TS 非受信 JSON 需类型事实",
	"YF-TS-006":    "TS Promise 处理需语义检测器",
	"YF-JS-001":    "JS 动态代码词法匹配，待结构化 AST 事实",
	"YF-JS-002":    "JS 宽松比较词法匹配，待结构化 AST 事实",
	"YF-JS-003":    "JS 控制台调用词法匹配，待结构化调用事实",
	"YF-WEB-001":   "Web 模板/源码结构匹配，待框架语义事实",
	"YF-WEB-002":   "Web 敏感暴露结构匹配，待数据流/框架事实",
	"YF-WEB-003":   "Web 资源清理结构匹配，待流程事实",
	"YF-REACT-001": "React Hooks 结构匹配，待框架语义事实",
	"YF-REACT-002": "React HTML/变更结构匹配，待框架语义事实",
	"YF-REACT-003": "React 派生状态结构匹配，待框架语义事实",
	"YF-VUE-001":   "Vue 模板安全结构匹配，待框架语义事实",
	"YF-VUE-002":   "Vue 计算/渲染结构匹配，待框架语义事实",
	"YF-VUE-003":   "Vue 监听清理结构匹配，待流程事实",
	"YF-NODE-001":  "Node 子进程缓冲结构匹配，待语义事实",
	"YF-NODE-002":  "Node 同步 API 调用匹配，待调用事实",
	"YF-NODE-003":  "Node 锁文件/安装结构匹配，待结构化事实",
}

// TestM8RuleEvidenceAudit 确保每条公共规则都显式声明证据或登记为遗留项。
func TestM8RuleEvidenceAudit(t *testing.T) {
	cat, err := catalog.Load(standards.Assets)
	if err != nil {
		t.Fatal(err)
	}
	seenLegacy := map[string]bool{}
	declared := 0
	for _, id := range cat.RuleOrder {
		r := cat.Rules[id]
		if !r.HasRequirement() {
			reason := m8LegacyRules[id]
			if reason == "" {
				t.Fatalf("规则 %s 未声明最低证据，且未登记为遗留规则（需更新 docs/m8-rule-audit.md）", id)
			}
			seenLegacy[id] = true
			continue
		}
		declared++
		for _, capID := range r.RequiredCapabilities() {
			if err := factsproto.ValidateCapabilityID(capID); err != nil {
				t.Fatalf("规则 %s 能力声明非法: %v", id, err)
			}
		}
		if r.OnMissingFor("auto", "release") != "block" {
			t.Fatalf("规则 %s 发布阶段缺失能力必须 block，实际 %q", id, r.OnMissingFor("auto", "release"))
		}
	}
	for id := range m8LegacyRules {
		if _, ok := cat.Rules[id]; !ok {
			t.Fatalf("遗留台账引用了不存在的规则 %s", id)
		}
		if !seenLegacy[id] {
			t.Fatalf("规则 %s 已声明证据，但仍留在遗留台账中", id)
		}
	}
	if declared == 0 {
		t.Fatal("没有任何规则声明最低证据")
	}
}

// engineSatisfiableBases 表示当前各引擎在某个受支持模式下可提供 complete 的能力基础名。
var engineSatisfiableBases = map[string]map[string]bool{
	"go.types": {
		"syntax.ast": true, "native.compile_diagnostics": true, "call.resolved": true,
		"receiver.type": true, "symbols.resolved": true, "constant.evaluation": true,
	},
	"rust.diag": {"syntax.ast": true, "native.compile_diagnostics": true},
	"c.ast": {
		"syntax.ast": true, "native.compile_diagnostics": true, "target.context": true,
		"array.bound_kind": true,
	},
	"base.policy": {"file.exists": true, "source.production_scope": true},
	"js.ast":      {"syntax.ast": true, "native.compile_diagnostics": true},
}

// m8PendingCapabilities 记录已声明但适配器尚未提供的待实现能力（需台账说明）。
var m8PendingCapabilities = map[string]map[string]string{
	"YF-BASE-005": {"dataflow.provenance": "等待 Go/跨语言局部数据流适配器提供 dataflow.provenance"},
}

// TestM8RuleRequirementsSatisfiable 确保声明的能力至少能被当前引擎或适配器在某模式下完整提供，
// 或明确登记为待实现能力，避免规则在发布阶段永久阻断却无人发现。
func TestM8RuleRequirementsSatisfiable(t *testing.T) {
	cat, err := catalog.Load(standards.Assets)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range cat.RuleOrder {
		r := cat.Rules[id]
		if !r.HasRequirement() {
			continue
		}
		supported := engineSatisfiableBases[r.Engine]
		for _, capID := range r.RequiredCapabilities() {
			_, base, ok := factsproto.ParseCapabilityID(capID)
			if !ok {
				t.Fatalf("规则 %s 能力标识非法: %s", id, capID)
			}
			if supported[base] {
				continue
			}
			if reason := m8PendingCapabilities[id][base]; reason != "" {
				continue
			}
			t.Fatalf("规则 %s 要求的 %s 在当前引擎 %s 无提供者，且未登记待实现能力", id, capID, r.Engine)
		}
	}
}
