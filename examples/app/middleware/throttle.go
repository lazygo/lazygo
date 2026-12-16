package middleware

import (
	"time"

	"github.com/lazygo/lazygo/examples/framework"
	cacheModel "github.com/lazygo/lazygo/examples/model/cache"
	"github.com/lazygo/lazygo/examples/utils/errors"
	"github.com/lazygo/lazygo/server"
)

// Throttle 节流阀，保证一个路由内duration时间内最多执行n次
func Throttle(n int64, duration time.Duration) server.MiddlewareFunc {
	return func(next server.HandlerFunc) server.HandlerFunc {
		return framework.BaseHandlerFunc(func(ctx framework.Context) error {
			cacheTicker := cacheModel.NewTickerCache(ctx)
			ok, err := cacheTicker.Can(ctx, ctx.GetRoutePath(), n, duration)
			if err != nil {
				ctx.Logger().ErrorContext(ctx, "ticker cache failed", "err", err)
				return errors.ErrDBError
			}
			if !ok {
				ctx.Logger().InfoContext(ctx, "too many attempts")
				return errors.ErrTooManyAttempts
			}
			ctx.WithValue(cacheModel.ThrottleDuration, duration)
			ctx.WithValue(cacheModel.ThrottleNum, n)
			return next(ctx)
		})
	}

}
