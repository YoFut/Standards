// Package catalog 管理内嵌规则目录、预设继承解析、规则完整性校验与参考文档生成。
//
// 文件类型：规则目录核心模型与加载器
//
// 用法：
//
//	cat, err := catalog.Load(fsys)
//	sel, err := cat.Resolve([]string{"starter-go"}, nil)
//	doc := cat.RenderDocs()
package catalog

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

const (
	// RulesVersion 表示当前内嵌规则目录版本。
	RulesVersion = "0.1"
	// SchemaVersion 表示规则、预设与配置文件当前支持的 schema 值。
	SchemaVersion = 1
)

// Engine 描述检查引擎的登记信息。
type Engine struct {
	Name        string
	Implemented bool
	Description string
}

var engineRegistry = map[string]Engine{
	"lock.verify":     {Name: "lock.verify", Description: "锁清单与内容摘要校验（计划中）"},
	"source.ast":      {Name: "source.ast", Description: "源码与编译参数 AST 检查（计划中）"},
	"report.verify":   {Name: "report.verify", Description: "检查清单与发布报告核验（计划中）"},
	"source.graph":    {Name: "source.graph", Description: "依赖与路由可达图分析（计划中）"},
	"dataflow":        {Name: "dataflow", Description: "敏感数据流分析（计划中）"},
	"config.ast":      {Name: "config.ast", Description: "配置与调用 AST 检查（计划中）"},
	"go.types":        {Name: "go.types", Implemented: true, Description: "go/analysis 与 go/types 类型解析检查"},
	"golangci-lint":   {Name: "golangci-lint", Description: "golangci-lint 适配器（计划中）"},
	"go.analysis":     {Name: "go.analysis", Description: "go/analysis 语义分析器（计划中）"},
	"go.vet":          {Name: "go.vet", Description: "go vet 适配器（计划中）"},
	"gorm.types":      {Name: "gorm.types", Description: "GORM 类型与调用检查（计划中）"},
	"tsc":             {Name: "tsc", Description: "TypeScript 编译器与配置检查（计划中）"},
	"ts.types":        {Name: "ts.types", Description: "TypeScript 类型分析器（计划中）"},
	"oxlint":          {Name: "oxlint", Description: "Oxlint 适配器（计划中）"},
	"js.ast":          {Name: "js.ast", Description: "JavaScript AST 检查（计划中）"},
	"web.ast":         {Name: "web.ast", Description: "Web 源码 AST 检查（计划中）"},
	"web.build":       {Name: "web.build", Description: "浏览器产物与变量检查（计划中）"},
	"web.lifecycle":   {Name: "web.lifecycle", Description: "框架生命周期检查（计划中）"},
	"react.lint":      {Name: "react.lint", Description: "React Lint 与 AST 检查（计划中）"},
	"vue.lint":        {Name: "vue.lint", Description: "Vue 模板与 Lint 检查（计划中）"},
	"node.ast":        {Name: "node.ast", Description: "Node 调用与路径检查（计划中）"},
	"pnpm.lock":       {Name: "pnpm.lock", Description: "包管理器锁文件与安装检查（计划中）"},
	"clang":           {Name: "clang", Description: "Clang 类型解析与 AST 检查（计划中）"},
	"gcc":             {Name: "gcc", Description: "GCC 诊断与 AST 映射（计划中）"},
	"stack-usage":     {Name: "stack-usage", Description: "-fstack-usage 结果分析（计划中）"},
	"clang-tidy":      {Name: "clang-tidy", Description: "Clang-Tidy 适配器（计划中）"},
	"firmware.ast":    {Name: "firmware.ast", Description: "固件语言 AST 检查（计划中）"},
	"firmware.alloc":  {Name: "firmware.alloc", Description: "固件分配器白名单检查（计划中）"},
	"firmware.isr":    {Name: "firmware.isr", Description: "ISR 调用链检查（计划中）"},
	"firmware.state":  {Name: "firmware.state", Description: "状态机阻塞与递归检查（计划中）"},
	"firmware.delay":  {Name: "firmware.delay", Description: "延时调用检查（计划中）"},
	"firmware.nvs":    {Name: "firmware.nvs", Description: "端口重启与 NVS 操作检查（计划中）"},
	"firmware.abi":    {Name: "firmware.abi", Description: "ABI 边界检查（计划中）"},
	"firmware.env":    {Name: "firmware.env", Description: "发布镜像环境与分区检查（计划中）"},
	"firmware.link":   {Name: "firmware.link", Description: "链接库与段大小对照（计划中）"},
	"clippy":          {Name: "clippy", Description: "Clippy 适配器（计划中）"},
	"rustc":           {Name: "rustc", Description: "rustc 诊断映射（计划中）"},
	"ble.ast":         {Name: "ble.ast", Description: "BLE 协议 AST 检查（计划中）"},
	"contract.verify": {Name: "contract.verify", Description: "冻结契约与向量验证（计划中）"},
}

