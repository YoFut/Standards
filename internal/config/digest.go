// 本文件实现跨平台稳定摘要：排序相对路径、统一 LF 换行、不含时间戳与绝对路径。
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
)

// NormalizeLF 将文本换行统一为 LF。
func NormalizeLF(data []byte) []byte {
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return []byte(s)
}

// HashEntries 对排序后的相对路径与规范化内容计算 SHA-256 摘要。
//
// 参数：
//   - entries：相对路径到原始内容的映射
//
// 返回：形如 sha256:<hex> 的摘要字符串。
func HashEntries(entries map[string][]byte) string {
	paths := make([]string, 0, len(entries))
	for p := range entries {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		data := NormalizeLF(entries[p])
		h.Write([]byte(p))
		h.Write([]byte{0})
		h.Write([]byte(strconv.Itoa(len(data))))
		h.Write([]byte{0})
		h.Write(data)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// DigestFS 计算资源文件系统下若干前缀目录的稳定摘要，缺失的前缀目录跳过。
//
// 参数：
//   - fsys：资源文件系统
//   - roots：相对根目录前缀，如 rules、presets
//
// 返回：摘要字符串；读取或遍历失败时返回错误。
func DigestFS(fsys fs.FS, roots ...string) (string, error) {
	entries := map[string][]byte{}
	for _, root := range roots {
		if _, err := fs.Stat(fsys, root); err != nil {
			if isNotExist(err) {
				continue
			}
			return "", fmt.Errorf("读取摘要目录 %s 失败: %w", root, err)
		}
		err := fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			data, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}
			entries[p] = data
			return nil
		})
		if err != nil {
			return "", fmt.Errorf("计算摘要目录 %s 失败: %w", root, err)
		}
	}
	return HashEntries(entries), nil
}

// DigestFile 计算单个逻辑文件的稳定摘要。
func DigestFile(relPath string, data []byte) string {
	return HashEntries(map[string][]byte{relPath: data})
}

// isNotExist 判断错误是否为文件不存在。
func isNotExist(err error) bool {
	return errors.Is(err, fs.ErrNotExist)
}
