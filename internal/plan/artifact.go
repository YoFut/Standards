// 本文件实现构建产物操作：digest、layout、image、link，仅使用独立批准的输入清单。
package plan

import (
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/YoFut/Standards/internal/facts"
)

func opArtifact(step Step, files []string, ctx Context) stepResult {
	var res stepResult
	args := step.Args
	inputNames := argStrings(args, "inputs")
	metrics := argMap(args, "metrics")
	keyField := argStr(args, "key")
	if keyField == "" {
		keyField = "case"
	}
	deny := argStrings(args, "deny")
	approved := ctx.approvedInputs()
	if approved == nil {
		for _, c := range step.Cases {
			res.fail("input_missing", c, "批准输入清单不可用")
		}
		return res
	}
	var inputs []ApprovedInput
	for _, name := range inputNames {
		ai, code, msg := approved.Lookup(name)
		if code != "" {
			if len(step.Cases) == 0 {
				res.Issues = append(res.Issues, Issue{Code: code, Message: msg})
			}
			for _, c := range step.Cases {
				res.Issues = append(res.Issues, Issue{Code: code, Case: c, Message: msg})
			}
			return res
		}
		inputs = append(inputs, ai)
	}
	_ = files
	// 依据输出字段而非 metrics 全量生成，确保字段集合与断言一致。
	for _, caseName := range step.Cases {
		fields := map[string]any{}
		fieldOrder := append([]string{}, step.Outputs[caseName]...)
		ok := true
		firstErr := Issue{}
		for _, field := range fieldOrder {
			metric, exists := metrics[field]
			if !exists {
				if strings.HasPrefix(field, "flag:") {
					metric = field
				} else {
					ok = false
					firstErr = Issue{Code: "metric_missing", Case: caseName, Message: "metrics 缺少字段 " + field}
					break
				}
			}
			metricName, _ := metric.(string)
			val, code, msg := evalArtifactMetric(step.Op, metricName, caseName, inputs, deny)
			if code != "" {
				ok = false
				firstErr = Issue{Code: code, Case: caseName, Message: msg}
				break
			}
			fields[field] = normalizeFactValue(val)
		}
		if !ok {
			res.Issues = append(res.Issues, firstErr)
			continue
		}
		res.Records = append(res.Records, recordAt(caseName, fields, inputs[0].Path, 0, 0))
	}
	return res
}

func normalizeFactValue(v any) any {
	switch x := v.(type) {
	case bool, int64, string:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case []any, map[string]any:
		b, err := json.Marshal(x)
		if err != nil {
			return ""
		}
		return string(b)
	default:
		return fmt.Sprintf("%v", x)
	}
}

func evalArtifactMetric(op, metric, caseName string, inputs []ApprovedInput, deny []string) (any, string, string) {
	switch op {
	case "artifact.digest":
		return evalDigestMetric(metric, caseName, inputs)
	case "artifact.layout":
		return evalLayoutMetric(metric, inputs)
	case "artifact.image":
		return evalImageMetric(metric, caseName, inputs)
	case "artifact.link":
		return evalLinkMetric(metric, inputs, deny)
	}
	return nil, "metric_unsupported", "不支持的产物操作: " + op
}

func findInputByKind(inputs []ApprovedInput, kinds ...string) (ApprovedInput, bool) {
	for _, ai := range inputs {
		for _, k := range kinds {
			if ai.Kind == k {
				return ai, true
			}
		}
	}
	return ApprovedInput{}, false
}

func readJSONInput(ai ApprovedInput) (any, []string, error) {
	data, err := os.ReadFile(ai.Abs)
	if err != nil {
		return nil, nil, err
	}
	return facts.ParseStrictTree(data, 4*1024*1024, 32)
}

