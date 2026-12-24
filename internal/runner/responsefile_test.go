// 本文件验证内部 GCC 响应文件的引用/转义与控制字符拒绝。
package runner

import (
	"os"
	"strings"
	"testing"
)

func TestBuildResponseFileQuotesAndEscapes(t *testing.T) {
	path, err := buildResponseFile([]string{"-IC:/a b/inc", `-DNAME="x\y"`, "src/main.cpp"})
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, `"-IC:/a b/inc"`+"\n") {
		t.Fatalf("含空格参数应被引用: %q", text)
	}
	if !strings.Contains(text, `"-DNAME=\"x\\y\""`) {
		t.Fatalf("引号与反斜杠应转义: %q", text)
	}
	if _, err := buildResponseFile([]string{"-DX=1\n-I/etc"}); err == nil {
		t.Fatalf("含换行参数应被拒绝")
	}
}
