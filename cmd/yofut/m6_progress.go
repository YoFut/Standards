// 本文件计算检查任务的进度权重组并包装进度事件，为文本模式提供真实百分比与耗时。
package main

import (
	"fmt"
	"sort"

	"github.com/YoFut/Standards/internal/facts"
	"github.com/YoFut/Standards/internal/progress"
)

const (
	progressTargetPrepWeight = 10
	progressEngineWeight     = 100
)

type progressTargetSchedule struct {
	key          string
	prepBase     int
	prepWeight   int
	targetBase   int
	targetEnd    int
	engineWeight int
	engineBase   map[string]int
}

type progressSchedule struct {
	total   int
	targets map[string]*progressTargetSchedule
}

// buildProgressSchedule 根据执行计划计算目标与引擎的权重区间。
func buildProgressSchedule(plan *m6Plan) *progressSchedule {
	s := &progressSchedule{targets: map[string]*progressTargetSchedule{}}
	if plan == nil {
		return s
	}
	cursor := 0
	for _, tp := range plan.Targets {
		key := tp.Target.Project + "|" + tp.Target.Name
		engines := map[string]bool{}
		for _, sr := range tp.Sel.Rules {
			if sr.Rule.Check == "base.required-checks" {
				continue
			}
			name := sr.Rule.Engine
			if sr.Rule.Evaluator() == facts.EvaluatorName {
				name = "facts.v1"
			}
			if name != "" {
				engines[name] = true
			}
		}
		ordered := make([]string, 0, len(engines))
		hasFacts := false
		for name := range engines {
			if name == "facts.v1" {
				hasFacts = true
				continue
			}
			ordered = append(ordered, name)
		}
		sort.Strings(ordered)
		if hasFacts {
			ordered = append(ordered, "facts.v1")
		}
		entry := &progressTargetSchedule{
			key: key, targetBase: cursor, prepBase: cursor, prepWeight: progressTargetPrepWeight,
			engineWeight: progressEngineWeight, engineBase: map[string]int{},
		}
		cursor += progressTargetPrepWeight
		for _, name := range ordered {
			entry.engineBase[name] = cursor
			cursor += progressEngineWeight
		}
		entry.targetEnd = cursor
		s.targets[key] = entry
	}
	s.total = cursor
	return s
}

// progressTracker 把引擎内部的局部进度换算为全局进度并补齐全局字段。
type progressTracker struct {
	next     progress.Observer
	sched    *progressSchedule
	lastDone int
}

func newProgressTracker(next progress.Observer, sched *progressSchedule) progress.Observer {
	if next == nil || sched == nil {
		return next
	}
	return &progressTracker{next: next, sched: sched}
}

func (p *progressTracker) OnEvent(ev progress.Event) {
	key := ev.Project + "|" + ev.Target
	tp := p.sched.targets[key]
	switch ev.Kind {
	case progress.KindPlan:
		ev.Done, ev.Total = 0, p.sched.total
	case progress.KindTargetStart:
		if tp != nil {
			ev.Done, ev.Total = p.advance(tp.targetBase, p.sched.total)
		}
	case progress.KindEngineStart:
		if tp != nil {
			if base, ok := tp.engineBase[ev.Engine]; ok {
				ev.Done, ev.Total = p.advance(base, p.sched.total)
			} else {
				ev.Total = p.sched.total
			}
		}
	case progress.KindProgress:
		if tp != nil {
			ev.Total = p.sched.total
			ev.Done = p.localDone(tp, ev)
			ev.Done, ev.Total = p.advance(ev.Done, ev.Total)
		}
	case progress.KindEngineEnd:
		if tp != nil {
			if base, ok := tp.engineBase[ev.Engine]; ok {
				ev.Done, ev.Total = p.advance(base+tp.engineWeight, p.sched.total)
			}
		}
	case progress.KindTargetEnd:
		if tp != nil {
			ev.Done, ev.Total = p.advance(tp.targetEnd, p.sched.total)
		}
	default:
		if p.sched.total > 0 {
			ev.Done, ev.Total = p.lastDone, p.sched.total
		}
	}
	p.next.OnEvent(ev)
}

func (p *progressTracker) advance(done, total int) (int, int) {
	if done < p.lastDone {
		done = p.lastDone
	}
	if done > total {
		done = total
	}
	p.lastDone = done
	return done, total
}

func (p *progressTracker) localDone(tp *progressTargetSchedule, ev progress.Event) int {
	ratio := func(base, weight int) int {
		if ev.LocalTotal <= 0 {
			return base
		}
		local := ev.LocalDone
		if local < 0 {
			local = 0
		}
		if local > ev.LocalTotal {
			local = ev.LocalTotal
		}
		return base + local*weight/ev.LocalTotal
	}
	if ev.Phase == "target-prep" {
		return ratio(tp.prepBase, tp.prepWeight)
	}
	if base, ok := tp.engineBase[ev.Engine]; ok {
		return ratio(base, tp.engineWeight)
	}
	return tp.targetBase
}

func (s *progressSchedule) summary() string {
	if s == nil {
		return ""
	}
	return fmt.Sprintf("%d", s.total)
}
