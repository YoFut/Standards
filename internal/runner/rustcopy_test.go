// 本文件验证 Rust 隔离副本保留 .cargo/config.toml 引用的项目内相对 vendor 目录。
package runner

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCopyRustProjectPreservesRelativeVendor(t *testing.T) {
	root := t.TempDir()
	rustDir := filepath.Join(root, "rust")
	touchFile(t, filepath.Join(rustDir, "Cargo.toml"), "[package]\nname = \"demo\"\n")
	touchFile(t, filepath.Join(rustDir, ".cargo", "config.toml"), "[source.locked-vendor]\ndirectory = \"../.tools/rust_vendor\"\n")
	touchFile(t, filepath.Join(root, ".tools", "rust_vendor", "dep-1.0", "Cargo.toml"), "[package]\nname=\"dep\"\n")
	touchFile(t, filepath.Join(rustDir, "target", "should-skip.txt"), "x")

	workDir, cleanup, err := copyRustProject(root, rustDir)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if _, err := os.Stat(filepath.Join(workDir, "Cargo.toml")); err != nil {
		t.Fatalf("隔离副本缺少 Cargo.toml: %v", err)
	}
	if _, err := os.Stat(filepath.Join(workDir, "target", "should-skip.txt")); err == nil {
		t.Fatalf("应排除构建缓存目录")
	}
	vendor := filepath.Join(workDir, "..", ".tools", "rust_vendor", "dep-1.0", "Cargo.toml")
	if _, err := os.Stat(vendor); err != nil {
		t.Fatalf("相对 vendor 目录未按相同布局复制: %v", err)
	}
	base := filepath.Dir(workDir)
	cleanup()
	if _, err := os.Stat(base); err == nil {
		t.Fatalf("cleanup 应清理隔离根目录")
	}
}

func TestWithinRootAbsHandlesMissingNestedPathUnderAlias(t *testing.T) {
	base := t.TempDir()
	realRoot := filepath.Join(base, "real")
	if err := os.MkdirAll(realRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(realRoot, alias); err != nil {
		t.Skipf("当前环境无法创建目录链接，跳过别名路径验证: %v", err)
	}
	target := filepath.Join(alias, "newdir", "deep", "Cargo.toml")
	if _, ok := evalPathWithExistingAncestor(target); !ok {
		t.Fatal("不存在的多层目标应沿最近存在祖先解析")
	}
	if !withinRootAbs(alias, target) {
		t.Fatalf("别名根下的未创建多层路径应判定为根内: %s", target)
	}
	if withinRootAbs(alias, filepath.Join(base, "outside", "Cargo.toml")) {
		t.Fatal("根外未创建路径不应判定为根内")
	}
}
