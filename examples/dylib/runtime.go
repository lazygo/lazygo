package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/lazygo/lazygo/examples/app/controller"
	"github.com/lazygo/lazygo/examples/config"
	"github.com/lazygo/lazygo/examples/framework"
	"github.com/lazygo/lazygo/examples/router"
	"github.com/lazygo/lazygo/server"
)

var callBridge server.CallBridge
var eventQueue = make(chan *server.EventData, 2<<10)

// initServer 组装业务Server、Cron和宿主事件桥，业务注册与exe统一使用router.Attach。
func initServer(listenAddr, dataDir string, cb func(rid uint64, uri string, respBody []byte)) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic[initServer]: %v", r)
			log.Printf("[msg: panic] [err: %v]", err)
		}
	}()

	s := framework.Server()
	router.Attach(s).EnableCronJobs(server.WithCronOutput(os.Stdout))
	config.ServerConfig.Addr = listenAddr
	ctx := context.Background()
	if err := s.StartCron(ctx); err != nil {
		return fmt.Errorf("start cron: %w", err)
	}

	// HTTP -> 宿主方向：REST/WS 处理器经 Event.Request 把请求投递给宿主（callHandle 按投递模式分发），
	// 宿主处理完用同一 rid 经 AsyncSend 回送，由这里的 waiter 配对返回给 HTTP 客户端
	callBridge = server.CallWrapper(ctx, func(e *server.EventData) {
		cb(e.RID, e.URI, e.Body)
	})
	event := s.Event(server.MethodCall, controller.CallSubject)
	go func() {
		if serveErr := event.Serve(ctx, 0, callBridge); serveErr != nil {
			log.Printf("[msg: event serve stopped] [err: %v]", serveErr)
		}
	}()

	_ = dataDir // 示例暂无持久化需求，保留参数以与通用 Init 签名一致
	return nil
}

// request 宿主 -> 库方向：把宿主的事件/请求注入库内事件系统，并按 rid 等待响应。
// C-API Request（同步）与 AsyncSend（异步 goroutine）共用此实现。
func request(rid uint64, uri string, headers http.Header, body []byte) ([]byte, error) {
	if callBridge == nil {
		return nil, errors.New("host call bridge is not initialized")
	}
	req := &server.EventData{
		RID:    rid,
		URI:    uri,
		Header: headers,
		Body:   body,
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	wait, cancel := callBridge.Waiter(ctx, strconv.FormatUint(rid, 10))
	err := callBridge.SendRequest(ctx, req)
	if err != nil {
		cancel()
		return nil, err
	}
	response, err := wait()
	if err != nil {
		return nil, err
	}
	return response.Body, nil
}
