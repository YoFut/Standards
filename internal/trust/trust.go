// Package trust 管理本地工具与 facts 采集器的显式信任审批（真实路径 + 摘要绑定）。
//
// 文件类型：信任审批存储
//
// 用法：
//
//	trust.ApproveTool(root, "typescript", realPath, "sha256:...", "7.0.2")
//	ok := trust.IsApprovedTool(root, "typescript", realPath, digest)
package trust

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// FileName 表示工作区本地信任审批文件名。
const FileName = ".yofut.trust.json"

// ToolApproval 表示一个已批准的本地工具可执行入口。
type ToolApproval struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Digest  string `json:"digest"`
	Version string `json:"version,omitempty"`
	// 以下为 M7.0 扩展元数据；旧审批文件缺少这些字段时保持可读，且不视为批准新目标/能力。
	Target       string   `json:"target,omitempty"`
	Channel      string   `json:"channel,omitempty"`
	ApprovedAt   string   `json:"approvedAt,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// CollectorApproval 表示一个已批准的 facts 证据采集器/来源标识。
type CollectorApproval struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
	// Path 可选：批准时绑定的采集器文件真实路径，验证时复核实际文件摘要。
	Path string `json:"path,omitempty"`
}

// File 表示信任审批文件结构。
type File struct {
	Schema     int                 `json:"schema"`
	Tools      []ToolApproval      `json:"tools"`
	Collectors []CollectorApproval `json:"collectors"`
}

func empty() *File {
	return &File{Schema: 1, Tools: []ToolApproval{}, Collectors: []CollectorApproval{}}
}

// Load 读取工作区信任文件；不存在时返回空审批集合。
func Load(root string) (*File, error) {
	p := filepath.Join(root, FileName)
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return empty(), nil
		}
		return nil, fmt.Errorf("读取 %s 失败: %w", FileName, err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var f File
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%s JSON 解析失败: %v", FileName, err)
	}
	if err := dec.Decode(new(any)); err == nil {
		return nil, fmt.Errorf("%s 含多余 JSON 内容", FileName)
	}
	if f.Schema != 1 {
		return nil, fmt.Errorf("%s: schema 必须为 1", FileName)
	}
	if f.Tools == nil {
		f.Tools = []ToolApproval{}
	}
	if f.Collectors == nil {
		f.Collectors = []CollectorApproval{}
	}
	for i, t := range f.Tools {
		if strings.TrimSpace(t.Name) == "" || strings.TrimSpace(t.Path) == "" || !validDigest(t.Digest) {
			return nil, fmt.Errorf("%s: tools[%d] 缺少 name/path 或摘要非法", FileName, i)
		}
		if t.ApprovedAt != "" {
			if _, err := time.Parse(time.RFC3339, t.ApprovedAt); err != nil {
				return nil, fmt.Errorf("%s: tools[%d].approvedAt 不是 RFC3339 时间: %v", FileName, i, err)
			}
		}
		for _, capID := range t.Capabilities {
			if strings.TrimSpace(capID) == "" {
				return nil, fmt.Errorf("%s: tools[%d].capabilities 含空项", FileName, i)
			}
		}
	}
	for i, c := range f.Collectors {
		if strings.TrimSpace(c.Name) == "" || !validDigest(c.Digest) {
			return nil, fmt.Errorf("%s: collectors[%d] 缺少 name 或摘要非法", FileName, i)
		}
	}
	return &f, nil
}

func validDigest(s string) bool {
	if !strings.HasPrefix(s, "sha256:") || len(s) != len("sha256:")+64 {
		return false
	}
	for _, r := range strings.TrimPrefix(s, "sha256:") {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	return true
}

// Save 确定性写回信任文件（排序并去重同名同路径条目）。
func Save(root string, f *File) error {
	if f == nil {
		f = empty()
	}
	f.Schema = 1
	if f.Tools == nil {
		f.Tools = []ToolApproval{}
	}
	if f.Collectors == nil {
		f.Collectors = []CollectorApproval{}
	}
	sort.SliceStable(f.Tools, func(i, j int) bool {
		if f.Tools[i].Name != f.Tools[j].Name {
			return f.Tools[i].Name < f.Tools[j].Name
		}
		return f.Tools[i].Path < f.Tools[j].Path
	})
	sort.SliceStable(f.Collectors, func(i, j int) bool { return f.Collectors[i].Name < f.Collectors[j].Name })
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(f); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(root, FileName), buf.Bytes(), 0o644)
}

// ApproveToolRecord 按完整审批记录写入工具；路径规范化，缺失 approvedAt 时补当前 UTC 时间。
//
// 参数：
//   - root：工作区根目录
//   - rec：工具审批记录（Name/Path/Digest 必填；Target/Channel/ApprovedAt/Capabilities 可选）
//
// 返回：路径解析、校验或写入失败时返回错误。
func ApproveToolRecord(root string, rec ToolApproval) error {
	if strings.TrimSpace(rec.Name) == "" || !validDigest(rec.Digest) {
		return fmt.Errorf("工具审批需要 name 与合法摘要")
	}
	real, err := filepath.EvalSymlinks(rec.Path)
	if err != nil {
		return fmt.Errorf("解析工具真实路径失败: %w", err)
	}
	real, err = filepath.Abs(real)
	if err != nil {
		return err
	}
	rec.Path = real
	if rec.ApprovedAt == "" {
		rec.ApprovedAt = time.Now().UTC().Format(time.RFC3339)
	} else if _, err := time.Parse(time.RFC3339, rec.ApprovedAt); err != nil {
		return fmt.Errorf("approvedAt 不是 RFC3339 时间: %v", err)
	}
	for _, capID := range rec.Capabilities {
		if strings.TrimSpace(capID) == "" {
			return fmt.Errorf("capabilities 含空项")
		}
	}
	sort.Strings(rec.Capabilities)
	f, err := Load(root)
	if err != nil {
		return err
	}
	replaced := false
	for i := range f.Tools {
		if f.Tools[i].Name == rec.Name && samePath(f.Tools[i].Path, real) {
			f.Tools[i] = rec
			replaced = true
		}
	}
	if !replaced {
		f.Tools = append(f.Tools, rec)
	}
	return Save(root, f)
}

// ApproveTool 添加或更新工具审批条目；要求路径存在并规范化为真实路径。
//
// 保留旧签名行为；已有条目的扩展元数据在版本更新时清空，避免摘要变化后沿用旧目标/能力声明。
func ApproveTool(root, name, path, digest, version string) error {
	if strings.TrimSpace(name) == "" || !validDigest(digest) {
		return fmt.Errorf("工具审批需要 name 与合法摘要")
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("解析工具真实路径失败: %w", err)
	}
	real, err = filepath.Abs(real)
	if err != nil {
		return err
	}
	f, err := Load(root)
	if err != nil {
		return err
	}
	replaced := false
	for i := range f.Tools {
		if f.Tools[i].Name == name && samePath(f.Tools[i].Path, real) {
			// 摘要/版本变化视为重新审批，清空旧的目标与能力声明。
			f.Tools[i] = ToolApproval{Name: name, Path: real, Digest: digest, Version: version,
				ApprovedAt: time.Now().UTC().Format(time.RFC3339)}
			replaced = true
		}
	}
	if !replaced {
		f.Tools = append(f.Tools, ToolApproval{Name: name, Path: real, Digest: digest, Version: version,
			ApprovedAt: time.Now().UTC().Format(time.RFC3339)})
	}
	return Save(root, f)
}

// FindApprovedTool 返回与名称、真实路径和摘要完全匹配的审批记录。
func FindApprovedTool(root, name, path, digest string) (ToolApproval, bool) {
	f, err := Load(root)
	if err != nil {
		return ToolApproval{}, false
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ToolApproval{}, false
	}
	real, _ = filepath.Abs(real)
	for _, t := range f.Tools {
		if t.Name == name && samePath(t.Path, real) && t.Digest == digest {
			return t, true
		}
	}
	return ToolApproval{}, false
}

// ToolAllowsTarget 判断审批记录是否覆盖目标三元组；未记录 target 时仅允许未指定目标的通用使用。
func ToolAllowsTarget(t ToolApproval, target string) bool {
	if t.Target == "" {
		return target == "" || target == "host"
	}
	return t.Target == target
}

// ToolHasCapability 判断审批记录是否声明所需能力；空能力列表仅兼容旧审批，不扩展新能力。
func ToolHasCapability(t ToolApproval, capability string) bool {
	if capability == "" {
		return true
	}
	for _, c := range t.Capabilities {
		if c == capability {
			return true
		}
	}
	return false
}

// ApproveCollector 添加或更新 facts 采集器审批条目。
func ApproveCollector(root, name, digest string) error {
	if strings.TrimSpace(name) == "" || !validDigest(digest) {
		return fmt.Errorf("采集器审批需要 name 与合法摘要")
	}
	f, err := Load(root)
	if err != nil {
		return err
	}
	replaced := false
	for i := range f.Collectors {
		if f.Collectors[i].Name == name {
			f.Collectors[i].Digest = digest
			replaced = true
		}
	}
	if !replaced {
		f.Collectors = append(f.Collectors, CollectorApproval{Name: name, Digest: digest})
	}
	return Save(root, f)
}

// IsApprovedTool 校验工具真实路径与摘要是否与已批准条目一致。
func IsApprovedTool(root, name, path, digest string) bool {
	f, err := Load(root)
	if err != nil {
		return false
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	real, _ = filepath.Abs(real)
	for _, t := range f.Tools {
		if t.Name == name && samePath(t.Path, real) && t.Digest == digest {
			return true
		}
	}
	return false
}

// IsAnyApprovedToolPath 仅按真实路径判断工具是否有已批准条目（不要求摘要匹配）。
func IsAnyApprovedToolPath(root, name, path string) bool {
	f, err := Load(root)
	if err != nil {
		return false
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	real, _ = filepath.Abs(real)
	for _, t := range f.Tools {
		if t.Name == name && samePath(t.Path, real) {
			return true
		}
	}
	return false
}

// IsApprovedCollector 校验采集器名称与摘要是否已批准。
func IsApprovedCollector(root, name, digest string) bool {
	f, err := Load(root)
	if err != nil {
		return false
	}
	for _, c := range f.Collectors {
		if c.Name == name && c.Digest == digest {
			return true
		}
	}
	return false
}

func samePath(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// IsApprovedToolDigest 校验名称与摘要已批准且其记录的实际工具文件摘要仍匹配。
func IsApprovedToolDigest(root, name, digest string) bool {
	f, err := Load(root)
	if err != nil {
		return false
	}
	for _, t := range f.Tools {
		if t.Name != name || t.Digest != digest {
			continue
		}
		if t.Path == "" {
			return false
		}
		actual, derr := digestFileHex(t.Path)
		if derr != nil {
			return false
		}
		return actual == digest
	}
	return false
}

// IsApprovedCollector 已在下文定义；新增 VerifyCollector 复核可选文件路径。
func VerifyCollector(root, name, digest string) bool {
	f, err := Load(root)
	if err != nil {
		return false
	}
	for _, c := range f.Collectors {
		if c.Name != name || c.Digest != digest {
			continue
		}
		if c.Path != "" {
			actual, derr := digestFileHex(c.Path)
			if derr != nil || actual != digest {
				return false
			}
		}
		return true
	}
	return false
}

func digestFileHex(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}
