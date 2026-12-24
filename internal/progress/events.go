// Package progress 定义执行过程中的结构化事件与观察者接口，不包含终端控制字符。
//
// 文件类型：进度事件模型
//
// 用法：
//
//	var obs progress.Observer = ...
//	obs.OnEvent(progress.Event{Kind: progress.KindTargetStart, Target: "api"})
package progress

import "time"

// Kind 表示事件类型。
type Kind string

const (
	KindPlan        Kind = "plan"
	KindLock        Kind = "lock"
	KindTargetStart Kind = "target-start"
	KindTargetEnd   Kind = "target-end"
	KindEngineStart Kind = "engine-start"
	KindEngineEnd   Kind = "engine-end"
	KindProgress    Kind = "progress"
	KindDiagnostic  Kind = "diagnostic"
	KindFailure     Kind = "failure"
	KindCapability  Kind = "capability"
	KindNotice      Kind = "notice"
	KindSummary     Kind = "summary"
)

// Event 表示执行过程中的单个结构化事件。
type Event struct {
	Kind        Kind
	Project     string
	Target      string
	KindName    string // 目标类型（go-module/react/cargo 等）
	Engine      string
	Capability  string
	RuleID      string
	Severity    string
	Path        string
	Line        int
	Column      int
	Symbol      string
	ReasonCode  string
	Message     string
	State       string
	Detail      string
	Tool        string
	Optional    bool
	Files       int
	Rules       int
	Diagnostics int
	Failures    int
	Errors      int
	Warns       int
	Forbids     int
	Duration    time.Duration
	// Phase 表示当前进度阶段：prepare/target-prep/engine 等。
	Phase string
	// Done/Total 表示全局已完成/总工作单元（由上层进度调度计算）。
	Done  int
	Total int
	// LocalDone/LocalTotal/Unit 表示当前阶段内部的完成数与单位（如文件、包、清单）。
	LocalDone  int
	LocalTotal int
	Unit       string
}

// Observer 接收执行事件；实现方不得修改事件语义或阻塞执行。
type Observer interface {
	OnEvent(Event)
}

// Func 将函数适配为 Observer，便于测试与按需过滤。
type Func func(Event)

// OnEvent 调用底层函数。
func (f Func) OnEvent(ev Event) {
	if f != nil {
		f(ev)
	}
}