var allowedLanguages = map[string]bool{
	"any":        true,
	"go":         true,
	"c":          true,
	"cpp":        true,
	"rust":       true,
	"typescript": true,
	"javascript": true,
}

var severityRank = map[string]int{
	"off":    0,
	"warn":   1,
	"error":  2,
	"forbid": 3,
}

var allowedStatuses = map[string]bool{
	"planned":     true,
	"partial":     true,
	"implemented": true,
}

var allowedScopes = map[string]bool{
	"production": true,
	"test":       true,
	"all":        true,
}

var categoryOrder = []string{
	"base", "go", "db", "ts", "js", "web", "react", "vue", "node",
	"c", "cpp", "esp32", "rust",
}

var ruleIDPattern = regexp.MustCompile(`^YF-[A-Z]+-[0-9]{3}$`)

// Rule 表示一条独立规则定义，对应 rules/<类别>/<ID>.toml。
type Rule struct {
	Schema          int            `toml:"schema"`
	ID              string         `toml:"id"`
	Title           string         `toml:"title"`
	Languages       []string       `toml:"languages"`
	Severity        string         `toml:"severity"`
	Status          string         `toml:"status"`
	Scope           string         `toml:"scope"`
	Engine          string         `toml:"engine"`
	Check           string         `toml:"check"`
	Reason          string         `toml:"reason"`
	Remedy          string         `toml:"remedy"`
	Boundary        string         `toml:"boundary"`
	Positive        string         `toml:"positive"`
	Negative        string         `toml:"negative"`
	MissingEvidence []string       `toml:"missing_evidence"`
	Uncovered       []string       `toml:"uncovered"`
	Params          map[string]any `toml:"params"`

	Category   string `toml:"-"`
	SourcePath string `toml:"-"`
}

// Preset 表示预设规则组合，对应 presets/*.toml。
type Preset struct {
	Schema     int      `toml:"schema"`
	Name       string   `toml:"name"`
	Extends    []string `toml:"extends"`
	Rules      []string `toml:"rules"`
	Release    bool     `toml:"release"`
	SourcePath string   `toml:"-"`
}

// Catalog 保存已校验的规则与预设定义。
type Catalog struct {
	Rules      map[string]*Rule
	RuleOrder  []string
	Presets    map[string]*Preset
	PresetList []string
	FS         fs.FS
}

// EngineByName 返回引擎登记信息，未登记时返回 false。
func EngineByName(name string) (Engine, bool) {
	e, ok := engineRegistry[name]
	return e, ok
}

// EngineImplemented 判断引擎是否已具备可执行适配器。
func EngineImplemented(name string) bool {
	e, ok := engineRegistry[name]
	return ok && e.Implemented
}

// Rank 返回规则级别强度，数值越大越严格。
func Rank(severity string) int {
	return severityRank[severity]
}

// IsSeverity 判断级别是否属于允许集合。
func IsSeverity(severity string) bool {
	_, ok := severityRank[severity]
	return ok
}

// IsMandatory 判断级别是否为阻断级（error 或 forbid）。
func IsMandatory(severity string) bool {
	return severity == "error" || severity == "forbid"
}

