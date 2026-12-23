// 本文件实现规则最低证据声明（requires/requires_any/fallback/on_missing）的校验与查询。
package catalog

import (
	"fmt"
	"strings"

	"github.com/YoFut/Standards/internal/facts"
	"github.com/YoFut/Standards/internal/factsproto"
)

// validateEvidencePolicy 校验规则能力声明与缺失/降级策略。
func validateEvidencePolicy(r *Rule) error {
	seen := map[string]bool{}
	checkList := func(list []string, field string) error {
		for _, id := range list {
			if strings.TrimSpace(id) != id || id == "" {
				return fmt.Errorf("字段 %s 含空或含首尾空白的标识", field)
			}
			if err := factsproto.ValidateCapabilityID(id); err != nil {
				return fmt.Errorf("字段 %s: %w", field, err)
			}
			if seen[id] {
				return fmt.Errorf("字段 %s 与其它能力声明重复: %q", field, id)
			}
			seen[id] = true
		}
		return nil
	}
	if err := checkList(r.Requires, "requires"); err != nil {
		return err
	}
	if err := checkList(r.RequiresAny, "requires_any"); err != nil {
		return err
	}
	hasPolicy := r.Fallback != (FallbackPolicy{}) || r.OnMissing != (OnMissingPolicy{})
	if hasPolicy && len(r.Requires) == 0 && len(r.RequiresAny) == 0 {
		return fmt.Errorf("声明 fallback/on_missing 时必须同时声明 requires 或 requires_any")
	}
	checkOnMissing := func(field, v string) error {
		if v == "" {
			return nil
		}
		if !allowedOnMissing[v] {
			return fmt.Errorf("字段 %s 值 %q 不是 unknown、candidate、skip、not_applicable、partial、block 之一", field, v)
		}
		return nil
	}
	for _, item := range []struct{ field, v string }{
		{"on_missing.basic", r.OnMissing.Basic},
		{"on_missing.auto", r.OnMissing.Auto},
		{"on_missing.native", r.OnMissing.Native},
		{"on_missing.release", r.OnMissing.Release},
	} {
		if err := checkOnMissing(item.field, item.v); err != nil {
			return err
		}
	}
	checkFallback := func(field, v string) error {
		if v == "" {
			return nil
		}
		if !allowedFallback[v] {
			return fmt.Errorf("字段 %s 值 %q 不是 candidate、unknown、skip、not_applicable 之一", field, v)
		}
		return nil
	}
	for _, item := range []struct{ field, v string }{
		{"fallback.default", r.Fallback.Default},
		{"fallback.basic", r.Fallback.Basic},
		{"fallback.syntax", r.Fallback.Syntax},
		{"fallback.auto", r.Fallback.Auto},
		{"fallback.native", r.Fallback.Native},
		{"fallback.release", r.Fallback.Release},
	} {
		if err := checkFallback(item.field, item.v); err != nil {
			return err
		}
	}
	return nil
}

// HasRequirement 判断规则是否声明了最低证据要求。
func (r *Rule) HasRequirement() bool {
	return r != nil && (len(r.Requires) > 0 || len(r.RequiresAny) > 0)
}

// RequiredCapabilities 返回规则声明的全部能力标识（requires 在前，requires_any 在后）。
func (r *Rule) RequiredCapabilities() []string {
	if r == nil {
		return nil
	}
	out := make([]string, 0, len(r.Requires)+len(r.RequiresAny))
	out = append(out, r.Requires...)
	out = append(out, r.RequiresAny...)
	return out
}

// OnMissingFor 返回指定模式/阶段下能力缺失时的行为。
//
// 参数：
//   - mode：basic、auto 或 native
//   - stage：static、ci 或 release；release 阶段优先使用 on_missing.release
//
// 返回：未声明时 release 默认 block，其余默认 unknown；规范化非法值为 unknown。
func (r *Rule) OnMissingFor(mode, stage string) string {
	if r == nil {
		return "unknown"
	}
	if stage == "release" {
		if r.OnMissing.Release != "" {
			return r.OnMissing.Release
		}
		return "block"
	}
	var v string
	switch mode {
	case "basic":
		v = r.OnMissing.Basic
	case "native":
		v = r.OnMissing.Native
	default:
		v = r.OnMissing.Auto
	}
	if v == "" {
		return "unknown"
	}
	if !allowedOnMissing[v] {
		return "unknown"
	}
	return v
}

// FallbackFor 返回指定模式下低层证据降级行为；未声明返回空串。
func (r *Rule) FallbackFor(mode, stage string) string {
	if r == nil {
		return ""
	}
	pick := func(v string) string { return v }
	if stage == "release" && r.Fallback.Release != "" {
		return pick(r.Fallback.Release)
	}
	switch mode {
	case "basic":
		if r.Fallback.Basic != "" {
			return r.Fallback.Basic
		}
		if r.Fallback.Syntax != "" {
			return r.Fallback.Syntax
		}
	case "native":
		if r.Fallback.Native != "" {
			return r.Fallback.Native
		}
	default:
		if r.Fallback.Auto != "" {
			return r.Fallback.Auto
		}
	}
	if r.Fallback.Default != "" {
		return r.Fallback.Default
	}
	if r.Fallback.Syntax != "" && mode == "basic" {
		return r.Fallback.Syntax
	}
	return ""
}

// EvidenceLevel 返回规则未声明最低证据时的遗留证据级别。
func (r *Rule) EvidenceLevel() string {
	if r == nil {
		return ""
	}
	if r.HasRequirement() {
		return "declared"
	}
	if r.Evaluator() == facts.EvaluatorName {
		return "legacy-evidence"
	}
	return "legacy-syntax"
}