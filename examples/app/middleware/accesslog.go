package middleware

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"sync/atomic"
	"time"

	"github.com/lazygo/lazygo/examples/framework"
	"github.com/lazygo/lazygo/server"
	"github.com/lazygo/pkg/logger"
	"github.com/lazygo/pkg/monitor"
	"github.com/shirou/gopsutil/v4/process"
)

var rnum atomic.Int32

// AccessLog 访问日志记录中间件
func AccessLog(next server.HandlerFunc) server.HandlerFunc {
	return framework.BaseHandlerFunc(func(ctx framework.Context) error {
		uri := ctx.Request().RequestURI

		errno := 0
		code := ctx.ResponseWriter().Status
		st := time.Now()

		if ctx.IsDebug() {
			req := ctx.Request()
			buffer := &bytes.Buffer{}
			reader := io.TeeReader(req.Body, buffer)
			body, err := io.ReadAll(reader)
			if err != nil {
				ctx.Logger().ErrorContext(ctx, "read request body failed", "body", body, "err", err)
			}
			ctx.Logger().DebugContext(ctx, "request body", "body", string(body))

			req.Body = io.NopCloser(buffer)
		}

		rnum.Add(1)
		defer rnum.Add(-1)

		defer func() {
			rec := recover()
			if rec != nil {
				ctx.Logger().ErrorContext(ctx, "panic recovered", "panic", rec)
				ctx.Logger().ErrorContext(ctx, "panic stack", "stack", string(debug.Stack()))
				framework.Server().HTTPErrorHandler(fmt.Errorf("%v", rec), ctx)
				errno = 500
			}

			sysInfo, err := monitor.ReportSysMonitor(ctx)
			if err != nil {
				ctx.Logger().WarnContext(ctx, "report system monitor failed", "err", err)
				sysInfo = &monitor.SysMontor{MemInfo: &process.MemoryInfoStat{}}
			}
			access := ctx.Logger()
			if instance, err := logger.Instance("access"); err == nil {
				access = instance.With("request_id", ctx.RequestID())
			}
			access.InfoContext(ctx, "http access",
				"pid", os.Getpid(),
				"threads", sysInfo.NumThreads,
				"goroutines", sysInfo.NumGoroutine,
				"memory_rss", sysInfo.MemInfo.RSS,
				"memory_percent", sysInfo.MemPercent,
				"cpu_percent", sysInfo.CPUPercent,
				"fds", sysInfo.NumFDs,
				"active_requests", rnum.Load(),
				"duration_ms", float64(time.Since(st).Microseconds())/1000,
				"status", code,
				"errno", errno,
				"ip", ctx.RealIP(),
				"method", ctx.Request().Method,
				"request_uri", uri,
			)
		}()

		respErr := next(ctx)
		if respErr != nil {
			if he, ok := respErr.(*server.HTTPError); ok {
				errno = he.Errno
				code = he.Code
			}
		}

		return respErr
	})
}
