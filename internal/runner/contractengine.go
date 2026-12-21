// 本文件实现 contract 引擎，对本地合成契约规则执行通用黄金向量验证。
package runner

import (
	"context"
	"strings"

	"github.com/YoFut/Standards/internal/config"
	"github.com/YoFut/Standards/internal/contract"
	"github.com/YoFut/Standards/internal/report"
)

// analyzeContract 执行 contract 引擎的本地合成规则。
func analyzeContract(ctx context.Context, root string, opt Options, matched []config.File, rules []planRule) engineResult {
	var res engineResult
	_ = ctx
	_ = opt
	for _, pr := range rules {
		if pr.Rule.Check != "contract.golden" {
			res.Failures = append(res.Failures, report.Failure{Kind: "tool", Rule: pr.Rule.ID, Message: "未登记的 contract 检查器: " + pr.Rule.Check})
			continue
		}
		manifestRel := ""
		version := 0
		if pr.Rule.Params != nil {
			if s, ok := pr.Rule.Params["manifest"].(string); ok {
				manifestRel = s
			}
			switch n := pr.Rule.Params["expect_version"].(type) {
			case int64:
				version = int(n)
			case int:
				version = n
			}
		}
		if manifestRel == "" {
			res.Failures = append(res.Failures, report.Failure{Kind: "config", Rule: pr.Rule.ID, Message: "contract.golden 缺少 manifest 参数"})
			continue
		}
		_, _, problems, err := contract.VerifyManifest(root, manifestRel, version)
		if err != nil {
			res.Failures = append(res.Failures, report.Failure{Kind: "config", Rule: pr.Rule.ID, Message: err.Error()})
			continue
		}
		for range problems {
			res.Diags = append(res.Diags, rawEngineDiag{RuleID: pr.Rule.ID, Path: manifestRel, Line: 1, Column: 1})
		}
		_ = strings.TrimSpace
	}
	return res
}
