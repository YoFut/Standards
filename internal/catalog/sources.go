// 本文件实现多来源规则目录加载：内嵌公共来源与显式本地来源的确定性合并。
package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/YoFut/Standards/internal/facts"
	"github.com/YoFut/Standards/internal/plan"
)

var (
	// publicRuleIDPattern 只允许公共 YF 前缀规则。
	publicRuleIDPattern = regexp.MustCompile(`^YF-[A-Z]+-[0-9]{3}$`)
	// localRuleIDPattern 允许 2 到 16 个大写字母前缀，但不得占用 YF。
	localRuleIDPattern = regexp.MustCompile(`^([A-Z]{2,16})-[A-Z]+-[0-9]{3}$`)
)

// Source 表示一个规则来源：内嵌公共目录或显式声明的本地受限目录。
type Source struct {
	// Kind 为 builtin 或 local。
	Kind string
	// Root 为本地来源相对项目根的目录，例如 .yofut；公共来源为空或 builtin。
	Root string
	// FS 为受限文件系统；本地来源由 os.DirFS 指向已校验的目录树。
	FS fs.FS
}

// DisplayPath 返回带来源定位的路径文本，用于诊断与规则来源追踪。
func (s Source) DisplayPath(rel string) string {
	if s.Kind == "local" && s.Root != "" {
		return s.Root + "/" + rel
	}
	return rel
}

// Label 返回来源展示标签。
func (s Source) Label() string {
	if s.Kind == "local" && s.Root != "" {
		return s.Root
	}
	return "builtin"
}

// LoadSources 按来源顺序加载规则与预设并统一校验冲突、继承与发布资格。
//
// 参数：
//   - sources：首个通常为公共内嵌来源，其后为显式声明的本地来源
//
// 返回：合并后的目录；重复规则 ID、检查器 ID、预设名、跨来源覆盖或非法 ID 返回错误。
func LoadSources(sources []Source) (*Catalog, error) {
	if len(sources) == 0 {
		return nil, fmt.Errorf("至少需要一个规则来源")
	}
	c := &Catalog{
		Rules:   map[string]*Rule{},
		Presets: map[string]*Preset{},
	}
	for i, src := range sources {
		if src.FS == nil {
			return nil, fmt.Errorf("规则来源 %d 缺少文件系统", i)
		}
		if src.Kind != "builtin" && src.Kind != "local" {
			return nil, fmt.Errorf("规则来源 %d 类型 %q 不受支持", i, src.Kind)
		}
		if src.Kind == "local" && strings.TrimSpace(src.Root) == "" {
			return nil, fmt.Errorf("本地规则来源缺少相对根目录")
		}
		srcCopy := src
		c.Sources = append(c.Sources, srcCopy)

		rulePaths, err := fs.Glob(srcCopy.FS, "rules/*/*.toml")
		if err != nil {
			return nil, fmt.Errorf("扫描规则目录失败（%s）: %w", srcCopy.Label(), err)
		}
		sort.Strings(rulePaths)
		if len(rulePaths) == 0 && srcCopy.Kind == "builtin" {
			return nil, fmt.Errorf("未找到规则文件 rules/*/*.toml")
		}
		for _, p := range rulePaths {
			r, err := loadRule(srcCopy, p)
			if err != nil {
				return nil, err
			}
			if prev, dup := c.Rules[r.ID]; dup {
				return nil, fmt.Errorf("%s: 重复规则 ID %q（已存在于 %s）", r.SourcePath, r.ID, prev.SourcePath)
			}
			for _, existing := range c.Rules {
				if existing.Check == r.Check {
					return nil, fmt.Errorf("%s: 重复检查器 ID %q（已存在于 %s）", r.SourcePath, r.Check, existing.SourcePath)
				}
			}
			c.Rules[r.ID] = r
			c.RuleOrder = append(c.RuleOrder, r.ID)
		}

		// M6.2/M6.3：本地来源可附带 plans/<ID>.json 与可选 stages.json。
		if srcCopy.Kind == "local" {
			planPaths, perr := fs.Glob(srcCopy.FS, "plans/*.json")
			if perr != nil {
				return nil, fmt.Errorf("扫描本地分析计划失败（%s）: %w", srcCopy.Label(), perr)
			}
			sort.Strings(planPaths)
			plansByID := map[string]*plan.Plan{}
			for _, pp := range planPaths {
				base := strings.TrimSuffix(path.Base(pp), ".json")
				rule, ok := c.Rules[base]
				if !ok {
					return nil, fmt.Errorf("%s: 分析计划引用了未知规则 %q", srcCopy.DisplayPath(pp), base)
				}
				if rule.SourceKind != "local" || rule.SourceRoot != srcCopy.Root {
					return nil, fmt.Errorf("%s: 分析计划 %q 与规则来源不一致（跨来源复用拒绝）", srcCopy.DisplayPath(pp), base)
				}
				if rule.Evaluator() != facts.EvaluatorName {
					return nil, fmt.Errorf("%s: 分析计划仅适用于 facts-v1 规则 %q", srcCopy.DisplayPath(pp), base)
				}
				data, rerr := fs.ReadFile(srcCopy.FS, pp)
				if rerr != nil {
					return nil, fmt.Errorf("%s: 读取分析计划失败: %w", srcCopy.DisplayPath(pp), rerr)
				}
				spec, serr := facts.EvaluateParams(rule.ID, rule.Params)
				if serr != nil {
					return nil, fmt.Errorf("%s: 规则契约无效: %w", srcCopy.DisplayPath(pp), serr)
				}
				pl, perr := plan.Parse(data, rule.ID, spec, srcCopy.DisplayPath(pp))
				if perr != nil {
					return nil, perr
				}
				sum := sha256.Sum256(data)
				pl.Digest = "sha256:" + hex.EncodeToString(sum[:])
				rule.Plan = pl
				rule.PlanPath = srcCopy.DisplayPath(pp)
				rule.PlanDigest = pl.Digest
				plansByID[rule.ID] = pl
			}
			// 可选 stages.json：严格校验并完整覆盖本来源计划。
			if stData, serr := fs.ReadFile(srcCopy.FS, "stages.json"); serr == nil {
				table, terr := plan.ParseStages(stData, srcCopy.DisplayPath("stages.json"))
				if terr != nil {
					return nil, terr
				}
				if aerr := plan.ApplyStages(table, plansByID, srcCopy.DisplayPath("stages.json")); aerr != nil {
					return nil, aerr
				}
			} else if !os.IsNotExist(errFromFS(serr)) {
				return nil, fmt.Errorf("%s: 读取 stages.json 失败: %w", srcCopy.Label(), serr)
			}
			// 推断尚未显式指定阶段的步骤。
			manifestKinds := readManifestKinds(srcCopy.FS)
			for _, pl := range plansByID {
				plan.InferStages(pl, manifestKinds)
			}
		}

		var presetPaths []string
		if srcCopy.Kind == "builtin" {
			presetPaths, err = fs.Glob(srcCopy.FS, "presets/*.toml")
		} else {
			presetPaths, err = fs.Glob(srcCopy.FS, "profiles/*/*.toml")
		}
		if err != nil {
			return nil, fmt.Errorf("扫描预设目录失败（%s）: %w", srcCopy.Label(), err)
		}
		sort.Strings(presetPaths)
		for _, p := range presetPaths {
			pr, err := loadPreset(srcCopy, p)
			if err != nil {
				return nil, err
			}
			if prev, dup := c.Presets[pr.Name]; dup {
				return nil, fmt.Errorf("%s: 重复预设名称 %q（已存在于 %s）", pr.SourcePath, pr.Name, prev.SourcePath)
			}
			c.Presets[pr.Name] = pr
			c.PresetList = append(c.PresetList, pr.Name)
		}
	}
	sort.Strings(c.PresetList)

	catRank := map[string]int{}
	for i, cat := range categoryOrder {
		catRank[cat] = i
	}
	rankCat := func(cat string) int {
		if r, ok := catRank[cat]; ok {
			return r
		}
		return len(categoryOrder)
	}
	sort.SliceStable(c.RuleOrder, func(i, j int) bool {
		ri, rj := c.Rules[c.RuleOrder[i]], c.Rules[c.RuleOrder[j]]
		si, sj := sourceRank(ri), sourceRank(rj)
		if si != sj {
			return si < sj
		}
		if si == 1 {
			if ri.SourceRoot != rj.SourceRoot {
				return ri.SourceRoot < rj.SourceRoot
			}
			if ri.Category != rj.Category {
				ai, aj := rankCat(ri.Category), rankCat(rj.Category)
				if ai != aj {
					return ai < aj
				}
				return ri.Category < rj.Category
			}
			return ri.ID < rj.ID
		}
		ai, aj := rankCat(ri.Category), rankCat(rj.Category)
		if ai != aj {
			return ai < aj
		}
		return ri.ID < rj.ID
	})

	if err := c.validatePresetGraph(); err != nil {
		return nil, err
	}
	return c, nil
}

