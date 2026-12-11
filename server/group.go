package server

import (
	"strings"

	"github.com/lazygo/lazygo/cron"
)

type (
	// Group is a set of sub-routes for a specified route. It can be used for inner
	// routes that share a common middleware or functionality that should be separate
	// from the parent engine instance while still inheriting from it.
	Group struct {
		common
		prefix     string
		middleware []MiddlewareFunc
		server     *Server
	}
)

func newGroup(prefix string, s *Server) *Group {
	g := &Group{prefix: prefix, server: s}
	g.common.add = g.Add
	return g
}

// Use implements `Server#Use()` for sub-routes within the Group.
func (g *Group) Use(middleware ...MiddlewareFunc) {
	g.middleware = append(g.middleware, middleware...)
	// if len(g.middleware) == 0 {
	// 	return
	// }
	// Allow all requests to reach the group as they might get dropped if router
	// doesn't find a match, making none of the group middleware process.
	// g.Any("", NotFoundHandler)
	// g.Any("/*", NotFoundHandler)
}

// Add implements `Server#Add()` for sub-routes within the Group.
func (g *Group) Add(method, path string, handler HandlerFunc, middleware ...MiddlewareFunc) {
	// Combine into a new slice to avoid accidentally passing the same slice for
	// multiple routes, which would lead to later add() calls overwriting the
	// middleware from earlier calls.
	m := make([]MiddlewareFunc, 0, len(g.middleware)+len(middleware))
	m = append(m, g.middleware...)
	m = append(m, middleware...)
	g.server.Add(method, g.concat(g.prefix, path), handler, m...)
}

// Cron 在Group命名空间下注册定时Handler任务，不加入HTTP路由。
// 任务名由Group前缀和name组成，Group中间件会在每次任务尝试时执行，options用于配置Runner执行策略。
func (g *Group) Cron(name, spec string, handler HandlerFunc, options ...cron.JobOption) {
	middleware := make([]MiddlewareFunc, len(g.middleware))
	copy(middleware, g.middleware)
	g.server.addCron(&cronTask{
		name:       strings.Trim(g.concat(g.prefix, name), "/\\"),
		spec:       spec,
		handler:    handler,
		middleware: middleware,
		options:    options,
	})
}

// Group creates a new sub-group with prefix and optional sub-group-level middleware.
func (g *Group) Group(prefix string, middleware ...MiddlewareFunc) *Group {
	m := make([]MiddlewareFunc, 0, len(g.middleware)+len(middleware))
	m = append(m, g.middleware...)
	m = append(m, middleware...)
	return g.server.Group(g.concat(g.prefix, prefix), m...)
}

func (g *Group) concat(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return strings.TrimRight(a, "/\\") + "/" + strings.TrimLeft(b, "/\\")
}
