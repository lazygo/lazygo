package model

import (
	"context"
	"fmt"
	"time"

	"github.com/lazygo/lazygo/examples/framework"
	"github.com/lazygo/lazygo/examples/model"
)

const (
	ThrottleDuration = "X-Throttle-Duration"
	ThrottleNum      = "X-Throttle-Num"
)

type TickerCache struct {
	model.RedisModel
	ttl    int64
	format string
}

// NewTickerCache 创建基于Redis的固定窗口限流器，不同scene使用相互独立的计数窗口。
func NewTickerCache(ctx framework.Context) *TickerCache {
	mdl := &TickerCache{
		ttl:    1800,
		format: "system:ticker:%s:%d",
	}
	mdl.SetClient("lazygo-cache")
	return mdl
}

// Can 按本机Unix时间除以duration秒数确定窗口，放行该窗口内scene对应的前n次调用。
// duration必须至少为1秒；超过次数返回false，Redis操作失败时返回错误。
func (mdl *TickerCache) Can(ctx context.Context, scene string, n int64, duration time.Duration) (bool, error) {
	seconds := int64(duration.Seconds())
	if seconds <= 0 {
		return false, fmt.Errorf("ticker duration must be at least one second")
	}
	window := time.Now().Unix() / seconds
	key := fmt.Sprintf(mdl.format, scene, window)
	reply := mdl.Incr(ctx, key)
	if reply.Err() != nil {
		return false, reply.Err()
	}
	mdl.Expire(ctx, key, duration)

	val := reply.Val()
	if val > n {
		return false, nil
	}

	return true, nil
}

// Allow 实现worker触发限流语义，同一任务名称在同一period周期内仅放行一次。
func (mdl *TickerCache) Allow(ctx context.Context, name string, period time.Duration) (bool, error) {
	return mdl.Can(ctx, "worker:job:"+name, 1, period)
}
