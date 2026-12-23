// 本文件校验 facts-v1 生产证据绑定：规则摘要、目标、源码/工具摘要、场景、产物与批准采集器。
package facts

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	// EvidenceDir 是工作区级 facts 证据相对目录。
	EvidenceDir = ".yofut/evidence"
	// ArtifactDir 是允许的证据产物相对目录。
	ArtifactDir = ".yofut/evidence/artifacts"
	maxEvidence = 4 * 1024 * 1024
)

var digestRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// Bindings 表示生产证据必须绑定的当前上下文。
type Bindings struct {
	RuleID            string
	RuleDigest        string
	Project           string
	Target            string
	SourceDigest      string
	PlanDigest        string
	RequiredScenarios []string
	CollectorApproved func(name, digest string) bool
	ToolApproved      func(name, digest string) bool
	RequireStrong     bool
}

// EvidenceResult 表示生产证据校验结果。
type EvidenceResult struct {
	Input       *Input
	InputIssues []string
	Issues      []string
	// Codes 与 Issues 对应的稳定原因码（evidence_missing/evidence_corrupt/collector_unapproved/evidence_expired/evidence_invalid）。
	Codes          []string
	Collector      string
	ArtifactPath   string
	ArtifactDigest string
	Complete       bool
}

// issue 追加带稳定原因码的问题。
func (r *EvidenceResult) issue(code, msg string) {
	r.Issues = append(r.Issues, msg)
	if code != "" {
		r.Codes = append(r.Codes, code)
	}
}

// LoadProductionEvidence 读取并校验工作区生产证据文件；绝不读取 fixtures 目录。
func LoadProductionEvidence(workspaceRoot string, spec *Spec, b Bindings) EvidenceResult {
	res := EvidenceResult{Input: &Input{}}
	fail := func(msg string) EvidenceResult {
		res.issue("evidence_invalid", msg)
		return res
	}
	failCode := func(code, msg string) EvidenceResult {
		res.issue(code, msg)
		return res
	}
	if spec == nil {
		return fail("规则契约缺失")
	}
	rootAbs, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return fail("解析工作区根失败")
	}
	rootReal, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		rootReal = rootAbs
	}
	evDir := filepath.Join(rootAbs, filepath.FromSlash(EvidenceDir))
	for _, rel := range []string{".yofut", EvidenceDir} {
		cur := filepath.Join(rootAbs, filepath.FromSlash(rel))
		if st, lerr := os.Lstat(cur); lerr == nil && st.Mode()&os.ModeSymlink != 0 {
			return fail("证据目录含禁止的符号链接: " + rel)
		}
	}
	evPath := filepath.Join(evDir, spec.RuleID+".json")
	st, err := os.Lstat(evPath)
	if err != nil {
		if os.IsNotExist(err) {
			return failCode("evidence_missing", "未找到生产证据文件 "+EvidenceDir+"/"+spec.RuleID+".json")
		}
		return failCode("evidence_corrupt", "读取生产证据失败: "+err.Error())
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		return failCode("evidence_invalid", "生产证据文件必须为普通文件且不能是链接")
	}
	if st.Size() > maxEvidence {
		return failCode("evidence_invalid", fmt.Sprintf("生产证据文件超过上限 %d 字节", maxEvidence))
	}
	data, err := os.ReadFile(evPath)
	if err != nil {
		return failCode("evidence_corrupt", "读取生产证据失败: "+err.Error())
	}
	rootTree, parseIssues, err := parseStrictJSON(data)
	if len(parseIssues) > 0 {
		res.Codes = append(res.Codes, "evidence_corrupt")
	}
	res.Issues = append(res.Issues, parseIssues...)
	if err != nil {
		res.Codes = append(res.Codes, "evidence_corrupt")
		return res
	}
	obj, ok := rootTree.(map[string]any)
	if !ok {
		return fail("证据顶层必须为对象")
	}
	allowed := map[string]bool{
		"schema": true, "rule": true, "ruleDigest": true, "collector": true, "collectorDigest": true,
		"project": true, "target": true, "sourceDigest": true, "tool": true, "toolDigest": true,
		"scenarios": true, "artifact": true, "facts": true,
	}
	for k := range obj {
		if !allowed[k] {
			res.issue("evidence_invalid", "证据含未知字段: "+k)
		}
	}
	str := func(key string) string {
		v, ok := obj[key].(string)
		if !ok || strings.TrimSpace(v) == "" {
			res.issue("evidence_invalid", "证据字段 "+key+" 缺失或不是非空字符串")
			return ""
		}
		return v
	}
	schema, _ := obj["schema"].(int64)
	if schema != 1 {
		res.issue("evidence_invalid", fmt.Sprintf("证据 schema 必须为 1，实际 %v", obj["schema"]))
	}
	ruleID := str("rule")
	if ruleID != "" && ruleID != spec.RuleID && ruleID != b.RuleID {
		res.issue("evidence_invalid", "证据 rule 与当前规则不一致: "+ruleID)
	}
	ruleDigest := str("ruleDigest")
	if ruleDigest != "" && ruleDigest != b.RuleDigest {
		res.issue("evidence_expired", "规则摘要不一致或已过期（需要重新采集证据）")
	}
	collector := str("collector")
	collectorDigest := str("collectorDigest")
	res.Collector = collector
	if collectorDigest != "" && !digestRe.MatchString(collectorDigest) {
		res.issue("evidence_invalid", "采集器摘要格式非法")
	}
	if collector != "" && collectorDigest != "" {
		if b.CollectorApproved == nil || !b.CollectorApproved(collector, collectorDigest) {
			res.issue("collector_unapproved", fmt.Sprintf("采集器 %s 未批准或摘要不匹配", collector))
		}
	}
	project := str("project")
	target := str("target")
	if project != "" && b.Project != "" && project != b.Project {
		res.issue("evidence_invalid", fmt.Sprintf("证据 project=%q 与当前目标 %q 不一致", project, b.Project))
	}
	if target != "" && b.Target != "" && target != b.Target {
		res.issue("evidence_invalid", fmt.Sprintf("证据 target=%q 与当前目标 %q 不一致", target, b.Target))
	}
	srcDigest := str("sourceDigest")
	if srcDigest != "" {
		if !digestRe.MatchString(srcDigest) {
			res.issue("evidence_invalid", "源码摘要格式非法")
		} else if b.SourceDigest != "" && srcDigest != b.SourceDigest {
			res.issue("evidence_expired", "源码摘要与当前目标源码不一致（源码已变化）")
		}
	}
	tool := str("tool")
	_ = tool
	toolDigest := str("toolDigest")
	if toolDigest != "" && !digestRe.MatchString(toolDigest) {
		res.issue("evidence_invalid", "工具摘要格式非法")
	}
	// 场景覆盖。
	rawScenarios, ok := obj["scenarios"].([]any)
	if !ok {
		res.issue("evidence_invalid", "证据 scenarios 缺失或不是数组")
	} else {
		covered := map[string]bool{}
		for _, item := range rawScenarios {
			s, ok := item.(string)
			if !ok || strings.TrimSpace(s) == "" {
				res.issue("evidence_invalid", "证据 scenarios 含非字符串或空值")
				continue
			}
			covered[s] = true
		}
		required := spec.Cases
		if len(b.RequiredScenarios) > 0 {
			required = b.RequiredScenarios
		}
		for _, c := range required {
			if !covered[c] {
				res.issue("evidence_missing", "证据未覆盖场景 "+c)
			}
		}
	}
	// 产物绑定。
	art, ok := obj["artifact"].(map[string]any)
	if !ok {
		res.issue("evidence_invalid", "证据 artifact 缺失或不是对象")
	} else {
		for k := range art {
			if k != "path" && k != "digest" {
				res.issue("evidence_invalid", "证据 artifact 含未知字段: "+k)
			}
		}
		artPath, _ := art["path"].(string)
		artDigest, _ := art["digest"].(string)
		if artPath == "" || artDigest == "" {
			res.issue("evidence_invalid", "证据 artifact.path 与 artifact.digest 不能为空")
		} else if err := validateArtifact(rootReal, artPath, artDigest); err != "" {
			res.issue("evidence_invalid", err)
		} else {
			res.ArtifactPath = artPath
			res.ArtifactDigest = artDigest
		}
	}
	// facts 记录。
	factsTree, hasFacts := obj["facts"]
	if !hasFacts {
		res.issue("evidence_invalid", "证据缺少 facts")
	} else {
		factsBytes, merr := json.Marshal(factsTree)
		if merr != nil {
			res.issue("evidence_invalid", "facts 序列化失败")
		} else {
			in, inIssues := ParseInput(factsBytes)
			res.Input = in
			res.InputIssues = inIssues
			if len(inIssues) > 0 {
				res.Codes = append(res.Codes, "evidence_corrupt")
			}
			res.Issues = append(res.Issues, inIssues...)
		}
	}
	res.Complete = len(res.Issues) == 0
	return res
}

