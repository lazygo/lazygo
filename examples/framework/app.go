package framework

import (
	"sync"

	"github.com/lazygo/lazygo/server"
	"github.com/lazygo/pkg/logger"
)

var (
	Version        = "0.0.0"
	BuildID        string
	UniqueID       = "F4E8A8E4-0D95-40C3-A560-41BE3CA7C314"
	AppName        = "Lazygo-Examples"
	APPTitle       = AppName
	AppDescription = AppName
)

var (
	httpServer *server.Server
	serverOnce sync.Once
)

func Server() *server.Server {
	serverOnce.Do(func() {
		httpServer = server.New()

		httpServer.HTTPErrorHandler = BaseHTTPErrorHandler(AppHTTPErrorHandler)
		httpServer.HTTPOKHandler = BaseHTTPOKHandler(func(data any, ctx Context) error {
			return ctx.Succ(data)
		})

		// 未初始化 lazygo logger 时退化为 stderr。
		if log, err := logger.Default(); err == nil {
			httpServer.Logger = log.Logger
		}
	})
	return httpServer
}
