// 本文件定义 .yofut.lock 的结构、严格读取、校验与漂移比较。
package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/YoFut/Standards/internal/catalog"
)

var digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ToolLock 记录单个外部工具的批准版本。
type ToolLock struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// PlatformLock 记录当前平台下各工具可执行文件的批准摘要。
type PlatformLock struct {
	Tools map[string]string `json:"tools"`
}

// LocalSourceLock 记录单个本地策略目录的规则、预设与夹具摘要。
type LocalSourceLock struct {
	Root           string `json:"root"`
	RulesDigest    string `json:"rulesDigest"`
	PresetsDigest  string `json:"presetsDigest"`
	FixturesDigest string `json:"fixturesDigest"`
	// PlansDigest 覆盖 plans/<ID>.json 的规范化相对路径与内容；无计划时省略以兼容旧锁。
	PlansDigest string `json:"plansDigest,omitempty"`
	// StagesDigest 覆盖显式阶段表 stages.json 与 schema 2 内联阶段；无显式阶段时省略。
	StagesDigest string `json:"stagesDigest,omitempty"`
}

// LockSchemaVersionM6 表示 M6 范围/精确策略锁结构版本。
const LockSchemaVersionM6 = 2

// TargetLock 记录单个工程目标的配置与策略摘要。
type TargetLock struct {
	Name         string            `json:"name"`
	Root         string            `json:"root"`
	Kind         string            `json:"kind"`
	Presets      []string          `json:"presets"`
	Include      []string          `json:"include"`
	Exclude      []string          `json:"exclude"`
	Toolchain    map[string]string `json:"toolchain,omitempty"`
	PolicyDigest string            `json:"policyDigest"`
}

// ToolPolicyLock 记录单个工具按范围规范化后的策略摘要。
type ToolPolicyLock struct {
	Tool      string `json:"tool"`
	Policy    string `json:"policy"`
	Digest    string `json:"digest"`
	Mandatory bool   `json:"mandatory,omitempty"`
}

// Lock 表示 .yofut.lock 的完整内容。
type Lock struct {
	Schema             int                     `json:"schema"`
	CLIVersion         string                  `json:"cliVersion"`
	RulesVersion       string                  `json:"rulesVersion"`
	RulesDigest        string                  `json:"rulesDigest"`
	PresetsDigest      string                  `json:"presetsDigest"`
	ConfigDigest       string                  `json:"configDigest"`
	Strategy           string                  `json:"strategy,omitempty"`
	Targets            []TargetLock            `json:"targets,omitempty"`
	ToolPolicies       []ToolPolicyLock        `json:"toolPolicies,omitempty"`
	CapabilitiesDigest string                  `json:"capabilitiesDigest,omitempty"`
	Tools              []ToolLock              `json:"tools"`
	Platforms          map[string]PlatformLock `json:"platforms"`
	LocalSources       []LocalSourceLock       `json:"localSources,omitempty"`
	AdaptersDigest     string                  `json:"adaptersDigest,omitempty"`
	EvidenceDigest     string                  `json:"evidenceDigest,omitempty"`
}

// PlatformKey 返回当前运行平台键，如 windows/amd64。
func PlatformKey() string {
	return runtime.GOOS + "/" + runtime.GOARCH
}

// NewLock 构造锁对象并规范化工具顺序。
func NewLock(cliVersion string, rulesVersion, rulesDigest, presetsDigest, configDigest string,
	tools []ToolLock, platforms map[string]PlatformLock) *Lock {
	ts := append([]ToolLock{}, tools...)
	sort.Slice(ts, func(i, j int) bool { return ts[i].Name < ts[j].Name })
	ps := map[string]PlatformLock{}
	for k, v := range platforms {
		toolsCopy := map[string]string{}
		for tk, tv := range v.Tools {
			toolsCopy[tk] = tv
		}
		ps[k] = PlatformLock{Tools: toolsCopy}
	}
	return &Lock{
		Schema:        SchemaVersion,
		CLIVersion:    cliVersion,
		RulesVersion:  rulesVersion,
		RulesDigest:   rulesDigest,
		PresetsDigest: presetsDigest,
		ConfigDigest:  configDigest,
		Tools:         ts,
		Platforms:     ps,
	}
}

