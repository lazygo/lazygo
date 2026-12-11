package cron

import (
	"sync"
)

// Releaser 释放一次已成功获取的锁，重复调用必须保持幂等。
type Releaser = interface {
	Release() error
}

// Locker 定义任务执行锁，阻止同一资源在多个执行主体之间重叠运行。
// 多实例部署时应通过WithLocker注入共享存储实现。
type Locker interface {
	// TryLock 以非阻塞方式尝试获取资源锁，ttl单位为秒且必须大于0。
	// 获取成功返回Releaser和true；资源已被持有时返回false；参数或存储错误时返回error。
	TryLock(resource string, ttl uint64) (Releaser, bool, error)
}

// WithLocker 注入任务执行锁；传入nil时保留默认的进程内锁。
func WithLocker(l Locker) RunnerOption {
	return func(r *Runner) {
		if l != nil {
			r.locker = l
		}
	}
}

// localLocker 使用进程内信号量实现非阻塞互斥，锁数量随不同资源名称增长。
type localLocker struct {
	locks sync.Map
}

// newLocalLocker 创建默认的进程内锁。
func newLocalLocker() *localLocker {
	return &localLocker{}
}

// TryLock 获取指定资源的进程内锁；ttl仅用于统一分布式接口，本地实现不使用该值。
func (l *localLocker) TryLock(resource string, _ uint64) (Releaser, bool, error) {
	actual, _ := l.locks.LoadOrStore(resource, make(chan struct{}, 1))
	sem := actual.(chan struct{})
	select {
	case sem <- struct{}{}:
		return &localReleaser{sem: sem}, true, nil
	default:
		return nil, false, nil
	}
}

// localReleaser 通过sync.Once保证本地锁只释放一次。
type localReleaser struct {
	once sync.Once
	sem  chan struct{}
}

// Release 释放本地锁，重复调用不会重复消费信号量。
func (r *localReleaser) Release() error {
	r.once.Do(func() {
		<-r.sem
	})
	return nil
}