func evalDigestMetric(metric, caseName string, inputs []ApprovedInput) (any, string, string) {
	var jsonInputs []ApprovedInput
	for _, ai := range inputs {
		if strings.HasSuffix(strings.ToLower(ai.Path), ".json") || ai.Kind == "json" || ai.Kind == "digest-manifest" {
			jsonInputs = append(jsonInputs, ai)
		}
	}
	for _, ai := range jsonInputs {
		tree, issues, err := readJSONInput(ai)
		if err != nil || len(issues) > 0 {
			return nil, "input_corrupt", "批准输入 JSON 损坏: " + ai.Name
		}
		obj, ok := tree.(map[string]any)
		if !ok {
			continue
		}
		caseObj := obj
		if casesMap, ok := obj["cases"].(map[string]any); ok {
			c, ok := casesMap[caseName].(map[string]any)
			if !ok {
				return nil, "input_invalid", "输入缺少场景 " + caseName
			}
			caseObj = c
		}
		switch metric {
		case "file.digest":
			if s, ok := caseObj["observed"].(string); ok && s != "" {
				return s, "", ""
			}
			if s, ok := caseObj["fileDigest"].(string); ok && s != "" {
				return s, "", ""
			}
			if filesMap, ok := caseObj["files"].(map[string]any); ok {
				return digestMap(filesMap), "", ""
			}
		case "manifest.digest":
			if s, ok := caseObj["approved"].(string); ok && s != "" {
				return s, "", ""
			}
			if s, ok := caseObj["manifestDigest"].(string); ok && s != "" {
				return s, "", ""
			}
			if s, ok := obj["manifestDigest"].(string); ok && s != "" {
				return s, "", ""
			}
		case "manifest.count":
			if n, ok := caseObj["entries"].(int64); ok {
				return n, "", ""
			}
			if n, ok := caseObj["count"].(int64); ok {
				return n, "", ""
			}
			if filesMap, ok := caseObj["files"].(map[string]any); ok {
				return int64(len(filesMap)), "", ""
			}
			if s, ok := caseObj["observed"].(string); ok && s != "" {
				return int64(1), "", ""
			}
		}
	}
	// 回退：非 JSON 输入摘要作为 file.digest。
	if metric == "file.digest" {
		for _, ai := range inputs {
			if ai.Kind == "files" || ai.Kind == "text" || ai.Kind == "elf" {
				return ai.Digest, "", ""
			}
		}
	}
	return nil, "metric_missing", "无法计算指标 " + metric
}

