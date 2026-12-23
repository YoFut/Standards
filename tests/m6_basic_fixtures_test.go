// 本文件验证全部公共规则正反夹具在 basic 模式下的内置语法级行为。
package tests

import (
	"testing"

	standards "github.com/YoFut/Standards"
	"github.com/YoFut/Standards/internal/catalog"
)

func allRuleIDs(t *testing.T) []string {
	t.Helper()
	cat, err := catalog.Load(standards.Assets)
	if err != nil {
		t.Fatal(err)
	}
	return cat.RuleOrder
}

// TestAllRuleFixturesBasic 验证 62 条规则夹具在 basic 模式（零外部进程）下正反例可区分。
func TestAllRuleFixturesBasic(t *testing.T) {
	for _, ruleID := range allRuleIDs(t) {
		t.Run(ruleID, func(t *testing.T) {
			for _, kind := range []string{"hit", "pass"} {
				kind := kind
				t.Run(kind, func(t *testing.T) {
					dir := t.TempDir()
					prepareFixtureProject(t, ruleID, kind, dir)
					res := runYofut(t, dir, nil, "check", "--mode", "basic", "--format", "json", "--root", dir)
					rep := decodeReport(t, res.Stdout)
					count := 0
					for _, d := range rep.Diagnostics {
						if d.ID == ruleID {
							count++
						}
					}
					if kind == "hit" && count == 0 {
						t.Fatalf("basic 命中夹具 %s 未产生诊断: exit=%d rep=%s", ruleID, res.Exit, res.Stdout)
					}
					if kind == "pass" && count != 0 {
						t.Fatalf("basic 通过夹具 %s 仍产生 %d 条诊断: %+v", ruleID, count, rep.Diagnostics)
					}
					if kind == "pass" && len(rep.Failures) > 0 {
						t.Fatalf("basic 通过夹具 %s 不应有故障: %+v", ruleID, rep.Failures)
					}
				})
			}
		})
	}
}