// Marshal 输出确定性、无时间戳、无绝对路径的 JSON 文本。
func (l *Lock) Marshal() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(l); err != nil {
		return nil, fmt.Errorf("编码锁文件失败: %w", err)
	}
	return buf.Bytes(), nil
}

// UnmarshalLock 严格解析锁文件 JSON，拒绝未知字段与尾随内容。
func UnmarshalLock(data []byte) (*Lock, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var l Lock
	if err := dec.Decode(&l); err != nil {
		return nil, fmt.Errorf("锁文件 JSON 解析失败: %v", err)
	}
	if err := ensureJSONEOF(dec); err != nil {
		return nil, fmt.Errorf("锁文件 JSON 解析失败: %v", err)
	}
	if err := l.Validate(); err != nil {
		return nil, err
	}
	return &l, nil
}

// ensureJSONEOF 确保 JSON 解码后没有额外内容。
func ensureJSONEOF(dec *json.Decoder) error {
	var extra any
	err := dec.Decode(&extra)
	if err == io.EOF {
		return nil
	}
	if err == nil {
		return fmt.Errorf("存在多余 JSON 内容")
	}
	return err
}

// Validate 校验锁文件字段完整性与摘要格式。
func (l *Lock) Validate() error {
	if l.Schema == LockSchemaVersionM6 {
		return validateLockV2(l)
	}
	if l.Schema != SchemaVersion {
		return fmt.Errorf("%s: 字段 schema 值 %d 不受支持，应为 %d 或 %d", LockFileName, l.Schema, SchemaVersion, LockSchemaVersionM6)
	}
	if strings.TrimSpace(l.CLIVersion) == "" {
		return fmt.Errorf("%s: 字段 cliVersion 不能为空", LockFileName)
	}
	if strings.TrimSpace(l.RulesVersion) == "" {
		return fmt.Errorf("%s: 字段 rulesVersion 不能为空", LockFileName)
	}
	for name, val := range map[string]string{
		"rulesDigest":   l.RulesDigest,
		"presetsDigest": l.PresetsDigest,
		"configDigest":  l.ConfigDigest,
	} {
		if !digestPattern.MatchString(val) {
			return fmt.Errorf("%s: 字段 %s 不是合法的 sha256 摘要", LockFileName, name)
		}
	}
	for i, t := range l.Tools {
		if strings.TrimSpace(t.Name) == "" || strings.TrimSpace(t.Version) == "" {
			return fmt.Errorf("%s: tools[%d] 的 name 与 version 不能为空", LockFileName, i)
		}
	}
	if l.Platforms == nil {
		return fmt.Errorf("%s: 字段 platforms 不能为空", LockFileName)
	}
	for plat, entry := range l.Platforms {
		if !strings.Contains(plat, "/") {
			return fmt.Errorf("%s: 平台键 %q 格式应为 os/arch", LockFileName, plat)
		}
		for tool, digest := range entry.Tools {
			if strings.TrimSpace(tool) == "" {
				return fmt.Errorf("%s: 平台 %s 含空工具名", LockFileName, plat)
			}
			if !digestPattern.MatchString(digest) {
				return fmt.Errorf("%s: 平台 %s 工具 %s 的摘要格式非法", LockFileName, plat, tool)
			}
		}
	}
	seenRoots := map[string]bool{}
	for i, src := range l.LocalSources {
		if err := catalog.ValidateRelativePath(src.Root); err != nil {
			return fmt.Errorf("%s: localSources[%d].root 无效: %w", LockFileName, i, err)
		}
		if seenRoots[src.Root] {
			return fmt.Errorf("%s: localSources 含重复根目录 %q", LockFileName, src.Root)
		}
		seenRoots[src.Root] = true
		for name, val := range map[string]string{
			"rulesDigest": src.RulesDigest, "presetsDigest": src.PresetsDigest, "fixturesDigest": src.FixturesDigest,
		} {
			if !digestPattern.MatchString(val) {
				return fmt.Errorf("%s: localSources[%d].%s 不是合法的 sha256 摘要", LockFileName, i, name)
			}
		}
		if src.PlansDigest != "" && !digestPattern.MatchString(src.PlansDigest) {
			return fmt.Errorf("%s: localSources[%d].plansDigest 不是合法的 sha256 摘要", LockFileName, i)
		}
		if src.StagesDigest != "" && !digestPattern.MatchString(src.StagesDigest) {
			return fmt.Errorf("%s: localSources[%d].stagesDigest 不是合法的 sha256 摘要", LockFileName, i)
		}
	}
	if l.AdaptersDigest != "" && !digestPattern.MatchString(l.AdaptersDigest) {
		return fmt.Errorf("%s: 字段 adaptersDigest 不是合法的 sha256 摘要", LockFileName)
	}
	if l.EvidenceDigest != "" && !digestPattern.MatchString(l.EvidenceDigest) {
		return fmt.Errorf("%s: 字段 evidenceDigest 不是合法的 sha256 摘要", LockFileName)
	}
	return nil
}

