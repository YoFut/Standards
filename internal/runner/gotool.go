// 本文件探测宿主机 Go 工具链并计算可执行文件摘要，不自动下载或安装工具。
package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// GoTool 描述已解析的 Go 工具链。
type GoTool struct {
	Path    string
	Version string
	Digest  string
}

// ProbeGo 解析 go 可执行文件、校验版本输出并计算文件摘要。
//
// 返回：工具缺失、版本输出损坏或读取失败时返回错误。
func ProbeGo() (*GoTool, error) {
	p, err := exec.LookPath("go")
	if err != nil {
		return nil, fmt.Errorf("未找到 go 工具: %w", err)
	}
	cmd := exec.Command(p, "version")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("执行 go version 失败: %w", err)
	}
	version := strings.TrimSpace(string(catalogNormalizeLF(out)))
	if !strings.HasPrefix(version, "go version go") {
		return nil, fmt.Errorf("go 工具输出损坏: %q", truncateText(version, 120))
	}
	digest, err := fileDigest(p)
	if err != nil {
		return nil, fmt.Errorf("读取 go 工具摘要失败: %w", err)
	}
	return &GoTool{Path: p, Version: version, Digest: digest}, nil
}

// fileDigest 计算可执行文件内容的 SHA-256 摘要。
func fileDigest(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// catalogNormalizeLF 将输出换行统一为 LF，避免摘要与文本跨平台差异。
func catalogNormalizeLF(data []byte) []byte {
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return []byte(s)
}

// truncateText 截断过长文本用于错误消息，避免输出原始大段工具内容。
func truncateText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

// setEnv 覆盖环境变量中的指定键，保留其他变量不变。
// Windows 环境变量名大小写不敏感（常见 Path），避免追加出重复变量导致旧 PATH 生效。
func setEnv(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, item := range env {
		name := item
		if i := strings.IndexByte(item, '='); i >= 0 {
			name = item[:i]
		}
		match := strings.HasPrefix(item, prefix)
		if !match && runtime.GOOS == "windows" {
			match = strings.EqualFold(name, key)
		}
		if match {
			continue
		}
		out = append(out, item)
	}
	return append(out, prefix+value)
}
