// Package plan 实现 M6.2 本地分析计划（plans/<ID>.json）的严格解析、编译校验与受限分析操作。
//
// 计划只组合声明式静态分析、独立批准的构建产物与既有生产证据；不执行规则代码、不访问网络。
package plan

import (
	"fmt"
	"sort"
	"strings"

	"github.com/YoFut/Standards/internal/facts"
)

const (
	// MaxPlanBytes 限制单个计划文件大小。
	MaxPlanBytes = 1 << 20
	// MaxPlanDepth 限制计划 JSON 嵌套深度。
	MaxPlanDepth = 32
	// MaxSteps 限制单计划步骤数。
	MaxSteps = 256
)

// Example 是计划内的局部语法对照，仅用于构造测试，不作为生产事实。
type Example struct {
	Path string
	Hit  string
	Pass string
}

// Step 表示一个分析步骤。
type Step struct {
	Op      string
	Cases   []string
	Args    map[string]any
	Outputs map[string][]string
	// Stage 是该步骤所属阶段（static/ci/release）。
	Stage string
}

// Plan 表示已通过结构与语义校验的分析计划。
type Plan struct {
	Schema  int64
	Rule    string
	Include []string
	Steps   []Step
	Example *Example
	// Digest 是计划文件内容的 sha256 摘要（sha256:<hex>）。
	Digest string
}

var knownOps = map[string]bool{
	"call.argument": true, "call.exempt": true, "symbol.exempt": true, "symbol.forbid": true,
	"module.edges": true, "graph.reachable": true, "flow.cast": true, "flow.sinks": true,
	"flow.dominates": true, "flow.parser": true, "flow.guard": true, "flow.lifecycle": true,
	"flow.mapping": true, "abi.signature": true, "artifact.digest": true, "artifact.layout": true,
	"artifact.image": true, "artifact.link": true, "evidence.bound": true,
}

var allowedArgs = map[string]map[string]bool{
	"call.argument":   set("receiver", "members", "index", "literal", "total", "matched"),
	"call.exempt":     set("receiver", "members", "allow", "localShadow", "kinds", "counter"),
	"symbol.exempt":   set("receiver", "members", "allow", "localShadow", "kinds", "counter"),
	"symbol.forbid":   set("counters", "byCase", "counter", "include", "excludeKinds", "requiresOrigin", "capture", "baseline", "allowlist"),
	"module.edges":    set("fromGlob", "deny", "baseline", "counter"),
	"graph.reachable": set("roots", "counters", "build", "byCase"),
	"flow.cast":       set("sources", "deny", "counter"),
	"flow.sinks":      set("sources", "byCase", "allowByCase"),
	"flow.dominates":  set("roots", "guards", "sinks", "requireErrorReturn", "total", "matched"),
	"flow.parser":     set("roots", "required", "deny", "counter", "total", "matched"),
	"flow.guard":      set("sources", "sinks", "guards"),
	"flow.lifecycle":  set("parent", "factory", "release", "allExits"),
	"flow.mapping":    set("pairs", "rejectSwap"),
	"abi.signature":   set("linkage", "counters"),
	"artifact.digest": set("inputs", "key", "metrics"),
	"artifact.layout": set("inputs", "metrics"),
	"artifact.image":  set("inputs", "deny", "metrics"),
	"artifact.link":   set("inputs", "deny", "metrics"),
	"evidence.bound":  set("requirement"),
}

func set(items ...string) map[string]bool {
	m := map[string]bool{}
	for _, it := range items {
		m[it] = true
	}
	return m
}

