// Package contract 提供通用冻结契约与黄金向量的只读验证适配器，不包含具体业务协议。
//
// 文件类型：通用契约验证核心
//
// 用法：
//
//	name, version, problems, err := contract.VerifyManifest(root, ".yofut/contracts/wire.toml", 1)
//
// 约束：只读校验，绝不自动更新预期文件；未知字段与越界路径一律拒绝。
package contract

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/YoFut/Standards/internal/catalog"
)

// Manifest 表示契约清单文件结构。
type Manifest struct {
	Schema  int      `toml:"schema"`
	Name    string   `toml:"name"`
	Version int      `toml:"version"`
	Vectors []Vector `toml:"vectors"`
}

// Vector 表示一个冻结向量及其预期摘要。
type Vector struct {
	Name   string `toml:"name"`
	Path   string `toml:"path"`
	SHA256 string `toml:"sha256"`
	Size   int64  `toml:"size"`
}

var hexDigestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// LoadManifest 读取并严格校验契约清单。
func LoadManifest(root, rel string) (*Manifest, error) {
	if err := catalog.ValidateRelativePath(rel); err != nil {
		return nil, fmt.Errorf("契约清单路径无效: %w", err)
	}
	path := filepath.Join(root, filepath.FromSlash(rel))
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("未找到契约清单 %s", rel)
		}
		return nil, fmt.Errorf("读取契约清单 %s 失败: %w", rel, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("契约清单不允许符号链接: %s", rel)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("契约清单路径是目录: %s", rel)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取契约清单 %s 失败: %w", rel, err)
	}
	var m Manifest
	if err := catalog.DecodeTOMLStrict(data, rel, &m); err != nil {
		return nil, err
	}
	if m.Schema != 1 {
		return nil, fmt.Errorf("%s: 字段 schema 值 %d 不受支持，应为 1", rel, m.Schema)
	}
	if strings.TrimSpace(m.Name) == "" {
		return nil, fmt.Errorf("%s: 字段 name 不能为空", rel)
	}
	if m.Version < 1 {
		return nil, fmt.Errorf("%s: 字段 version 必须大于 0", rel)
	}
	if len(m.Vectors) == 0 {
		return nil, fmt.Errorf("%s: 字段 vectors 不能为空", rel)
	}
	seenName := map[string]bool{}
	seenPath := map[string]bool{}
	for i, v := range m.Vectors {
		if strings.TrimSpace(v.Name) == "" {
			return nil, fmt.Errorf("%s: vectors[%d].name 不能为空", rel, i)
		}
		if seenName[v.Name] {
			return nil, fmt.Errorf("%s: vectors 含重复名称 %q", rel, v.Name)
		}
		seenName[v.Name] = true
		if err := catalog.ValidateRelativePath(v.Path); err != nil {
			return nil, fmt.Errorf("%s: vectors[%d].path 无效: %w", rel, i, err)
		}
		if seenPath[v.Path] {
			return nil, fmt.Errorf("%s: vectors 含重复路径 %q", rel, v.Path)
		}
		seenPath[v.Path] = true
		if !hexDigestPattern.MatchString(v.SHA256) {
			return nil, fmt.Errorf("%s: vectors[%d].sha256 必须为 64 位小写十六进制", rel, i)
		}
		if v.Size < 0 {
			return nil, fmt.Errorf("%s: vectors[%d].size 不能为负", rel, i)
		}
	}
	return &m, nil
}

// VerifyManifest 只读校验清单与全部向量文件。
//
// 参数：
//   - root：项目根目录
//   - manifestRel：清单相对路径
//   - expectVersion：期望版本号，0 表示不强制
//
// 返回：契约名、版本、问题列表与配置/读取错误；问题非空表示契约验证失败。
func VerifyManifest(root, manifestRel string, expectVersion int) (string, int, []string, error) {
	m, err := LoadManifest(root, manifestRel)
	if err != nil {
		return "", 0, nil, err
	}
	var problems []string
	if expectVersion > 0 && m.Version != expectVersion {
		problems = append(problems, fmt.Sprintf("契约版本不一致: 清单为 %d，期望 %d", m.Version, expectVersion))
	}
	for _, v := range m.Vectors {
		path := filepath.Join(root, filepath.FromSlash(v.Path))
		info, lerr := os.Lstat(path)
		if lerr != nil {
			if os.IsNotExist(lerr) {
				problems = append(problems, fmt.Sprintf("向量 %q 缺少预期文件 %s", v.Name, v.Path))
				continue
			}
			return m.Name, m.Version, problems, fmt.Errorf("读取向量 %s 失败: %w", v.Path, lerr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			problems = append(problems, fmt.Sprintf("向量 %q 路径为符号链接，拒绝读取: %s", v.Name, v.Path))
			continue
		}
		if info.IsDir() {
			problems = append(problems, fmt.Sprintf("向量 %q 路径是目录: %s", v.Name, v.Path))
			continue
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return m.Name, m.Version, problems, fmt.Errorf("读取向量 %s 失败: %w", v.Path, rerr)
		}
		if v.Size > 0 && int64(len(data)) != v.Size {
			problems = append(problems, fmt.Sprintf("向量 %q 长度不一致: 期望 %d，实际 %d", v.Name, v.Size, len(data)))
		}
		sum := sha256.Sum256(data)
		got := hex.EncodeToString(sum[:])
		if got != v.SHA256 {
			problems = append(problems, fmt.Sprintf("向量 %q 摘要不一致: 期望 %s，实际 %s", v.Name, v.SHA256, got))
		}
	}
	return m.Name, m.Version, problems, nil
}