// sourceRank 返回来源排序权重：公共来源为 0，本地来源为 1。
func sourceRank(r *Rule) int {
	if r.SourceKind == "local" {
		return 1
	}
	return 0
}

// IsPublic 判断规则是否来自公共内嵌目录。
func (r *Rule) IsPublic() bool {
	return r.SourceKind == "" || r.SourceKind == "builtin"
}

// SourceLabel 返回规则来源展示标签。
func (r *Rule) SourceLabel() string {
	if r.SourceKind == "local" && r.SourceRoot != "" {
		return r.SourceRoot
	}
	return "builtin"
}

// validateLocalID 校验本地规则 ID 格式且不得占用 YF 前缀。
func validateLocalID(id string) error {
	m := localRuleIDPattern.FindStringSubmatch(id)
	if m == nil {
		return fmt.Errorf("字段 id 值 %q 格式错误，本地规则前缀应为 2 到 16 个大写字母，格式为 <前缀>-<类别>-三位数字", id)
	}
	if m[1] == "YF" {
		return fmt.Errorf("字段 id 值 %q 占用了公共 YF 前缀", id)
	}
	return nil
}

// errFromFS 将 fs 错误透传给 os.IsNotExist 判断。
func errFromFS(err error) error {
	if err == nil {
		return nil
	}
	return err
}

// readManifestKinds 仅读取批准输入清单的名称与 kind 元数据，不 stat/散列任何输入文件。
func readManifestKinds(fsys fs.FS) map[string]string {
	out := map[string]string{}
	data, err := fs.ReadFile(fsys, "inputs/manifest.json")
	if err != nil {
		return out
	}
	tree, issues, perr := facts.ParseStrictTree(data, 1<<20, 16)
	if perr != nil || len(issues) > 0 {
		return out
	}
	obj, ok := tree.(map[string]any)
	if !ok {
		return out
	}
	arr, ok := obj["inputs"].([]any)
	if !ok {
		return out
	}
	for _, raw := range arr {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		name, _ := item["name"].(string)
		kind, _ := item["kind"].(string)
		if name != "" && kind != "" {
			out[name] = kind
		}
	}
	return out
}