// Parse 严格解析并校验计划；ruleID 与 spec 来自同来源的 facts-v1 规则。
func Parse(data []byte, ruleID string, spec *facts.Spec, path string) (*Plan, error) {
	if spec == nil {
		return nil, fmt.Errorf("%s: 规则缺少 facts-v1 契约", path)
	}
	tree, issues, err := facts.ParseStrictTree(data, MaxPlanBytes, MaxPlanDepth)
	if err != nil {
		if len(issues) > 0 {
			return nil, fmt.Errorf("%s: 计划 JSON 无效: %s", path, strings.Join(issues, "；"))
		}
		return nil, fmt.Errorf("%s: 计划 JSON 无效: %v", path, err)
	}
	if len(issues) > 0 {
		return nil, fmt.Errorf("%s: 计划 JSON 无效: %s", path, strings.Join(issues, "；"))
	}
	obj, ok := tree.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: 计划顶层必须为对象", path)
	}
	allowedTop := set("schema", "rule", "include", "steps", "example")
	for k := range obj {
		if !allowedTop[k] {
			return nil, fmt.Errorf("%s: 计划含未知字段 %q", path, k)
		}
	}
	schema, ok := obj["schema"].(int64)
	if !ok || (schema != 1 && schema != 2) {
		return nil, fmt.Errorf("%s: schema 必须为整数 1 或 2", path)
	}
	rule, err := requireString(obj, "rule", path)
	if err != nil {
		return nil, err
	}
	if rule != ruleID {
		return nil, fmt.Errorf("%s: rule=%q 与规则 ID %q 不一致", path, rule, ruleID)
	}
	includes, err := requireStringList(obj, "include", path)
	if err != nil {
		return nil, err
	}
	if len(includes) == 0 {
		return nil, fmt.Errorf("%s: include 不能为空", path)
	}
	for _, inc := range includes {
		if err := ValidateGlob(inc); err != nil {
			return nil, fmt.Errorf("%s: include %q 无效: %w", path, inc, err)
		}
	}
	rawSteps, ok := obj["steps"].([]any)
	if !ok || len(rawSteps) == 0 {
		return nil, fmt.Errorf("%s: steps 必须为非空数组", path)
	}
	if len(rawSteps) > MaxSteps {
		return nil, fmt.Errorf("%s: steps 超过上限 %d", path, MaxSteps)
	}
	requiredFields := spec.RequiredFields()
	p := &Plan{Schema: schema, Rule: rule, Include: includes}
	assigned := map[string]string{}
	for i, raw := range rawSteps {
		stObj, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s: steps[%d] 必须为对象", path, i)
		}
		allowedStep := set("op", "cases", "args", "outputs")
		if schema == 2 {
			allowedStep["stage"] = true
		}
		for k := range stObj {
			if !allowedStep[k] {
				return nil, fmt.Errorf("%s: steps[%d] 含未知字段 %q", path, i, k)
			}
		}
		stepStage := ""
		if rawStage, hasStage := stObj["stage"]; hasStage {
			if schema != 2 {
				return nil, fmt.Errorf("%s: steps[%d] 仅 schema 2 允许内联 stage", path, i)
			}
			sv, ok := rawStage.(string)
			if !ok {
				return nil, fmt.Errorf("%s: steps[%d].stage 必须为字符串", path, i)
			}
			if _, ok := NormalizeStage(sv); !ok {
				return nil, fmt.Errorf("%s: steps[%d].stage=%q 未知阶段（仅 static/ci/release）", path, i, sv)
			}
			stepStage = sv
		}
		op, err := requireString(stObj, "op", fmt.Sprintf("%s steps[%d]", path, i))
		if err != nil {
			return nil, err
		}
		if !knownOps[op] {
			return nil, fmt.Errorf("%s: steps[%d].op=%q 不受支持", path, i, op)
		}
		casesRaw, ok := stObj["cases"]
		if !ok {
			return nil, fmt.Errorf("%s: steps[%d] 缺少 cases", path, i)
		}
		cases, err := toStringList(casesRaw)
		if err != nil {
			return nil, fmt.Errorf("%s: steps[%d].cases: %w", path, i, err)
		}
		seenCase := map[string]bool{}
		for _, c := range cases {
			if !spec.CaseSet[c] {
				return nil, fmt.Errorf("%s: steps[%d].cases 引用未知场景 %q", path, i, c)
			}
			if seenCase[c] {
				return nil, fmt.Errorf("%s: steps[%d].cases 重复场景 %q", path, i, c)
			}
			seenCase[c] = true
			if prev, dup := assigned[c]; dup {
				return nil, fmt.Errorf("%s: 场景 %q 被 steps[%d] 与 %q 重复分派", path, c, i, prev)
			}
			assigned[c] = fmt.Sprintf("steps[%d]", i)
		}
		args, ok := stObj["args"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s: steps[%d].args 必须为对象", path, i)
		}
		if err := validateArgs(op, args, path, i); err != nil {
			return nil, err
		}
		rawOut, ok := stObj["outputs"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s: steps[%d].outputs 必须为对象", path, i)
		}
		outputs := map[string][]string{}
		if len(rawOut) != len(cases) {
			return nil, fmt.Errorf("%s: steps[%d].outputs 键集合必须与 cases 完全一致", path, i)
		}
		for _, c := range cases {
			v, exists := rawOut[c]
			if !exists {
				return nil, fmt.Errorf("%s: steps[%d].outputs 缺少场景 %q", path, i, c)
			}
			fields, ferr := toStringList(v)
			if ferr != nil {
				return nil, fmt.Errorf("%s: steps[%d].outputs.%s: %w", path, i, c, ferr)
			}
			if err := checkOutputFields(fields, requiredFields[c]); err != nil {
				return nil, fmt.Errorf("%s: steps[%d].outputs.%s: %w", path, i, c, err)
			}
			outputs[c] = fields
		}
		for c := range rawOut {
			if !seenCase[c] {
				return nil, fmt.Errorf("%s: steps[%d].outputs 含未声明场景 %q", path, i, c)
			}
		}
		p.Steps = append(p.Steps, Step{Op: op, Cases: cases, Args: args, Outputs: outputs, Stage: stepStage})
	}
	for _, c := range spec.Cases {
		if _, ok := assigned[c]; !ok {
			return nil, fmt.Errorf("%s: 场景 %q 未分派到任何步骤", path, c)
		}
	}
	if exRaw, exists := obj["example"]; exists {
		exObj, ok := exRaw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s: example 必须为对象", path)
		}
		for k := range exObj {
			if k != "path" && k != "hit" && k != "pass" {
				return nil, fmt.Errorf("%s: example 含未知字段 %q", path, k)
			}
		}
		if len(exObj) != 3 {
			return nil, fmt.Errorf("%s: example 仅允许 path、hit、pass 三个字符串", path)
		}
		ex := &Example{}
		for k, dst := range map[string]*string{"path": &ex.Path, "hit": &ex.Hit, "pass": &ex.Pass} {
			v, ok := exObj[k].(string)
			if !ok {
				return nil, fmt.Errorf("%s: example.%s 必须为字符串", path, k)
			}
			*dst = v
		}
		if ex.Path == "" {
			return nil, fmt.Errorf("%s: example.path 不能为空", path)
		}
		if err := ValidateGlob(ex.Path); err != nil {
			return nil, fmt.Errorf("%s: example.path 无效: %w", path, err)
		}
		p.Example = ex
	}
	return p, nil
}

