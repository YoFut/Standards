// 本文件实现分析计划执行：按步骤分派、可信部分求值、缺失/未知编码与产物/证据组合。
package plan

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/YoFut/Standards/internal/facts"
)

// Issue 表示计划执行中发现的不完整或不可信原因。
type Issue struct {
	Code    string
	Case    string
	Op      string
	Message string
}

// ExtraDiag 表示补充静态检查（cases 为空）直接报告的违规位置。
type ExtraDiag struct {
	Path    string
	Line    int
	Column  int
	Symbol  string
	Message string
}

// DeferredStep 表示因阶段延期未执行的步骤。
type DeferredStep struct {
	Index  int
	Op     string
	Cases  []string
	Stage  string
	Reason string
}

// Outcome 表示单个计划的一次执行结果。
type Outcome struct {
	Records       []facts.Record
	Issues        []Issue
	ExtraDiags    []ExtraDiag
	Complete      bool
	Cases         map[string]bool // 已可信求值的场景
	FailedCases   map[string]bool
	Stats         Stats
	Stage         string
	ActiveSteps   int
	DeferredSteps int
	Deferred      []DeferredStep
	AllDeferred   bool
	ActiveCases   map[string]bool
}

// Stats 记录本次快照内的分析计数，用于缓存与性能验收。
type Stats struct {
	SourceDigestCalls int
	FileParses        int
	EvidenceLoads     int
	OpExecutions      int
}

// Context 提供计划执行所需的只读上下文。
type Context struct {
	Root          string // 目标根（绝对路径）
	WorkspaceRoot string // 工作区根（信任与证据所在）
	PolicyRoot    string // 本地策略根目录（绝对路径）
	PackagesRoot  string // 包根（通常同 PolicyRoot，for inputs manifest）
	Project       string
	Target        string
	RuleID        string
	RuleDigest    string
	Spec          *facts.Spec
	Matched       []string // 目标匹配文件相对路径
	SourceDigest  string
	Cache         *AnalysisCache
	Inputs        *ApprovedInputs
	InputsLoad    func() *ApprovedInputs
	Stats         *Stats
	EvidenceLoad  func() facts.EvidenceResult
}

// approvedInputs 惰性读取批准输入清单，仅在活动产物步骤实际需要时访问。
func (c Context) approvedInputs() *ApprovedInputs {
	if c.InputsLoad != nil {
		return c.InputsLoad()
	}
	if c.Inputs != nil {
		return c.Inputs
	}
	return &ApprovedInputs{ByName: map[string]ApprovedInput{}}
}

// ApprovedInput 表示经批准清单绑定的只读输入。
type ApprovedInput struct {
	Name   string
	Path   string
	Abs    string
	Digest string
	Kind   string
}

// approvedEntry 是清单中的输入元数据，不触碰输入文件本身。
type approvedEntry struct {
	Name   string
	Path   string
	Digest string
	Kind   string
}

// ApprovedInputs 表示一套批准的输入清单；按名称惰性解析与校验。
type ApprovedInputs struct {
	Root          string
	WorkspaceRoot string
	RootReal      string
	Entries       map[string]approvedEntry
	ByName        map[string]ApprovedInput
	Err           string
	errors        map[string][2]string
	mu            sync.Mutex
}

