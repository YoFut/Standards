// 本文件探测外部工具链版本与可执行文件摘要，不自动下载或安装任何工具。
package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// ToolInfo 描述一个已探测的外部工具。
type ToolInfo struct {
	Name    string
	Path    string
	Version string
	Digest  string
}

// ProbeTools 按固定顺序探测所需工具并返回版本与摘要。
//
// 参数：
//   - need：工具名集合，支持 go、gcc、rustc、cargo、clippy
//
// 返回：工具信息列表；任一必需工具缺失或版本输出损坏时返回错误。
func ProbeTools(need map[string]bool) ([]ToolInfo, error) {
	order := []string{"go", "gcc", "rustc", "cargo", "clippy"}
	var out []ToolInfo
	for _, name := range order {
		if !need[name] {
			continue
		}
		var info ToolInfo
		var err error
		if name == "go" {
			var gt *GoTool
			gt, err = ProbeGo()
			if err == nil {
				info = ToolInfo{Name: "go", Path: gt.Path, Version: gt.Version, Digest: gt.Digest}
			}
		} else {
			info, err = probeExternalTool(name)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, info)
	}
	return out, nil
}

// probeExternalTool 探测 gcc、rustc、cargo 或 cargo-clippy。
func probeExternalTool(name string) (ToolInfo, error) {
	bin := name
	prefix := name + " "
	switch name {
	case "gcc":
		bin = "gcc"
		prefix = "gcc"
	case "rustc":
		bin = "rustc"
	case "cargo":
		bin = "cargo"
	case "clippy":
		bin = "cargo-clippy"
		prefix = "clippy "
	default:
		return ToolInfo{}, fmt.Errorf("未登记的探测工具 %q", name)
	}
	p, err := exec.LookPath(bin)
	if err != nil {
		return ToolInfo{}, fmt.Errorf("未找到 %s 工具: %w", name, err)
	}
	cmd := exec.Command(p, "--version")
	out, err := cmd.Output()
	if err != nil {
		return ToolInfo{}, fmt.Errorf("执行 %s --version 失败: %w", name, err)
	}
	text := strings.TrimSpace(string(catalogNormalizeLF(out)))
	if idx := strings.IndexByte(text, '\n'); idx >= 0 {
		text = strings.TrimSpace(text[:idx])
	}
	if text == "" || !strings.HasPrefix(strings.ToLower(text), strings.ToLower(prefix)) {
		return ToolInfo{}, fmt.Errorf("%s 工具输出损坏: %q", name, truncateText(text, 120))
	}
	digest, err := fileDigest(p)
	if err != nil {
		return ToolInfo{}, fmt.Errorf("读取 %s 工具摘要失败: %w", name, err)
	}
	return ToolInfo{Name: name, Path: p, Version: text, Digest: digest}, nil
}

// fileDigestSHA 计算内容摘要（保留供未来扩展使用的稳定入口）。
func fileDigestSHA(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// 保留 os 导入在 Windows 环境用于未来路径探测扩展。
var _ = os.Executable