func checkOutputFields(got, want []string) error {
	seen := map[string]bool{}
	for _, f := range got {
		if strings.TrimSpace(f) == "" {
			return fmt.Errorf("字段名不能为空")
		}
		if seen[f] {
			return fmt.Errorf("字段 %q 重复", f)
		}
		seen[f] = true
	}
	wantSet := map[string]bool{}
	for _, f := range want {
		wantSet[f] = true
		if !seen[f] {
			return fmt.Errorf("缺少断言字段 %q", f)
		}
	}
	for f := range seen {
		if !wantSet[f] {
			return fmt.Errorf("包含未在断言中引用的字段 %q", f)
		}
	}
	return nil
}

func requireString(obj map[string]any, key, where string) (string, error) {
	v, ok := obj[key].(string)
	if !ok || strings.TrimSpace(v) == "" {
		return "", fmt.Errorf("%s: %s 必须为非空字符串", where, key)
	}
	return v, nil
}

func requireStringList(obj map[string]any, key, where string) ([]string, error) {
	raw, ok := obj[key]
	if !ok {
		return nil, fmt.Errorf("%s: 缺少 %s", where, key)
	}
	list, err := toStringList(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %w", where, key, err)
	}
	return list, nil
}

func toStringList(raw any) ([]string, error) {
	switch v := raw.(type) {
	case []string:
		return append([]string{}, v...), nil
	case []any:
		out := make([]string, 0, len(v))
		for i, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("第 %d 项必须为字符串", i)
			}
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("应为字符串数组")
	}
}

// ValidateGlob 校验项目相对 glob：拒绝绝对路径、反斜杠、盘符、UNC、.. 与空段。
func ValidateGlob(pattern string) error {
	if strings.TrimSpace(pattern) == "" {
		return fmt.Errorf("glob 为空")
	}
	if strings.Contains(pattern, "\\") {
		return fmt.Errorf("必须使用 / 分隔")
	}
	if strings.ContainsRune(pattern, 0) {
		return fmt.Errorf("含非法字符")
	}
	if strings.HasPrefix(pattern, "/") || strings.Contains(pattern, ":") {
		return fmt.Errorf("不允许绝对路径或盘符")
	}
	for _, seg := range strings.Split(pattern, "/") {
		if seg == "" {
			return fmt.Errorf("含空路径段")
		}
		if seg == "." || seg == ".." {
			return fmt.Errorf("含非法路径段 %q", seg)
		}
		if strings.Contains(seg, "**") && seg != "**" {
			return fmt.Errorf("** 必须为独立路径段")
		}
	}
	return nil
}

