// 本文件提供引擎内部进度事件辅助，把文件/包/清单级进度送入统一进度观察者。
package runner

import (
	"github.com/YoFut/Standards/internal/progress"
)

// emitProgress 向观察者发送单个进度事件；未配置观察者时为空操作。
func emitProgress(opt Options, ev progress.Event) {
	if opt.Observer == nil {
		return
	}
	if ev.Kind == "" {
		ev.Kind = progress.KindProgress
	}
	if ev.Project == "" {
		ev.Project = opt.Project
	}
	if ev.Target == "" {
		ev.Target = opt.Target
	}
	opt.Observer.OnEvent(ev)
}
