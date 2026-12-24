// 本文件验证工具审批扩展元数据、旧格式兼容与目标/能力匹配。
package trust

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestToolApprovalMetadataRoundTripAndLegacy(t *testing.T) {
	dir := t.TempDir()
	tool := filepath.Join(dir, "tool.exe")
	if err := os.WriteFile(tool, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	digest, err := digestFileHex(tool)
	if err != nil {
		t.Fatal(err)
	}
	if err := ApproveToolRecord(dir, ToolApproval{
		Name: "rustc", Path: tool, Digest: digest, Version: "1.90.0",
		Target: "xtensa-esp32s3-none-elf", Channel: "custom-alias",
		ApprovedAt: "2026-12-24T00:00:00Z", Capabilities: []string{"call.resolved", "syntax.ast"},
	}); err != nil {
		t.Fatalf("写入审批失败: %v", err)
	}
	rec, ok := FindApprovedTool(dir, "rustc", tool, digest)
	if !ok || rec.Target != "xtensa-esp32s3-none-elf" || rec.Channel != "custom-alias" || len(rec.Capabilities) != 2 {
		t.Fatalf("审批记录回读异常: %+v ok=%t", rec, ok)
	}
	if !ToolAllowsTarget(rec, "xtensa-esp32s3-none-elf") || ToolAllowsTarget(rec, "x86_64-unknown-linux-gnu") {
		t.Fatalf("目标匹配判断异常")
	}
	if !ToolHasCapability(rec, "call.resolved") || ToolHasCapability(rec, "dataflow.provenance") {
		t.Fatalf("能力匹配判断异常")
	}
	// 旧格式（无扩展字段）必须可读。
	legacy := `{"schema":1,"tools":[{"name":"go","path":"` + escapeJSON(tool) + `","digest":"` + digest + `"}],"collectors":[]}`
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Load(dir)
	if err != nil {
		t.Fatalf("旧审批文件应可读取: %v", err)
	}
	if len(f.Tools) != 1 || f.Tools[0].Target != "" || f.Tools[0].ApprovedAt != "" {
		t.Fatalf("旧审批记录解析异常: %+v", f.Tools)
	}
	if !IsApprovedToolDigest(dir, "go", digest) {
		t.Fatalf("旧审批仍应通过摘要校验")
	}
}

func escapeJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b[1 : len(b)-1])
}