// validateArtifact 校验证据产物路径位于授权证据目录内且摘要匹配。
func validateArtifact(rootReal, relPath, wantDigest string) string {
	rel := strings.TrimSpace(relPath)
	if rel == "" || strings.Contains(rel, "\\") || strings.HasPrefix(rel, "/") || strings.Contains(rel, ":") {
		return "证据产物路径非法（必须为 / 分隔的相对路径）"
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "证据产物路径含非法段: " + rel
		}
	}
	if strings.Contains(rel, "fixtures") {
		return "证据产物不得引用夹具目录: " + rel
	}
	if !strings.HasPrefix(rel, ArtifactDir+"/") {
		return "证据产物必须位于 " + ArtifactDir + "/ 下: " + rel
	}
	if !digestRe.MatchString(wantDigest) {
		return "证据产物摘要格式非法"
	}
	abs := filepath.Join(rootReal, filepath.FromSlash(rel))
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "证据产物不存在或不可读: " + rel
	}
	if !withinReal(rootReal, real) {
		return "证据产物链接越出工作区: " + rel
	}
	st, err := os.Stat(real)
	if err != nil || !st.Mode().IsRegular() {
		return "证据产物不是普通文件: " + rel
	}
	if st.Size() > maxEvidence {
		return "证据产物超过大小上限"
	}
	data, err := os.ReadFile(real)
	if err != nil {
		return "读取证据产物失败: " + rel
	}
	sum := sha256.Sum256(data)
	got := "sha256:" + hex.EncodeToString(sum[:])
	if got != wantDigest {
		return "证据产物摘要不一致: " + rel
	}
	return ""
}

func withinReal(root, target string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// SourceDigest 计算目标匹配源码集合的确定性摘要（相对路径 + 文件内容）。
func SourceDigest(root string, files []string) (string, error) {
	relPaths := append([]string{}, files...)
	sort.Strings(relPaths)
	h := sha256.New()
	for _, rel := range relPaths {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		data, err := os.ReadFile(abs)
		if err != nil {
			return "", fmt.Errorf("读取源码 %s 失败: %w", rel, err)
		}
		h.Write([]byte(filepath.ToSlash(rel)))
		h.Write([]byte{0})
		var buf bytes.Buffer
		buf.WriteString(fmt.Sprintf("%d:", len(data)))
		h.Write(buf.Bytes())
		h.Write(data)
		h.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}