// LoadApprovedInputs 读取 <policyRoot>/inputs/manifest.json 并校验清单结构；不读取输入文件。
func LoadApprovedInputs(policyRoot, workspaceRoot string) *ApprovedInputs {
	out := &ApprovedInputs{WorkspaceRoot: workspaceRoot, Entries: map[string]approvedEntry{}, ByName: map[string]ApprovedInput{}, errors: map[string][2]string{}}
	if policyRoot == "" {
		return out
	}
	manifestPath := filepath.Join(policyRoot, "inputs", "manifest.json")
	absManifest, err := filepath.Abs(manifestPath)
	if err != nil {
		out.Err = "解析输入清单路径失败"
		return out
	}
	st, serr := os.Lstat(absManifest)
	if serr != nil {
		if os.IsNotExist(serr) {
			return out
		}
		out.Err = "读取输入清单失败: " + serr.Error()
		return out
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		out.Err = "输入清单必须为普通文件"
		return out
	}
	data, rerr := os.ReadFile(absManifest)
	if rerr != nil {
		out.Err = "读取输入清单失败: " + rerr.Error()
		return out
	}
	tree, issues, perr := facts.ParseStrictTree(data, MaxPlanBytes, MaxPlanDepth)
	if perr != nil || len(issues) > 0 {
		out.Err = "输入清单 JSON 无效"
		return out
	}
	obj, ok := tree.(map[string]any)
	if !ok {
		out.Err = "输入清单顶层必须为对象"
		return out
	}
	allowed := set("schema", "inputs")
	for k := range obj {
		if !allowed[k] {
			out.Err = "输入清单含未知字段: " + k
			return out
		}
	}
	if schema, _ := obj["schema"].(int64); schema != 1 {
		out.Err = "输入清单 schema 必须为 1"
		return out
	}
	rawInputs, ok := obj["inputs"].([]any)
	if !ok {
		out.Err = "输入清单缺少 inputs 数组"
		return out
	}
	rootReal, err := filepath.EvalSymlinks(workspaceRoot)
	if err != nil {
		rootReal = workspaceRoot
	}
	out.RootReal = rootReal
	for i, raw := range rawInputs {
		item, ok := raw.(map[string]any)
		if !ok {
			out.Err = fmt.Sprintf("输入清单 inputs[%d] 必须为对象", i)
			return out
		}
		allowedItem := set("name", "path", "digest", "kind")
		for k := range item {
			if !allowedItem[k] {
				out.Err = fmt.Sprintf("输入清单 inputs[%d] 含未知字段 %s", i, k)
				return out
			}
		}
		name, _ := item["name"].(string)
		relPath, _ := item["path"].(string)
		digest, _ := item["digest"].(string)
		kind, _ := item["kind"].(string)
		if strings.TrimSpace(name) == "" || relPath == "" || digest == "" || kind == "" {
			out.Err = fmt.Sprintf("输入清单 inputs[%d] 字段不完整", i)
			return out
		}
		if _, dup := out.Entries[name]; dup {
			out.Err = "输入清单含重复名称: " + name
			return out
		}
		if err := ValidateGlob(relPath); err != nil {
			out.Err = fmt.Sprintf("输入清单 %s 路径无效: %v", name, err)
			return out
		}
		if strings.ContainsAny(relPath, "*?[]") {
			out.Err = fmt.Sprintf("输入清单 %s 路径不能含通配符", name)
			return out
		}
		out.Entries[name] = approvedEntry{Name: name, Path: relPath, Digest: digest, Kind: kind}
	}
	return out
}

