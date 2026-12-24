// 本文件实现外部工具的隔离执行：超时、进程树终止、输出上限与退出分类。
package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/YoFut/Standards/internal/config"
)

// externalSpec 描述一次受控外部执行请求。
type externalSpec struct {
	Path        string
	Args        []string
	Dir         string
	Env         []string
	Stdin       string
	Timeout     time.Duration
	OutputLimit int
	Policy      *config.ExecutionConfig
}

// externalResult 保存受控执行输出与分类结果。
type externalResult struct {
	Output         string
	ExitCode       int
	TimedOut       bool
	OutputExceeded bool
	StartErr       error
	Err            error
	Duration       time.Duration
	StartedAt      time.Time
	FinishedAt     time.Time
}

// syncLimitedBuffer 是并发安全且有字节上限的输出缓冲。
type syncLimitedBuffer struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	limit    int
	exceeded bool
	onExceed func()
}

func (b *syncLimitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	if b.exceeded {
		b.mu.Unlock()
		return len(p), nil
	}
	if b.buf.Len()+len(p) > b.limit {
		remain := b.limit - b.buf.Len()
		if remain > 0 {
			_, _ = b.buf.Write(p[:remain])
		}
		b.exceeded = true
		cb := b.onExceed
		b.mu.Unlock()
		if cb != nil {
			cb()
		}
		return len(p), nil
	}
	_, _ = b.buf.Write(p)
	b.mu.Unlock()
	return len(p), nil
}

func (b *syncLimitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *syncLimitedBuffer) Exceeded() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.exceeded
}

// runExternal 在受控条件下运行外部工具并可靠终止整个进程树。
func runExternal(ctx context.Context, spec externalSpec) externalResult {
	res := externalResult{StartedAt: time.Now()}
	defer func() { res.FinishedAt = time.Now() }()
	limit := spec.OutputLimit
	if spec.Policy != nil {
		pol := spec.Policy.WithDefaults()
		if spec.Env == nil {
			spec.Env = envForPolicy(pol)
		}
		if spec.Timeout <= 0 {
			spec.Timeout = time.Duration(pol.TimeoutSeconds) * time.Second
		}
		if pol.MaxOutputBytes > 0 && (limit <= 0 || limit > pol.MaxOutputBytes) {
			limit = pol.MaxOutputBytes
		}
	}
	if limit <= 0 {
		limit = 4 * 1024 * 1024
	}
	if spec.Path == "" {
		res.StartErr = fmt.Errorf("外部工具路径为空")
		return res
	}
	runCtx := ctx
	var cancel context.CancelFunc
	if spec.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, spec.Timeout)
		defer cancel()
	}
	cmd := exec.Command(spec.Path, spec.Args...)
	cmd.Dir = spec.Dir
	cmd.Env = spec.Env
	if spec.Stdin != "" {
		cmd.Stdin = strings.NewReader(spec.Stdin)
	}
	if cmd.Env == nil {
		cmd.Env = sanitizedToolEnv()
	}
	configureProcessTree(cmd)
	var killOnce sync.Once
	killTree := func() {
		killOnce.Do(func() { killProcessTree(cmd) })
	}
	lb := &syncLimitedBuffer{limit: limit}
	lb.onExceed = killTree
	cmd.Stdout = lb
	cmd.Stderr = lb
	start := time.Now()
	if err := cmd.Start(); err != nil {
		res.StartErr = err
		res.Duration = time.Since(start)
		return res
	}
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()
	var waitErr error
	select {
	case waitErr = <-waitCh:
	case <-runCtx.Done():
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			res.TimedOut = true
		} else {
			res.TimedOut = true
		}
		killTree()
		waitErr = <-waitCh
	}
	if lb.Exceeded() {
		res.OutputExceeded = true
		killTree()
	}
	res.Output = lb.String()
	res.Duration = time.Since(start)
	res.Err = waitErr
	if waitErr != nil {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			res.ExitCode = ee.ExitCode()
		} else {
			res.ExitCode = -1
		}
	}
	return res
}

// defaultToolTimeout 返回单次原生工具执行的默认超时。
func defaultToolTimeout() time.Duration { return 120 * time.Second }

// sanitizedToolEnvFor 在离线最小环境基础上补充只读的临时目录变量。
func sanitizedToolEnvFor(extra map[string]string) []string {
	env := sanitizedToolEnv()
	for k, v := range extra {
		env = setEnv(env, k, v)
	}
	return env
}

var _ = os.PathListSeparator
