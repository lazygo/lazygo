package cron

import (
	"context"
	"errors"
	"sync"
	"time"
)

// TriggerLimiter 控制同一任务在一个周期内是否允许触发。
// 多实例部署时，实现必须通过共享存储保证不同进程使用相同的周期去重结果。
type TriggerLimiter interface {
	// Allow 在任务当前周期首次触发时返回true，后续重复触发返回false。
	// period必须至少为1秒；Context取消或底层存储失败时返回错误。
	Allow(ctx context.Context, jobName string, period time.Duration) (bool, error)
}

// WithLimiter 注入触发限流器；传入nil时保留默认单机限流器。
// 未注入共享实现时，限流仅在当前进程内生效。
func WithLimiter(limiter TriggerLimiter) RunnerOption {
	return func(r *Runner) {
		if limiter != nil {
			r.limiter = limiter
		}
	}
}

// localLimiter 使用进程内Map记录每个任务最近放行的周期编号。
type localLimiter struct {
	mu      sync.Mutex
	windows map[string]int64
}

// newLocalLimiter 创建默认的单机固定周期限流器。
func newLocalLimiter() *localLimiter {
	return &localLimiter{windows: make(map[string]int64)}
}

// Allow 按本机Unix时间除以周期秒数计算窗口，同一任务在同一窗口内仅放行一次。
func (l *localLimiter) Allow(ctx context.Context, name string, period time.Duration) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	seconds := int64(period.Seconds())
	if seconds <= 0 {
		return false, errors.New("cron limiter period must be at least one second")
	}
	window := time.Now().Unix() / seconds
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.windows[name] == window {
		return false, nil
	}
	l.windows[name] = window
	return true, nil
}