// Lookup 按名称惰性校验路径、存在性、边界与摘要，返回稳定原因码与消息。
func (a *ApprovedInputs) Lookup(name string) (ApprovedInput, string, string) {
	if a == nil {
		return ApprovedInput{}, "input_missing", "批准输入清单不可用"
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.Err != "" {
		return ApprovedInput{}, "input_missing", a.Err
	}
	if ai, ok := a.ByName[name]; ok {
		return ai, "", ""
	}
	if pair, ok := a.errors[name]; ok {
		return ApprovedInput{}, pair[0], pair[1]
	}
	recordErr := func(code, msg string) (ApprovedInput, string, string) {
		a.errors[name] = [2]string{code, msg}
		return ApprovedInput{}, code, msg
	}
	entry, ok := a.Entries[name]
	if !ok {
		return recordErr("input_missing", "缺少批准输入: "+name)
	}
	abs, aerr := filepath.Abs(filepath.Join(a.WorkspaceRoot, filepath.FromSlash(entry.Path)))
	if aerr != nil {
		return recordErr("input_invalid", "解析输入路径失败: "+name)
	}
	real, rerr := filepath.EvalSymlinks(abs)
	if rerr != nil {
		return recordErr("input_missing", fmt.Sprintf("输入 %s 不存在或不可读: %s", name, entry.Path))
	}
	if !within(a.RootReal, real) {
		return recordErr("input_invalid", fmt.Sprintf("输入 %s 链接越出工作区", name))
	}
	st, serr := os.Stat(real)
	if serr != nil || !st.Mode().IsRegular() {
		return recordErr("input_invalid", fmt.Sprintf("输入 %s 不是普通文件", name))
	}
	if st.Size() > 16*1024*1024 {
		return recordErr("input_invalid", fmt.Sprintf("输入 %s 超过大小上限", name))
	}
	fdata, ferr := os.ReadFile(real)
	if ferr != nil {
		return recordErr("input_missing", "读取输入失败: "+name)
	}
	sum := sha256.Sum256(fdata)
	got := "sha256:" + hex.EncodeToString(sum[:])
	if got != entry.Digest {
		return recordErr("input_invalid", fmt.Sprintf("输入 %s 摘要不一致（批准清单与内容不匹配）", name))
	}
	ai := ApprovedInput{Name: name, Path: entry.Path, Abs: real, Digest: entry.Digest, Kind: entry.Kind}
	a.ByName[name] = ai
	return ai, "", ""
}

func within(root, target string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// Execute 执行完整计划（等价于 release 阶段）；所有步骤独立保存结果并汇总不完整原因。
func Execute(p *Plan, ctx Context) Outcome {
	return ExecuteStage(p, ctx, StageRelease)
}

// ExecuteStage 仅执行指定阶段的活动步骤，并为延期步骤保留延期说明。
func ExecuteStage(p *Plan, ctx Context, stage string) Outcome {
	if _, ok := NormalizeStage(stage); !ok {
		stage = StageRelease
	}
	out := Outcome{Cases: map[string]bool{}, FailedCases: map[string]bool{}, Stage: stage, ActiveCases: map[string]bool{}}
	push := func(code, caseName, op, msg string) {
		out.Issues = append(out.Issues, Issue{Code: code, Case: caseName, Op: op, Message: msg})
		if caseName != "" {
			out.FailedCases[caseName] = true
		}
	}
	// 计划 include 与原目标范围取交集，不扩大边界。
	var files []string
	for _, rel := range ctx.Matched {
		if matchAny(p.Include, rel) {
			files = append(files, rel)
		}
	}
	sort.Strings(files)
	// 先确定活动步骤及活动场景集合；延期步骤不得触发任何读取或求值。
	activeCases, activeIdx, deferredIdx := ActiveCases(p, stage)
	out.ActiveCases = activeCases
	out.ActiveSteps = len(activeIdx)
	out.DeferredSteps = len(deferredIdx)
	activeSet := map[int]bool{}
	for _, i := range activeIdx {
		activeSet[i] = true
	}
	for _, i := range deferredIdx {
		step := p.Steps[i]
		out.Deferred = append(out.Deferred, DeferredStep{
			Index: i, Op: step.Op, Cases: append([]string{}, step.Cases...), Stage: step.Stage,
			Reason: "步骤阶段 " + step.Stage + " 在当前 " + stage + " 阶段延期",
		})
	}
	if len(activeIdx) == 0 {
		out.AllDeferred = true
		out.Complete = true
		return out
	}
	requiredAll := ctx.Spec.RequiredFields()
	for i, step := range p.Steps {
		if !activeSet[i] {
			continue
		}
		if ctx.Stats != nil {
			ctx.Stats.OpExecutions++
		}
		if step.Op == "evidence.bound" {
			execEvidenceStep(step, ctx, &out, push)
			continue
		}
		res := runStaticOp(step, files, ctx)
		for _, iss := range res.Issues {
			push(iss.Code, iss.Case, step.Op, iss.Message)
		}
		for _, ed := range res.ExtraDiags {
			out.ExtraDiags = append(out.ExtraDiags, ed)
		}
		for _, rec := range res.Records {
			// 校验步骤完整性与字段集合（仅活动场景）。
			if !activeCases[rec.Case] {
				continue
			}
			req := requiredAll[rec.Case]
			complete := true
			for _, f := range req {
				if _, ok := rec.Fields[f]; !ok {
					complete = false
					push("field_missing", rec.Case, step.Op, fmt.Sprintf("场景 %s 缺少字段 %s", rec.Case, f))
					break
				}
			}
			if !complete {
				continue
			}
			out.Cases[rec.Case] = true
			out.Records = append(out.Records, rec)
		}
	}
	out.Complete = len(out.Issues) == 0
	// 完整性检查只要求该阶段活动的场景；延期场景不产生 scenario_unresolved。
	for _, c := range ctx.Spec.Cases {
		if !activeCases[c] {
			continue
		}
		if _, ok := out.FailedCases[c]; ok {
			out.Complete = false
			if !out.Cases[c] {
				continue
			}
		}
		if !out.Cases[c] {
			out.Complete = false
			found := false
			for _, iss := range out.Issues {
				if iss.Case == c {
					found = true
					break
				}
			}
			if !found {
				out.Issues = append(out.Issues, Issue{Code: "scenario_unresolved", Case: c, Message: "场景未产生可信事实: " + c})
				out.FailedCases[c] = true
			}
		}
	}
	return out
}

// execEvidenceStep 仅将生产证据中分派给本步骤的场景并入事实，禁止覆盖静态结论。
func execEvidenceStep(step Step, ctx Context, out *Outcome, push func(code, caseName, op, msg string)) {
	if ctx.EvidenceLoad == nil {
		for _, c := range step.Cases {
			push("evidence_missing", c, step.Op, "缺少生产证据")
		}
		return
	}
	ev := ctx.EvidenceLoad()
	if ctx.Stats != nil {
		ctx.Stats.EvidenceLoads++
	}
	if ev.Input == nil {
		ev.Input = &facts.Input{}
	}
	// 判定文件级不可信：此时绝不对空/不可信输入求值。
	untrusted := false
	untrustedCode := "evidence_invalid"
	untrustedMsg := ""
	for i, iss := range ev.Issues {
		code := "evidence_invalid"
		if i < len(ev.Codes) {
			code = ev.Codes[i]
		}
		switch {
		case strings.HasPrefix(iss, "未找到生产证据文件"):
			untrusted = true
			untrustedCode = "evidence_missing"
			untrustedMsg = iss
		case code == "collector_unapproved", code == "evidence_expired", code == "evidence_invalid":
			untrusted = true
			untrustedCode = code
			untrustedMsg = iss
		case code == "evidence_corrupt" && (strings.Contains(iss, "JSON 解析失败") || strings.Contains(iss, "JSON 含尾随") || strings.Contains(iss, "顶层必须")):
			untrusted = true
			untrustedCode = code
			untrustedMsg = iss
		}
		if untrusted {
			break
		}
	}
	if untrusted {
		// 文件级缺口只报告一次，不为每个场景重复产生级联记录。
		out.Issues = append(out.Issues, Issue{Code: untrustedCode, Op: step.Op, Message: untrustedMsg})
		for _, c := range step.Cases {
			out.FailedCases[c] = true
		}
		return
	}
	// 收集证据记录并按场景过滤；可信部分保留。
	byCase := map[string][]facts.Record{}
	for _, rec := range ev.Input.Records {
		byCase[rec.Case] = append(byCase[rec.Case], rec)
	}
	for _, c := range step.Cases {
		recs := byCase[c]
		if len(recs) == 0 {
			push("evidence_missing", c, step.Op, "证据未覆盖场景 "+c)
			continue
		}
		for _, rec := range recs {
			out.Records = append(out.Records, rec)
		}
		out.Cases[c] = true
	}
	// 传播证据解析/校验问题（如损坏记录、缺场景）。
	for i, iss := range ev.Issues {
		if strings.HasPrefix(iss, "未找到生产证据文件") {
			continue
		}
		code := "evidence_invalid"
		if i < len(ev.Codes) {
			code = ev.Codes[i]
		}
		// 证据未覆盖其他步骤场景由本步骤处理；此处仅报告记录级问题。
		if strings.HasPrefix(iss, "证据未覆盖场景 ") {
			continue
		}
		out.Issues = append(out.Issues, Issue{Code: code, Op: step.Op, Message: iss})
	}
}

// stepResult 是静态/产物步骤的中间结果。
type stepResult struct {
	Records    []facts.Record
	Issues     []Issue
	ExtraDiags []ExtraDiag
}

func (r *stepResult) fail(code, caseName, msg string) {
	r.Issues = append(r.Issues, Issue{Code: code, Case: caseName, Message: msg})
}

func (r *stepResult) add(caseName string, fields map[string]any) {
	r.Records = append(r.Records, facts.Record{Case: caseName, Fields: fields})
}

func applyStepFilter(step Step, rel string) bool {
	// 路径分组 byCase 或步骤 include 限定语义范围。
	if argsHasStringList(step.Args, "include") {
		incs := stringListValue(step.Args["include"])
		if !matchAny(incs, rel) {
			return false
		}
	}
	if byCase, ok := step.Args["byCase"].(map[string]any); ok {
		// graph.reachable 的 byCase 用于场景文件筛选；symbol.forbid 的 byCase 用于场景映射。
		if step.Op == "symbol.forbid" {
			return true
		}
		matchedAny := false
		for caseName := range byCase {
			for _, g := range fileGlobsForCase(step.Args, caseName) {
				if matchGlob(g, rel) {
					matchedAny = true
				}
			}
		}
		if !matchedAny {
			return false
		}
	}
	return true
}

func argsHasStringList(args map[string]any, key string) bool {
	_, ok := args[key]
	return ok
}

func stringListValue(raw any) []string {
	out, _ := toStringList(raw)
	return out
}