// ReadLock 读取并校验项目锁文件。
//
// 参数：
//   - root：项目根目录
//
// 返回：锁对象与原始字节；缺失或格式错误时返回错误。
func ReadLock(root string) (*Lock, []byte, error) {
	p := filepath.Join(root, LockFileName)
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, fmt.Errorf("未找到锁文件 %s", LockFileName)
		}
		return nil, nil, fmt.Errorf("读取 %s 失败: %w", LockFileName, err)
	}
	l, err := UnmarshalLock(data)
	if err != nil {
		return nil, data, err
	}
	return l, data, nil
}

// LockFileDigest 计算锁文件原始内容的稳定摘要，用于报告展示。
func LockFileDigest(data []byte) string {
	return DigestFile(LockFileName, data)
}

// CompareLock 比较期望锁与现有锁，返回所有漂移说明。
//
// 参数：
//   - lock：现有锁文件内容
//   - want：按当前配置、规则目录与工具重新计算的期望锁
//
// 返回：漂移说明列表，空切片表示一致。
func CompareLock(lock, want *Lock) []string {
	if lock.Schema == LockSchemaVersionM6 || want.Schema == LockSchemaVersionM6 {
		return compareLockV2(lock, want)
	}
	var diffs []string
	if lock.RulesDigest != want.RulesDigest {
		diffs = append(diffs, fmt.Sprintf("规则目录摘要漂移: 锁文件 %s，当前 %s", lock.RulesDigest, want.RulesDigest))
	}
	if lock.PresetsDigest != want.PresetsDigest {
		diffs = append(diffs, fmt.Sprintf("预设摘要漂移: 锁文件 %s，当前 %s", lock.PresetsDigest, want.PresetsDigest))
	}
	if lock.ConfigDigest != want.ConfigDigest {
		diffs = append(diffs, fmt.Sprintf("配置摘要漂移: 锁文件 %s，当前 %s", lock.ConfigDigest, want.ConfigDigest))
	}
	lockTools := map[string]string{}
	for _, t := range lock.Tools {
		lockTools[t.Name] = t.Version
	}
	wantTools := map[string]string{}
	for _, t := range want.Tools {
		wantTools[t.Name] = t.Version
	}
	names := make([]string, 0, len(lockTools)+len(wantTools))
	seen := map[string]bool{}
	for n := range lockTools {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	for n := range wantTools {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		lv, lok := lockTools[name]
		wv, wok := wantTools[name]
		switch {
		case !lok:
			diffs = append(diffs, fmt.Sprintf("锁文件缺少工具 %s 的版本记录", name))
		case !wok:
			diffs = append(diffs, fmt.Sprintf("锁文件包含未选中的工具记录 %s", name))
		case lv != wv:
			diffs = append(diffs, fmt.Sprintf("工具 %s 版本漂移: 锁文件 %q，当前 %q", name, lv, wv))
		}
	}
	lockLocal := map[string]LocalSourceLock{}
	for _, src := range lock.LocalSources {
		lockLocal[src.Root] = src
	}
	wantLocal := map[string]LocalSourceLock{}
	for _, src := range want.LocalSources {
		wantLocal[src.Root] = src
	}
	localRoots := make([]string, 0, len(lockLocal)+len(wantLocal))
	seenLocal := map[string]bool{}
	for root := range lockLocal {
		if !seenLocal[root] {
			seenLocal[root] = true
			localRoots = append(localRoots, root)
		}
	}
	for root := range wantLocal {
		if !seenLocal[root] {
			seenLocal[root] = true
			localRoots = append(localRoots, root)
		}
	}
	sort.Strings(localRoots)
	for _, root := range localRoots {
		lv, lok := lockLocal[root]
		wv, wok := wantLocal[root]
		switch {
		case !lok:
			diffs = append(diffs, fmt.Sprintf("锁文件缺少本地规则来源 %s 的摘要（本地规则或 policy 目录已启用），锁文件漂移", root))
		case !wok:
			diffs = append(diffs, fmt.Sprintf("锁文件包含已移除的本地规则来源 %s，锁文件漂移", root))
		default:
			if lv.RulesDigest != wv.RulesDigest {
				diffs = append(diffs, fmt.Sprintf("本地规则来源 %s 的规则摘要漂移: 锁文件 %s，当前 %s", root, lv.RulesDigest, wv.RulesDigest))
			}
			if lv.PresetsDigest != wv.PresetsDigest {
				diffs = append(diffs, fmt.Sprintf("本地规则来源 %s 的预设摘要漂移: 锁文件 %s，当前 %s", root, lv.PresetsDigest, wv.PresetsDigest))
			}
			if lv.FixturesDigest != wv.FixturesDigest {
				diffs = append(diffs, fmt.Sprintf("本地规则来源 %s 的夹具摘要漂移: 锁文件 %s，当前 %s", root, lv.FixturesDigest, wv.FixturesDigest))
			}
			if lv.PlansDigest != wv.PlansDigest {
				if lv.PlansDigest == "" && wv.PlansDigest != "" {
					diffs = append(diffs, fmt.Sprintf("[计划待迁移] 本地规则来源 %s 未记录分析计划摘要: 锁文件缺少 plansDigest，当前 %s", root, wv.PlansDigest))
				} else {
					diffs = append(diffs, fmt.Sprintf("[计划漂移] 本地规则来源 %s 的分析计划摘要不一致: 锁文件 %q，当前 %q", root, lv.PlansDigest, wv.PlansDigest))
				}
			}
			if lv.StagesDigest != wv.StagesDigest {
				if lv.StagesDigest == "" && wv.StagesDigest != "" {
					diffs = append(diffs, fmt.Sprintf("[阶段待迁移] 本地规则来源 %s 未记录阶段摘要: 锁文件缺少 stagesDigest，当前 %s", root, wv.StagesDigest))
				} else {
					diffs = append(diffs, fmt.Sprintf("[阶段漂移] 本地规则来源 %s 的阶段摘要不一致: 锁文件 %q，当前 %q", root, lv.StagesDigest, wv.StagesDigest))
				}
			}
		}
	}
	if lock.AdaptersDigest != want.AdaptersDigest {
		diffs = append(diffs, fmt.Sprintf("本地适配器版本摘要漂移: 锁文件 %q，当前 %q", lock.AdaptersDigest, want.AdaptersDigest))
	}
	if lock.EvidenceDigest != want.EvidenceDigest {
		diffs = append(diffs, fmt.Sprintf("facts 证据摘要漂移: 锁文件 %q，当前 %q（请显式运行 lock --update）", lock.EvidenceDigest, want.EvidenceDigest))
	}
	for plat, wantPlat := range want.Platforms {
		lockPlat, ok := lock.Platforms[plat]
		if !ok {
			diffs = append(diffs, fmt.Sprintf("锁文件缺少平台 %s 的工具摘要", plat))
			continue
		}
		toolNames := make([]string, 0, len(wantPlat.Tools))
		for t := range wantPlat.Tools {
			toolNames = append(toolNames, t)
		}
		sort.Strings(toolNames)
		for _, tool := range toolNames {
			got, ok := lockPlat.Tools[tool]
			if !ok {
				diffs = append(diffs, fmt.Sprintf("锁文件缺少平台 %s 工具 %s 的摘要", plat, tool))
				continue
			}
			if got != wantPlat.Tools[tool] {
				diffs = append(diffs, fmt.Sprintf("平台 %s 工具 %s 摘要漂移: 锁文件 %s，当前 %s", plat, tool, got, wantPlat.Tools[tool]))
			}
		}
	}
	return diffs
}