func digestMap(m map[string]any) string {
	entries := map[string][]byte{}
	for k, v := range m {
		switch x := v.(type) {
		case string:
			entries[k] = []byte(x)
		case int64, bool:
			entries[k] = []byte(fmt.Sprintf("%v", x))
		default:
			b, _ := json.Marshal(x)
			entries[k] = b
		}
	}
	// 规范化排序摘要
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	sortStrings(keys)
	h := sha256.New()
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write([]byte{0})
		h.Write(entries[k])
		h.Write([]byte{0})
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func evalLayoutMetric(metric string, inputs []ApprovedInput) (any, string, string) {
	parts := strings.SplitN(metric, ".", 2)
	if len(parts) != 2 {
		return nil, "metric_missing", "布局指标格式无效: " + metric
	}
	prefix, leaf := parts[0], parts[1]
	for _, ai := range inputs {
		tree, issues, err := readJSONInput(ai)
		if err != nil || len(issues) > 0 {
			return nil, "input_corrupt", "布局输入 JSON 损坏: " + ai.Name
		}
		obj, ok := tree.(map[string]any)
		if !ok {
			continue
		}
		if sub, ok := obj[prefix].(map[string]any); ok {
			if v, exists := sub[leaf]; exists {
				return normalizeFactValue(v), "", ""
			}
		}
		// 也支持扁平键 c_size / rust_offsets
		if v, exists := obj[prefix+"_"+leaf]; exists {
			return normalizeFactValue(v), "", ""
		}
		if strings.HasPrefix(prefix, "c") && strings.HasSuffix(prefix, "rust") {
			// 无
		}
	}
	return nil, "metric_missing", "布局输入缺少指标 " + metric
}

type imageInputs struct {
	elf      *ApprovedInput
	csv      *ApprovedInput
	manifest map[string]any
}

func resolveImageInputs(inputs []ApprovedInput) (imageInputs, string, string) {
	var out imageInputs
	for i := range inputs {
		ai := &inputs[i]
		lower := strings.ToLower(ai.Path)
		switch {
		case ai.Kind == "elf" || strings.HasSuffix(lower, ".elf") || strings.HasSuffix(lower, ".bin") || ai.Kind == "binary":
			out.elf = ai
		case ai.Kind == "csv" || strings.HasSuffix(lower, ".csv"):
			out.csv = ai
		case ai.Kind == "manifest" || strings.HasSuffix(lower, ".json"):
			tree, issues, err := readJSONInput(*ai)
			if err != nil || len(issues) > 0 {
				return out, "input_corrupt", "清单 JSON 损坏: " + ai.Name
			}
			obj, ok := tree.(map[string]any)
			if !ok {
				return out, "input_invalid", "清单必须为 JSON 对象"
			}
			out.manifest = obj
		}
	}
	return out, "", ""
}

func evalImageMetric(metric, caseName string, inputs []ApprovedInput) (any, string, string) {
	ii, code, msg := resolveImageInputs(inputs)
	if code != "" {
		return nil, code, msg
	}
	switch {
	case metric == "file.digest":
		if ii.elf == nil {
			return nil, "input_missing", "缺少 ELF 输入"
		}
		return ii.elf.Digest, "", ""
	case metric == "manifest.digest":
		if ii.manifest == nil {
			return nil, "input_missing", "缺少镜像清单输入"
		}
		if s, ok := ii.manifest["digest"].(string); ok && s != "" {
			return s, "", ""
		}
		for _, ai := range inputs {
			if ai.Kind == "manifest" {
				return ai.Digest, "", ""
			}
		}
		return nil, "metric_missing", "镜像清单缺少 digest"
	case strings.HasPrefix(metric, "flag:"):
		if ii.elf == nil {
			return nil, "input_missing", "缺少 ELF 输入"
		}
		flag := strings.TrimPrefix(metric, "flag:")
		ef, err := elf.Open(ii.elf.Abs)
		if err != nil {
			return nil, "input_corrupt", "ELF 无法解析: " + err.Error()
		}
		defer ef.Close()
		if elfHasFlag(ef, flag) {
			return int64(1), "", ""
		}
		return int64(0), "", ""
	case metric == "partition.limit-end" || metric == "partition.start-base" || metric == "partition.overlaps":
		if ii.csv == nil {
			return nil, "input_missing", "缺少分区表 CSV 输入"
		}
		parts, code, msg := parsePartitionCSV(ii.csv.Abs)
		if code != "" {
			return nil, code, msg
		}
		switch metric {
		case "partition.limit-end":
			if !parts.hasLimit {
				return nil, "metric_missing", "分区表缺少 limit 定义"
			}
			return parts.limit - parts.maxEnd, "", ""
		case "partition.start-base":
			if !parts.hasBase {
				return nil, "metric_missing", "分区表缺少 base 定义"
			}
			return parts.minStart - parts.base, "", ""
		default:
			return int64(parts.overlaps), "", ""
		}
	}
	return nil, "metric_missing", "不支持的镜像指标: " + metric
}

func elfHasFlag(ef *elf.File, flag string) bool {
	syms, _ := ef.Symbols()
	dyn, _ := ef.DynamicSymbols()
	want := func(name string) bool {
		return name == flag || name == "flag_"+flag || name == "yofut_flag_"+flag || strings.EqualFold(name, flag)
	}
	for _, s := range append(syms, dyn...) {
		if want(s.Name) {
			return true
		}
	}
	// 扫描 .rodata/.data 中是否存在标记字符串
	marker := "yofut:flag:" + flag
	for _, sec := range ef.Sections {
		if sec.Name == ".rodata" || sec.Name == ".data" {
			data, err := sec.Data()
			if err == nil && strings.Contains(string(data), marker) {
				return true
			}
		}
	}
	return false
}

type partitionInfo struct {
	hasLimit, hasBase bool
	base, limit       int64
	minStart, maxEnd  int64
	overlaps          int
}

var hexOrDecRe = regexp.MustCompile(`(?:0x[0-9a-fA-F]+|[0-9]+)`)

func parsePartitionCSV(abs string) (partitionInfo, string, string) {
	var p partitionInfo
	data, err := os.ReadFile(abs)
	if err != nil {
		return p, "input_corrupt", "读取分区表失败: " + err.Error()
	}
	text := string(data)
	if strings.TrimSpace(text) == "" {
		return p, "input_corrupt", "分区表为空"
	}
	// 解析注释中的 base/limit
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";") {
			low := strings.ToLower(t)
			if idx := strings.Index(low, "limit="); idx >= 0 {
				if v, ok := parseHexAt(low[idx+len("limit="):]); ok {
					p.limit, p.hasLimit = v, true
				}
			}
			if idx := strings.Index(low, "base="); idx >= 0 {
				if v, ok := parseHexAt(low[idx+len("base="):]); ok {
					p.base, p.hasBase = v, true
				}
			}
		}
	}
	type interval struct{ start, end int64 }
	var ivs []interval
	headerParsed := false
	offsetCol, sizeCol := -1, -1
	p.minStart = -1
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";") {
			continue
		}
		cols := strings.Split(t, ",")
		for i := range cols {
			cols[i] = strings.TrimSpace(cols[i])
		}
		if !headerParsed {
			headerParsed = true
			lower := strings.ToLower(t)
			if strings.Contains(lower, "offset") && (strings.Contains(lower, "size") || strings.Contains(lower, "length")) {
				for i, c := range cols {
					switch strings.ToLower(c) {
					case "offset", "start", "addr":
						offsetCol = i
					case "size", "length":
						sizeCol = i
					}
				}
				continue
			}
		}
		// 字段为数值的解析；支持常见 PlatformIO 列：Name,Type,SubType,Offset,Size
		offIdx, sizeIdx := offsetCol, sizeCol
		if offIdx < 0 || sizeIdx < 0 || offIdx >= len(cols) || sizeIdx >= len(cols) {
			// 自动检测两个十六进制/数值列
			offIdx, sizeIdx = detectOffsetSize(cols)
		}
		if offIdx < 0 || sizeIdx < 0 {
			continue
		}
		off, ok1 := parseHexAt(cols[offIdx])
		size, ok2 := parseHexAt(cols[sizeIdx])
		if !ok1 || !ok2 {
			continue
		}
		name := strings.ToLower(cols[0])
		if name == "limit" {
			p.limit, p.hasLimit = off, true
			continue
		}
		if name == "base" {
			p.base, p.hasBase = off, true
			continue
		}
		if size == 0 {
			continue
		}
		ivs = append(ivs, interval{off, off + size})
	}
	if len(ivs) == 0 {
		return p, "input_corrupt", "分区表无可解析区间"
	}
	p.minStart = ivs[0].start
	p.maxEnd = ivs[0].end
	for _, iv := range ivs {
		if iv.start < p.minStart {
			p.minStart = iv.start
		}
		if iv.end > p.maxEnd {
			p.maxEnd = iv.end
		}
	}
	for i := 0; i < len(ivs); i++ {
		for j := i + 1; j < len(ivs); j++ {
			if ivs[i].start < ivs[j].end && ivs[j].start < ivs[i].end {
				p.overlaps++
			}
		}
	}
	return p, "", ""
}

