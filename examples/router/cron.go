package router

import (
	"time"

	"github.com/lazygo/lazygo/cron"
	"github.com/lazygo/lazygo/examples/app/controller"
	"github.com/lazygo/lazygo/server"
)

// CronRouter 注册示例定时任务，任务名使用Group命名空间但不加入HTTP路由。
func CronRouter(g *server.Group) {
	g.Cron(
		"test",
		"@every 1m",
		server.Controller(controller.DebugController{}, "CronTest"),
		cron.WithRunOnStart(),
		cron.WithTimeout(10*time.Second),
	)
}