// validateArgs 严格校验参数键集合与值类型，拒绝未知参数与浮点/空值。
func validateArgs(op string, args map[string]any, path string, idx int) error {
	allowed := allowedArgs[op]
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !allowed[k] {
			return fmt.Errorf("%s: steps[%d] op=%s 不接受参数 %q", path, idx, op, k)
		}
		if err := validateArgValue(args[k]); err != nil {
			return fmt.Errorf("%s: steps[%d].args.%s: %w", path, idx, k, err)
		}
	}
	switch op {
	case "call.argument":
		if len(args) == 0 {
			return fmt.Errorf("%s: steps[%d] call.argument 参数为空", path, idx)
		}
		for _, k := range []string{"members"} {
			if _, ok := args[k]; !ok {
				return fmt.Errorf("%s: steps[%d] call.argument 缺少参数 %s", path, idx, k)
			}
		}
		if _, ok := args["index"]; !ok {
			return fmt.Errorf("%s: steps[%d] call.argument 缺少参数 index", path, idx)
		}
		if _, ok := args["total"]; !ok {
			return fmt.Errorf("%s: steps[%d] call.argument 缺少参数 total", path, idx)
		}
		if _, ok := args["matched"]; !ok {
			return fmt.Errorf("%s: steps[%d] call.argument 缺少参数 matched", path, idx)
		}
	case "symbol.forbid":
		if _, hasCounters := args["counters"]; !hasCounters {
			if _, hasCounter := args["counter"]; !hasCounter {
				return fmt.Errorf("%s: steps[%d] symbol.forbid 需要 counters 或 counter", path, idx)
			}
		}
	case "graph.reachable":
		if _, ok := args["roots"]; !ok {
			return fmt.Errorf("%s: steps[%d] graph.reachable 缺少 roots", path, idx)
		}
		if _, ok := args["counters"]; !ok {
			return fmt.Errorf("%s: steps[%d] graph.reachable 缺少 counters", path, idx)
		}
	case "flow.guard":
		if _, ok := args["sources"]; !ok {
			return fmt.Errorf("%s: steps[%d] flow.guard 缺少 sources", path, idx)
		}
		if _, ok := args["sinks"]; !ok {
			return fmt.Errorf("%s: steps[%d] flow.guard 缺少 sinks", path, idx)
		}
		if _, ok := args["guards"]; !ok {
			return fmt.Errorf("%s: steps[%d] flow.guard 缺少 guards", path, idx)
		}
	case "flow.lifecycle":
		for _, k := range []string{"parent", "factory", "release"} {
			if _, ok := args[k]; !ok {
				return fmt.Errorf("%s: steps[%d] flow.lifecycle 缺少 %s", path, idx, k)
			}
		}
	case "flow.mapping":
		if _, ok := args["pairs"]; !ok {
			return fmt.Errorf("%s: steps[%d] flow.mapping 缺少 pairs", path, idx)
		}
	case "artifact.digest", "artifact.layout", "artifact.image", "artifact.link":
		if _, ok := args["inputs"]; !ok {
			return fmt.Errorf("%s: steps[%d] %s 缺少 inputs", path, idx, op)
		}
		if _, ok := args["metrics"]; !ok {
			return fmt.Errorf("%s: steps[%d] %s 缺少 metrics", path, idx, op)
		}
	case "evidence.bound":
		if _, ok := args["requirement"]; !ok {
			return fmt.Errorf("%s: steps[%d] evidence.bound 缺少 requirement", path, idx)
		}
	}
	return nil
}

func validateArgValue(v any) error {
	switch x := v.(type) {
	case bool, int64, string:
		return nil
	case []any:
		if len(x) > 4096 {
			return fmt.Errorf("数组过长")
		}
		for i, item := range x {
			if err := validateArgValue(item); err != nil {
				return fmt.Errorf("[%d]: %w", i, err)
			}
		}
		return nil
	case map[string]any:
		if len(x) > 1024 {
			return fmt.Errorf("对象过大")
		}
		for k, item := range x {
			if strings.TrimSpace(k) == "" || len(k) > 256 {
				return fmt.Errorf("键非法")
			}
			if err := validateArgValue(item); err != nil {
				return fmt.Errorf("%s: %w", k, err)
			}
		}
		return nil
	case nil:
		return fmt.Errorf("不允许 null")
	default:
		return fmt.Errorf("仅允许布尔、整数、字符串、数组与对象")
	}
}
