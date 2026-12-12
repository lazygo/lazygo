package router

import (
	"github.com/lazygo/lazygo/examples/app/controller"
	"github.com/lazygo/lazygo/server"
)

// EventRouter 统一注册WebSocket和进程内Call事件路由。
func EventRouter(g *server.Group) {
	g.WebSocket("info", server.Controller(controller.DebugController{}))
	g.Call("info", server.Controller(controller.DebugController{}))
	g.Call("http_start", server.Controller(controller.SystemController{}, "HTTPStart"))
	g.Call("http_stop", server.Controller(controller.SystemController{}, "HTTPStop"))
	g.Call("http_status", server.Controller(controller.SystemController{}, "HTTPStatus"))
}