// DecodeTOMLStrict 使用成熟解析器解码 TOML，并拒绝任何未知字段。
//
// 参数：
//   - data：TOML 原始字节
//   - path：用于错误定位的相对路径
//   - out：目标结构体指针
//
// 返回：解析失败或存在未知字段时返回包含路径与字段位置的错误。
func DecodeTOMLStrict(data []byte, path string, out any) error {
	md, err := toml.Decode(string(data), out)
	if err != nil {
		return fmt.Errorf("%s: TOML 解析失败: %v", path, err)
	}
	if und := md.Undecoded(); len(und) > 0 {
		key := und[0].String()
		if line := findKeyLine(string(data), key); line > 0 {
			return fmt.Errorf("%s:%d: 未知字段 %q", path, line, key)
		}
		return fmt.Errorf("%s: 未知字段 %q", path, key)
	}
	return nil
}

// findKeyLine 在原文中查找字段所在行，用于提供明确错误位置。
func findKeyLine(content, key string) int {
	parts := strings.Split(key, ".")
	leaf := parts[len(parts)-1]
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, leaf+" ") || strings.HasPrefix(trimmed, leaf+"=") ||
			strings.HasPrefix(trimmed, leaf+" =") || strings.HasPrefix(trimmed, `"`+leaf+`"`) ||
			strings.HasPrefix(trimmed, `'`+leaf+`'`) {
			return i + 1
		}
	}
	return 0
}

// Load 从资源根目录加载并校验全部规则、预设与继承关系。
//
// 参数：
//   - fsys：包含 rules/、presets/、fixtures/ 的资源文件系统
//
// 返回：校验失败的目录返回带路径定位的错误。
func Load(fsys fs.FS) (*Catalog, error) {
	c := &Catalog{
		Rules:   map[string]*Rule{},
		Presets: map[string]*Preset{},
		FS:      fsys,
	}

	rulePaths, err := fs.Glob(fsys, "rules/*/*.toml")
	if err != nil {
		return nil, fmt.Errorf("扫描规则目录失败: %w", err)
	}
	if len(rulePaths) == 0 {
		return nil, fmt.Errorf("未找到规则文件 rules/*/*.toml")
	}
	sort.Strings(rulePaths)

	checkOwner := map[string]string{}
	for _, p := range rulePaths {
		r, err := loadRule(fsys, p)
		if err != nil {
			return nil, err
		}
		if prev, dup := c.Rules[r.ID]; dup {
			return nil, fmt.Errorf("%s: 重复规则 ID %q（已存在于 %s）", p, r.ID, prev.SourcePath)
		}
		if prev, dup := checkOwner[r.Check]; dup {
			return nil, fmt.Errorf("%s: 重复检查器 ID %q（已存在于 %s）", p, r.Check, prev)
		}
		checkOwner[r.Check] = p
		c.Rules[r.ID] = r
		c.RuleOrder = append(c.RuleOrder, r.ID)
	}

	catRank := map[string]int{}
	for i, cat := range categoryOrder {
		catRank[cat] = i
	}
	sort.SliceStable(c.RuleOrder, func(i, j int) bool {
		ri, rj := c.Rules[c.RuleOrder[i]], c.Rules[c.RuleOrder[j]]
		ai, aok := catRank[ri.Category]
		aj, ajok := catRank[rj.Category]
		if !aok {
			ai = len(categoryOrder)
		}
		if !ajok {
			aj = len(categoryOrder)
		}
		if ai != aj {
			return ai < aj
		}
		return ri.ID < rj.ID
	})

	presetPaths, err := fs.Glob(fsys, "presets/*.toml")
	if err != nil {
		return nil, fmt.Errorf("扫描预设目录失败: %w", err)
	}
	sort.Strings(presetPaths)
	for _, p := range presetPaths {
		pr, err := loadPreset(fsys, p)
		if err != nil {
			return nil, err
		}
		if prev, dup := c.Presets[pr.Name]; dup {
			return nil, fmt.Errorf("%s: 重复预设名称 %q（已存在于 %s）", p, pr.Name, prev.SourcePath)
		}
		c.Presets[pr.Name] = pr
		c.PresetList = append(c.PresetList, pr.Name)
	}
	sort.Strings(c.PresetList)

	if err := c.validatePresetGraph(); err != nil {
		return nil, err
	}
	return c, nil
}

