// 本文件实现 M6.3 阶段模型：static/ci/release 推导、stages.json 校验与步骤阶段推断。
package plan

import (
	"fmt"
	"sort"
	"strings"

	"github.com/YoFut/Standards/internal/facts"
)

const (
	// StageStatic 为默认静态步骤阶段。
	StageStatic = "static"
	// StageCI 为 CI 增量阶段。
	StageCI = "ci"
	// StageRelease 为完整发布阶段。
	StageRelease = "release"
)

// StageRank 返回阶段序数；未知阶段返回 0。
func StageRank(stage string) int {
	switch stage {
	case StageStatic:
		return 1
	case StageCI:
		return 2
	case StageRelease:
		return 3
	default:
		return 0
	}
}

// NormalizeStage 规范化并校验阶段名。
func NormalizeStage(stage string) (string, bool) {
	switch stage {
	case StageStatic, StageCI, StageRelease:
		return stage, true
	default:
		return "", false
	}
}

// StepActive 判断给定步骤是否在阶段内活动。
func StepActive(step Step, stage string) bool {
	return StageRank(step.Stage) > 0 && StageRank(step.Stage) <= StageRank(stage)
}

// StageEntry 表示阶段表中的一条步骤声明，须与计划步骤逐项一致。
type StageEntry struct {
	Op    string
	Cases []string
	Stage string
}

// StageTable 表示 stages.json 的严格解析结果。
type StageTable struct {
	Schema int
	// Rules 按规则 ID 保存与计划 steps 严格对齐的步骤声明。
	Rules map[string][]StageEntry
}

// ParseStages 严格解析 stages.json；重复键、未知字段、未知阶段与错型均拒绝。
func ParseStages(data []byte, source string) (*StageTable, error) {
	tree, issues, err := facts.ParseStrictTree(data, MaxPlanBytes, MaxPlanDepth)
	if err != nil || len(issues) > 0 {
		if len(issues) > 0 {
			return nil, fmt.Errorf("%s: stages.json 无效: %s", source, strings.Join(issues, "；"))
		}
		return nil, fmt.Errorf("%s: stages.json 无效: %v", source, err)
	}
	obj, ok := tree.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: stages.json 顶层必须为对象", source)
	}
	allowedTop := set("schema", "rules")
	for k := range obj {
		if !allowedTop[k] {
			return nil, fmt.Errorf("%s: stages.json 含未知字段 %q", source, k)
		}
	}
	schema, ok := obj["schema"].(int64)
	if !ok || schema != 1 {
		return nil, fmt.Errorf("%s: stages.json schema 必须为 1", source)
	}
	rawRules, ok := obj["rules"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: stages.json 缺少 rules 对象", source)
	}
	out := &StageTable{Schema: 1, Rules: map[string][]StageEntry{}}
	ids := make([]string, 0, len(rawRules))
	for id := range rawRules {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		arr, ok := rawRules[id].([]any)
		if !ok {
			return nil, fmt.Errorf("%s: stages.json rules.%s 必须为数组", source, id)
		}
		entries := make([]StageEntry, 0, len(arr))
		for i, raw := range arr {
			item, ok := raw.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%s: stages.json rules.%s[%d] 必须为对象", source, id, i)
			}
			allowed := set("op", "cases", "stage")
			for k := range item {
				if !allowed[k] {
					return nil, fmt.Errorf("%s: stages.json rules.%s[%d] 含未知字段 %q", source, id, i, k)
				}
			}
			op, ok := item["op"].(string)
			if !ok || strings.TrimSpace(op) == "" {
				return nil, fmt.Errorf("%s: stages.json rules.%s[%d].op 必须为非空字符串", source, id, i)
			}
			if _, ok := item["cases"]; !ok {
				return nil, fmt.Errorf("%s: stages.json rules.%s[%d] 缺少 cases", source, id, i)
			}
			rawCases, ok := item["cases"].([]any)
			if !ok {
				return nil, fmt.Errorf("%s: stages.json rules.%s[%d].cases 必须为数组", source, id, i)
			}
			cases := make([]string, 0, len(rawCases))
			for j, c := range rawCases {
				s, ok := c.(string)
				if !ok {
					return nil, fmt.Errorf("%s: stages.json rules.%s[%d].cases[%d] 必须为字符串", source, id, i, j)
				}
				cases = append(cases, s)
			}
			st, ok := item["stage"].(string)
			if !ok {
				return nil, fmt.Errorf("%s: stages.json rules.%s[%d].stage 必须为字符串", source, id, i)
			}
			if _, ok := NormalizeStage(st); !ok {
				return nil, fmt.Errorf("%s: stages.json rules.%s[%d].stage=%q 未知阶段（仅 static/ci/release）", source, id, i, st)
			}
			entries = append(entries, StageEntry{Op: op, Cases: cases, Stage: st})
		}
		out.Rules[id] = entries
	}
	return out, nil
}