func detectOffsetSize(cols []string) (int, int) {
	var idx []int
	for i, c := range cols {
		c = strings.TrimSpace(c)
		if _, ok := parseHexAt(c); ok {
			idx = append(idx, i)
		}
	}
	if len(idx) >= 2 {
		return idx[0], idx[1]
	}
	return -1, -1
}

func parseHexAt(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, ",")
	m := hexOrDecRe.FindString(s)
	if m == "" {
		return 0, false
	}
	if strings.HasPrefix(strings.ToLower(m), "0x") {
		v, err := strconv.ParseInt(m[2:], 16, 64)
		return v, err == nil
	}
	v, err := strconv.ParseInt(m, 10, 64)
	return v, err == nil
}

func evalLinkMetric(metric string, inputs []ApprovedInput, deny []string) (any, string, string) {
	var elfIn, mapIn *ApprovedInput
	var manifest map[string]any
	for i := range inputs {
		ai := &inputs[i]
		lower := strings.ToLower(ai.Path)
		switch {
		case ai.Kind == "elf" || strings.HasSuffix(lower, ".elf") || ai.Kind == "binary":
			elfIn = ai
		case ai.Kind == "map" || strings.HasSuffix(lower, ".map"):
			mapIn = ai
		case ai.Kind == "manifest" || strings.HasSuffix(lower, ".json"):
			tree, issues, err := readJSONInput(*ai)
			if err != nil || len(issues) > 0 {
				return nil, "input_corrupt", "链接清单 JSON 损坏: " + ai.Name
			}
			if obj, ok := tree.(map[string]any); ok {
				manifest = obj
			}
		}
	}
	switch metric {
	case "libraries.added", "libraries.denied":
		if elfIn == nil {
			return nil, "input_missing", "缺少 ELF 输入"
		}
		ef, err := elf.Open(elfIn.Abs)
		if err != nil {
			return nil, "input_corrupt", "ELF 无法解析: " + err.Error()
		}
		defer ef.Close()
		libs, lerr := ef.ImportedLibraries()
		if lerr != nil {
			// 静态链接可无动态库，但需 manifest 基线互证
			libs = nil
		}
		approved := map[string]bool{}
		if manifest != nil {
			if raw, ok := manifest["libraries"].([]any); ok {
				for _, it := range raw {
					if s, ok := it.(string); ok {
						approved[s] = true
					}
				}
			}
		}
		if metric == "libraries.added" {
			if manifest == nil {
				return nil, "input_missing", "缺少批准链接清单"
			}
			count := 0
			for _, l := range libs {
				if !approved[l] {
					count++
				}
			}
			// 清单中记录的新增库也计入
			if lst, ok := manifest["activeLibraries"]; ok {
				if arr, ok := lst.([]any); ok {
					for _, it := range arr {
						if s, ok := it.(string); ok && !approved[s] {
							count++
						}
					}
				}
			}
			return int64(count), "", ""
		}
		count := 0
		for _, l := range libs {
			for _, d := range deny {
				if strings.Contains(strings.ToLower(l), strings.ToLower(d)) {
					count++
					break
				}
			}
		}
		return int64(count), "", ""
	case "symbols.denied":
		if elfIn == nil {
			return nil, "input_missing", "缺少 ELF 输入"
		}
		ef, err := elf.Open(elfIn.Abs)
		if err != nil {
			return nil, "input_corrupt", "ELF 无法解析: " + err.Error()
		}
		defer ef.Close()
		syms, _ := ef.Symbols()
		dyn, _ := ef.DynamicSymbols()
		count := 0
		for _, s := range append(syms, dyn...) {
			for _, d := range deny {
				if strings.Contains(strings.ToLower(s.Name), strings.ToLower(d)) {
					count++
					break
				}
			}
		}
		return int64(count), "", ""
	case "section.budget-size":
		if elfIn == nil || manifest == nil {
			return nil, "input_missing", "缺少 ELF 或批准链接清单"
		}
		budgets, ok := manifest["sectionBudgets"].(map[string]any)
		if !ok || len(budgets) == 0 {
			return nil, "metric_missing", "批准链接清单缺少 sectionBudgets"
		}
		ef, err := elf.Open(elfIn.Abs)
		if err != nil {
			return nil, "input_corrupt", "ELF 无法解析: " + err.Error()
		}
		defer ef.Close()
		secSizes := map[string]int64{}
		for _, s := range ef.Sections {
			secSizes[s.Name] = int64(s.Size)
		}
		var minDiff int64
		have := false
		for name, raw := range budgets {
			budget, ok := raw.(int64)
			if !ok {
				return nil, "input_invalid", "sectionBudgets 必须为整数"
			}
			size, exists := secSizes[name]
			if !exists {
				return nil, "metric_missing", "ELF 缺少预算段 " + name
			}
			diff := budget - size
			if !have || diff < minDiff {
				minDiff = diff
				have = true
			}
		}
		return minDiff, "", ""
	case "map.parsed", "map.unmapped":
		if mapIn == nil {
			return nil, "input_missing", "缺少链接 map 输入"
		}
		data, err := os.ReadFile(mapIn.Abs)
		if err != nil {
			return nil, "input_corrupt", "读取 map 失败"
		}
		text := string(data)
		if strings.ContainsRune(text, 0) || len(strings.TrimSpace(text)) == 0 {
			return nil, "input_corrupt", "map 内容损坏"
		}
		parsed := strings.Contains(text, "Linker script and memory map") || strings.Contains(text, "Memory Configuration") || regexp.MustCompile(`(?m)^\s*\.text\s+0x[0-9a-fA-F]+`).MatchString(text)
		if metric == "map.parsed" {
			if parsed {
				return int64(1), "", ""
			}
			return int64(0), "", ""
		}
		if !parsed {
			return nil, "input_corrupt", "map 无法解析"
		}
		unmapped := 0
		re := regexp.MustCompile(`(?m)^\s+0x0+\s+.*`)
		for _, m := range re.FindAllString(text, -1) {
			if strings.TrimSpace(m) != "" && !strings.Contains(m, "0x0 ") {
				unmapped++
			}
		}
		return int64(unmapped), "", ""
	}
	return nil, "metric_missing", "不支持的链接指标: " + metric
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