// loadRule 读取并校验单个规则文件。
func loadRule(fsys fs.FS, p string) (*Rule, error) {
	data, err := fs.ReadFile(fsys, p)
	if err != nil {
		return nil, fmt.Errorf("%s: 读取规则失败: %w", p, err)
	}
	var r Rule
	if err := DecodeTOMLStrict(data, p, &r); err != nil {
		return nil, err
	}
	parts := strings.Split(p, "/")
	if len(parts) != 3 {
		return nil, fmt.Errorf("%s: 规则路径必须为 rules/<类别>/<ID>.toml", p)
	}
	r.Category = parts[1]
	r.SourcePath = p
	base := strings.TrimSuffix(parts[2], ".toml")
	if r.ID != base {
		return nil, fmt.Errorf("%s: id %q 与文件名 %q 不一致", p, r.ID, base)
	}
	if err := validateRule(fsys, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	return &r, nil
}

// validateRule 校验规则字段完整性以及夹具和引擎登记。
func validateRule(fsys fs.FS, r *Rule) error {
	if r.Schema != SchemaVersion {
		return fmt.Errorf("字段 schema 值 %d 不受支持，应为 %d", r.Schema, SchemaVersion)
	}
	if !ruleIDPattern.MatchString(r.ID) {
		return fmt.Errorf("字段 id 值 %q 格式错误，应为组织前缀-类别-三位数字", r.ID)
	}
	if strings.TrimSpace(r.Title) == "" {
		return fmt.Errorf("字段 title 不能为空")
	}
	if len(r.Languages) == 0 {
		return fmt.Errorf("字段 languages 不能为空")
	}
	for _, lang := range r.Languages {
		if !allowedLanguages[lang] {
			return fmt.Errorf("字段 languages 含未知语言 %q", lang)
		}
	}
	if !IsSeverity(r.Severity) {
		return fmt.Errorf("字段 severity 值 %q 不是 forbid、error、warn、off 之一", r.Severity)
	}
	if !allowedStatuses[r.Status] {
		return fmt.Errorf("字段 status 值 %q 不是 planned、partial、implemented 之一", r.Status)
	}
	if !allowedScopes[r.Scope] {
		return fmt.Errorf("字段 scope 值 %q 不是 production、test、all 之一", r.Scope)
	}
	eng, ok := EngineByName(r.Engine)
	if !ok {
		return fmt.Errorf("字段 engine 引用了未登记引擎 %q", r.Engine)
	}
	if strings.TrimSpace(r.Check) == "" {
		return fmt.Errorf("字段 check 不能为空")
	}
	if strings.TrimSpace(r.Reason) == "" {
		return fmt.Errorf("字段 reason 不能为空")
	}
	if strings.TrimSpace(r.Remedy) == "" {
		return fmt.Errorf("字段 remedy 不能为空")
	}
	if _, err := r.Symbols(); err != nil {
		return fmt.Errorf("字段 params.symbols 无效: %w", err)
	}
	switch r.Status {
	case "implemented":
		if !eng.Implemented {
			return fmt.Errorf("规则标记 implemented 但引擎 %q 尚未实现", r.Engine)
		}
		if err := validateFixture(fsys, r.Positive, "positive"); err != nil {
			return err
		}
		if err := validateFixture(fsys, r.Negative, "negative"); err != nil {
			return err
		}
	case "partial":
		if len(r.Uncovered) == 0 {
			return fmt.Errorf("规则标记 partial 但字段 uncovered 为空")
		}
		if err := validateFixture(fsys, r.Positive, "positive"); err != nil {
			return err
		}
		if err := validateFixture(fsys, r.Negative, "negative"); err != nil {
			return err
		}
	case "planned":
		if len(r.MissingEvidence) == 0 {
			return fmt.Errorf("规则标记 planned 但字段 missing_evidence 为空")
		}
	}
	return nil
}

// validateFixture 校验夹具路径为安全的相对路径且资源存在。
func validateFixture(fsys fs.FS, fixture, field string) error {
	if fixture == "" {
		return fmt.Errorf("字段 %s 不能为空", field)
	}
	if err := ValidateRelativePath(fixture); err != nil {
		return fmt.Errorf("字段 %s 路径无效: %w", field, err)
	}
	if _, err := fs.Stat(fsys, fixture); err != nil {
		return fmt.Errorf("字段 %s 指向的夹具 %q 不存在", field, fixture)
	}
	return nil
}

// ValidateRelativePath 拒绝绝对路径、反斜杠与 .. 越界路径。
func ValidateRelativePath(p string) error {
	if p == "" {
		return fmt.Errorf("路径为空")
	}
	if strings.Contains(p, "\\") {
		return fmt.Errorf("路径必须使用 / 分隔: %q", p)
	}
	if strings.HasPrefix(p, "/") || strings.Contains(p, ":") {
		return fmt.Errorf("不允许绝对路径: %q", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("路径含非法段 %q: %q", seg, p)
		}
	}
	if path.Clean(p) != p {
		return fmt.Errorf("路径未规范化: %q", p)
	}
	return nil
}

// Symbols 返回规则参数中的 symbols 列表。
func (r *Rule) Symbols() ([]string, error) {
	if r.Params == nil {
		return nil, nil
	}
	raw, ok := r.Params["symbols"]
	if !ok {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		if ss, ok2 := raw.([]string); ok2 {
			return ss, nil
		}
		return nil, fmt.Errorf("应为字符串数组")
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		s, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("数组元素必须为字符串")
		}
		if strings.TrimSpace(s) == "" {
			return nil, fmt.Errorf("数组元素不能为空")
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("数组不能为空")
	}
	return out, nil
}

// loadPreset 读取并校验单个预设文件。
func loadPreset(fsys fs.FS, p string) (*Preset, error) {
	data, err := fs.ReadFile(fsys, p)
	if err != nil {
		return nil, fmt.Errorf("%s: 读取预设失败: %w", p, err)
	}
	var pr Preset
	if err := DecodeTOMLStrict(data, p, &pr); err != nil {
		return nil, err
	}
	pr.SourcePath = p
	base := strings.TrimSuffix(path.Base(p), ".toml")
	expected := base
	if pr.Schema != SchemaVersion {
		return nil, fmt.Errorf("%s: 字段 schema 值 %d 不受支持，应为 %d", p, pr.Schema, SchemaVersion)
	}
	if pr.Name != expected {
		return nil, fmt.Errorf("%s: name %q 与文件位置期望的 %q 不一致", p, pr.Name, expected)
	}
	if len(pr.Rules) == 0 && len(pr.Extends) == 0 {
		return nil, fmt.Errorf("%s: rules 与 extends 不能同时为空", p)
	}
	return &pr, nil
}

// validatePresetGraph 校验预设继承引用、规则引用与继承环。
func (c *Catalog) validatePresetGraph() error {
	for _, name := range c.PresetList {
		p := c.Presets[name]
		for _, ext := range p.Extends {
			if _, ok := c.Presets[ext]; !ok {
				return fmt.Errorf("%s: 继承的预设 %q 不存在", p.SourcePath, ext)
			}
		}
		for _, rid := range p.Rules {
			if _, ok := c.Rules[rid]; !ok {
				return fmt.Errorf("%s: 规则 %q 不存在", p.SourcePath, rid)
			}
		}
	}
	state := map[string]int{}
	var stack []string
	var visit func(name string) error
	visit = func(name string) error {
		if state[name] == 1 {
			idx := 0
			for i, n := range stack {
				if n == name {
					idx = i
					break
				}
			}
			chain := append(append([]string{}, stack[idx:]...), name)
			return fmt.Errorf("%s: 预设继承环: %s", c.Presets[name].SourcePath, strings.Join(chain, " -> "))
		}
		if state[name] == 2 {
			return nil
		}
		state[name] = 1
		stack = append(stack, name)
		for _, ext := range c.Presets[name].Extends {
			if err := visit(ext); err != nil {
				return err
			}
		}
		stack = stack[:len(stack)-1]
		state[name] = 2
		return nil
	}
	for _, name := range c.PresetList {
		if err := visit(name); err != nil {
			return err
		}
	}
	return nil
}

// RuleByID 按主键查询规则，别名不得替代主键。
func (c *Catalog) RuleByID(id string) (*Rule, bool) {
	r, ok := c.Rules[id]
	return r, ok
}

// SelectedRule 表示解析后的单条规则及其最终级别与来源预设。
type SelectedRule struct {
	Rule     *Rule
	Severity string
	Sources  []string
}

// Selection 表示配置解析后的规则集合与发布能力。
type Selection struct {
	Rules          []SelectedRule
	Presets        []string
	ReleaseAllowed bool
}

// Resolve 解析预设继承图并应用项目规则覆盖，拒绝降级强制规则与未知引用。
//
// 参数：
//   - presetNames：按顺序选择的预设名称
//   - overrides：项目配置中的规则级别覆盖表
//
// 返回：解析成功的规则集合；未知预设、未知规则、降级强制规则返回错误。
func (c *Catalog) Resolve(presetNames []string, overrides map[string]string) (*Selection, error) {
	if len(presetNames) == 0 {
		return nil, fmt.Errorf("至少需要选择一个预设")
	}
	sources := map[string][]string{}
	releaseAllowed := true
	var involved []string
	involvedSet := map[string]bool{}

	var walk func(name string, stack []string) error
	walk = func(name string, stack []string) error {
		for _, s := range stack {
			if s == name {
				return fmt.Errorf("预设继承环: %s", strings.Join(append(stack, name), " -> "))
			}
		}
		p, ok := c.Presets[name]
		if !ok {
			return fmt.Errorf("未知预设 %q", name)
		}
		if !involvedSet[name] {
			involvedSet[name] = true
			involved = append(involved, name)
		}
		if !p.Release {
			releaseAllowed = false
		}
		nextStack := append(append([]string{}, stack...), name)
		for _, ext := range p.Extends {
			if err := walk(ext, nextStack); err != nil {
				return err
			}
		}
		for _, rid := range p.Rules {
			found := false
			for _, existing := range sources[rid] {
				if existing == name {
					found = true
					break
				}
			}
			if !found {
				sources[rid] = append(sources[rid], name)
			}
		}
		return nil
	}
	for _, name := range presetNames {
		if err := walk(name, nil); err != nil {
			return nil, err
		}
	}

	sel := &Selection{
		Presets:        involved,
		ReleaseAllowed: releaseAllowed,
	}
	selectedByID := map[string]*SelectedRule{}
	for _, rid := range c.RuleOrder {
		srcs, ok := sources[rid]
		if !ok {
			continue
		}
		r := c.Rules[rid]
		sr := SelectedRule{
			Rule:     r,
			Severity: r.Severity,
			Sources:  append([]string{}, srcs...),
		}
		sel.Rules = append(sel.Rules, sr)
	}
	for i := range sel.Rules {
		selectedByID[sel.Rules[i].Rule.ID] = &sel.Rules[i]
	}

	for rid, target := range overrides {
		sr, ok := selectedByID[rid]
		if !ok {
			return nil, fmt.Errorf("规则覆盖引用了未选中的规则 %q", rid)
		}
		if !IsSeverity(target) {
			return nil, fmt.Errorf("规则 %s 的目标级别 %q 不是 forbid、error、warn、off 之一", rid, target)
		}
		if err := validateOverride(sr.Rule.Severity, target); err != nil {
			return nil, fmt.Errorf("规则 %s 配置降级被拒绝: %w", rid, err)
		}
		sr.Severity = target
	}
	return sel, nil
}

// validateOverride 限制本地配置只能收紧或在允许范围内调整级别，不能降级强制规则。
func validateOverride(base, target string) error {
	switch base {
	case "forbid":
		if target != "forbid" {
			return fmt.Errorf("forbid 规则不可变更级别")
		}
	case "error":
		if Rank(target) < Rank("error") {
			return fmt.Errorf("error 规则不可降级为 %s", target)
		}
	case "warn":
		if target != "warn" && target != "error" && target != "off" {
			return fmt.Errorf("warn 规则仅可设为 warn、error 或 off")
		}
	case "off":
		if target != "off" && target != "warn" && target != "error" {
			return fmt.Errorf("off 规则仅可设为 off、warn 或 error")
		}
	default:
		return fmt.Errorf("未知基础级别 %q", base)
	}
	return nil
}