// ApplyStages 将阶段表严格应用到本来源计划；要求完整覆盖、顺序/操作/场景严格一致。
// 同一规则同时使用 schema 2 内联阶段与 stages.json 视为双写并拒绝。
func ApplyStages(table *StageTable, plans map[string]*Plan, source string) error {
	if table == nil {
		return nil
	}
	for id := range table.Rules {
		if _, ok := plans[id]; !ok {
			return fmt.Errorf("%s: stages.json 含孤立规则 %q（没有对应分析计划）", source, id)
		}
	}
	ids := make([]string, 0, len(plans))
	for id := range plans {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		pl := plans[id]
		entries, ok := table.Rules[id]
		if !ok {
			return fmt.Errorf("%s: stages.json 缺少规则 %q 的阶段定义", source, id)
		}
		if pl.Schema == 2 {
			return fmt.Errorf("%s: 规则 %q 同时使用 schema 2 内联阶段与 stages.json（禁止双写）", source, id)
		}
		if len(entries) != len(pl.Steps) {
			return fmt.Errorf("%s: stages.json 规则 %q 步骤数 %d 与计划 %d 不一致", source, id, len(entries), len(pl.Steps))
		}
		for i, ent := range entries {
			if _, ok := NormalizeStage(ent.Stage); !ok {
				return fmt.Errorf("%s: stages.json 规则 %q 第 %d 步阶段 %q 未知", source, id, i, ent.Stage)
			}
			if ent.Op != pl.Steps[i].Op {
				return fmt.Errorf("%s: stages.json 规则 %q 第 %d 步操作 %q 与计划 %q 不一致", source, id, i, ent.Op, pl.Steps[i].Op)
			}
			if strings.Join(ent.Cases, "\x00") != strings.Join(pl.Steps[i].Cases, "\x00") {
				return fmt.Errorf("%s: stages.json 规则 %q 第 %d 步场景与计划不一致", source, id, i)
			}
			pl.Steps[i].Stage = ent.Stage
		}
	}
	return nil
}

// InferStages 为尚未显式指定阶段的步骤推断默认阶段。
//
// static：调用/符号/包依赖/调用图/数据流/ABI 与声明式源码分析；
// release：evidence.bound、artifact.layout/image/link，以及来源不明的 artifact.digest；
// artifact.digest 仅在批准的清单条目均明确标记为仓内冻结源码或规则清单时进入 static。
func InferStages(pl *Plan, manifestKinds map[string]string) {
	if pl == nil {
		return
	}
	for i := range pl.Steps {
		st := &pl.Steps[i]
		if st.Stage != "" {
			continue
		}
		st.Stage = InferStepStage(*st, manifestKinds)
	}
}

// InferStepStage 推断单个步骤的默认阶段。
func InferStepStage(step Step, manifestKinds map[string]string) string {
	switch step.Op {
	case "evidence.bound":
		return StageRelease
	case "artifact.layout", "artifact.image", "artifact.link":
		return StageRelease
	case "artifact.digest":
		inputs := argStrings(step.Args, "inputs")
		if len(inputs) == 0 {
			return StageRelease
		}
		for _, name := range inputs {
			kind, ok := manifestKinds[name]
			if !ok || !staticDigestKinds[strings.ToLower(kind)] {
				return StageRelease
			}
		}
		return StageStatic
	default:
		return StageStatic
	}
}

var staticDigestKinds = map[string]bool{
	"frozen-source": true, "source-manifest": true, "rule-manifest": true,
	"rules-manifest": true, "frozen-source-list": true,
}

// ActiveCases 返回指定阶段活动的场景集合与活动步骤索引。
func ActiveCases(pl *Plan, stage string) (map[string]bool, []int, []int) {
	active := map[string]bool{}
	var activeIdx, deferredIdx []int
	if pl == nil {
		return active, nil, nil
	}
	for i, step := range pl.Steps {
		if StepActive(step, stage) {
			activeIdx = append(activeIdx, i)
			for _, c := range step.Cases {
				active[c] = true
			}
		} else {
			deferredIdx = append(deferredIdx, i)
		}
	}
	return active, activeIdx, deferredIdx
}

// EvidenceScenarios 返回计划中 evidence.bound 步骤覆盖的场景（去重、稳定顺序）。
func EvidenceScenarios(pl *Plan) []string {
	if pl == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, step := range pl.Steps {
		if step.Op != "evidence.bound" {
			continue
		}
		for _, c := range step.Cases {
			if !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	return out
}

// StepStages 返回计划每个步骤解析后的阶段序列。
func StepStages(pl *Plan) []string {
	if pl == nil {
		return nil
	}
	out := make([]string, len(pl.Steps))
	for i, s := range pl.Steps {
		out[i] = s.Stage
	}
	return out
}

// EvidenceStepActive 判断计划中是否存在在当前阶段活动的 evidence.bound 步骤。
func EvidenceStepActive(pl *Plan, stage string) bool {
	if pl == nil {
		return false
	}
	for _, step := range pl.Steps {
		if step.Op == "evidence.bound" && StepActive(step, stage) {
			return true
		}
	}
	return false
}

// ActiveEvidenceScenarios 返回当前阶段活动的 evidence.bound 步骤覆盖场景。
func ActiveEvidenceScenarios(pl *Plan, stage string) []string {
	if pl == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, step := range pl.Steps {
		if step.Op != "evidence.bound" || !StepActive(step, stage) {
			continue
		}
		for _, c := range step.Cases {
			if !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	return out
}
