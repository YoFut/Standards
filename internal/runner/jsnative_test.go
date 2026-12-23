// 本文件验证 TypeScript 原生诊断退出码分类。
package runner

import "testing"

func TestTSCExitClassification(t *testing.T) {
	if !tscExitWithDiagnostics(1) || !tscExitWithDiagnostics(2) {
		t.Fatal("退出码 1/2（含 TS7 诊断）应视为存在诊断而非工具崩溃")
	}
	if tscExitWithDiagnostics(3) || tscExitWithDiagnostics(127) {
		t.Fatal("其他异常退出码不应视为正常诊断")
	}
}
