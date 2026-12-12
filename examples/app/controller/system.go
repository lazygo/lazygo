package controller

import (
	"context"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/lazygo/lazygo/examples/config"
	"github.com/lazygo/lazygo/examples/framework"
	"github.com/lazygo/lazygo/server"
)

// CallSubject 是动态库示例中宿主调用事件的统一主题。
const CallSubject = "lazygo-dylib-example"

var ridCounter atomic.Uint64

// SystemController 提供服务生命周期控制和动态库示例业务方法。
type SystemController struct {
	Ctx framework.Context
}

// HTTPStart 使用配置中的监听地址独立启动HTTP服务，不影响Cron。
func (ctl *SystemController) HTTPStart() (any, error) {
	if err := framework.Server().StartHTTP(context.Background(), config.ServerConfig.Addr); err != nil {
		return nil, err
	}
	return ctl.HTTPStatus()
}

// HTTPStop 独立停止HTTP服务并等待退出，不影响Cron。
func (ctl *SystemController) HTTPStop() (any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := framework.Server().StopHTTP(ctx); err != nil {
		return nil, err
	}
	return ctl.HTTPStatus()
}

// HTTPStatus 返回HTTP服务当前的running状态和监听地址。
func (ctl *SystemController) HTTPStatus() (any, error) {
	running := framework.Server().HTTPRunning()
	return map[string]any{
		"running": running,
		"status":  statusText(running),
		"addr":    config.ServerConfig.Addr,
	}, nil
}

// Echo 演示HTTP请求经事件桥发送到宿主，再按RID接收宿主响应。
func (ctl *SystemController) Echo() (any, error) {
	rid := ridCounter.Add(1)
	data := &server.EventData{
		RID:    rid,
		URI:    "echo",
		Header: http.Header{},
		Body:   []byte("ping"),
	}
	ctx, cancel := context.WithTimeout(ctl.Ctx, time.Minute)
	defer cancel()
	wait, err := ctl.Ctx.Event(server.MethodCall, CallSubject).Request(ctx, 0, data)
	if err != nil {
		return nil, err
	}
	response, err := wait()
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"rid":  rid,
		"body": string(response.Body),
	}, nil
}

// statusText 将HTTP运行状态转换为宿主友好的文本。
func statusText(running bool) string {
	if running {
		return "running"
	}
	return "stopped"
}
