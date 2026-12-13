package main

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"github.com/lazygo/lazygo/examples/app/controller"
	"github.com/lazygo/lazygo/examples/config"
	"github.com/lazygo/lazygo/examples/framework"
	"github.com/lazygo/lazygo/examples/router"
	"github.com/lazygo/lazygo/server"
	"github.com/lazygo/pkg/ebridge"
	"github.com/lazygo/pkg/goutils"
)

// 本示例把 lazygo HTTP 服务编译为 C 动态库（c-shared），供 C/脚本等宿主加载调用。
// debug: go build -buildmode=c-shared -o "libhostbridge.dylib" .
// macos: CGO_ENABLED=1 CC=clang GOOS=darwin GOARCH=arm64 go build -buildmode=c-shared -buildvcs=false -ldflags "-w -s" -trimpath -o libhostbridge.dylib .
// windows: CGO_ENABLED=1 CC=x86_64-w64-mingw32-clang GOOS=windows GOARCH=amd64 go build -buildmode=c-shared -buildvcs=false -ldflags "-w -s -extldflags '-static'" -trimpath -o hostbridge.dll .
// linux: CGO_ENABLED=1 GOOS=linux GOARCH=amd64 go build -buildmode=c-shared -buildvcs=false -ldflags "-w -s" -trimpath -o libhostbridge.so .

/*
#include <stdlib.h>
#include <stdint.h>
#include <wchar.h>
#if defined(UNICODE) && UNICODE
    #define TCHAR wchar_t
#else
    #define TCHAR char
#endif
*/
import "C"

func init() {
	runtime.GOMAXPROCS(runtime.NumCPU())
	log.SetFlags(log.Llongfile | log.LstdFlags)
}

func main() {}

const (
	ErrorRID = 0x1
	InitRID  = 0x2
)

var cBridge ebridge.Bridge

//export Init
func Init(listenAddr *C.TCHAR, listenPort C.int, dataPath *C.TCHAR, cfg *C.TCHAR, mode C.uint, handle C.uintptr_t) C.int {
	cfgStr := ebridge.TCharGoString(unsafe.Pointer(cfg))
	if goutils.IsValidPath(cfgStr) {
		if err := config.Init(cfgStr); err != nil {
			ebridge.CallHandle(uint(mode), uintptr(handle), ErrorRID, "error", []byte(err.Error()))
			return -1
		}
	} else {
		if err := config.InitConfig([]byte(cfgStr)); err != nil {
			ebridge.CallHandle(uint(mode), uintptr(handle), ErrorRID, "error", []byte(err.Error()))
			return -1
		}
	}
	serverAddr := fmt.Sprintf("%s:%d", cmp.Or(ebridge.TCharGoString(unsafe.Pointer(listenAddr)), "127.0.0.1"), cmp.Or(int(listenPort), 8080))
	dataDir := cmp.Or(ebridge.TCharGoString(unsafe.Pointer(dataPath)), filepath.Join(os.TempDir(), "lazygo-dylib-data"))

	cb := func(rid uint64, uri string, body []byte) {
		ebridge.CallHandle(uint(mode), uintptr(handle), rid, uri, body)
	}

	err := initServer(serverAddr, dataDir, cb)
	if err != nil {
		ebridge.CallHandle(uint(mode), uintptr(handle), ErrorRID, "error", []byte(err.Error()))
		return -1
	}

	fmt.Println("initServer ok")

	ebridge.CallHandle(uint(mode), uintptr(handle), InitRID, "initialized", []byte("ok"))
	return 0
}

//export AsyncSend
func AsyncSend(rid C.uint64_t, uri *C.TCHAR, header *C.TCHAR, body *C.TCHAR) C.int {
	// Copy C pointers to Go memory *before* starting goroutine:
	// after return the caller (host) may reuse/free the buffers, so using them in goroutine causes sigpanic.
	goRID := uint64(rid)
	goURI := ebridge.TCharGoString(unsafe.Pointer(uri))
	reqBody := []byte(ebridge.TCharGoString(unsafe.Pointer(body)))
	headerBytes := []byte(ebridge.TCharGoString(unsafe.Pointer(header)))
	var headers http.Header
	if len(headerBytes) > 0 {
		hrader, err := url.ParseQuery(string(headerBytes))
		if err != nil {
			log.Printf("[msg: parse header error] [err: %v]", err)
		}
		headers = http.Header(hrader)
	}
	go func() {
		// 宿主 -> 库方向：把宿主产生的事件/请求推入库内事件系统（等待同 rid 的回送，
		// 若无人接收则超时丢弃）。如需响应，宿主侧应使用 Request。
		_, _ = ebridge.Request(cBridge, goRID, goURI, headers, reqBody)
	}()
	return 0
}

//export Request
func Request(rid C.uint64_t, uri *C.TCHAR, header *C.TCHAR, body *C.TCHAR, resp *C.TCHAR, szResp C.uint) C.int {
	headerBytes := []byte(ebridge.TCharGoString(unsafe.Pointer(header)))
	var headers http.Header
	if len(headerBytes) > 0 {
		hrader, err := url.ParseQuery(string(headerBytes))
		if err != nil {
			return -1
		}
		headers = http.Header(hrader)
	}
	reqBody := []byte(ebridge.TCharGoString(unsafe.Pointer(body)))
	respBody, err := ebridge.Request(cBridge, uint64(rid), ebridge.TCharGoString(unsafe.Pointer(uri)), headers, reqBody)
	if err != nil {
		cErr := ebridge.GoStringTChar(err.Error())
		defer ebridge.Free(cErr)
		ebridge.CopyString(unsafe.Pointer(resp), cErr, uint(szResp))
		return -2
	}
	if len(respBody) == 0 {
		cErr := ebridge.GoStringTChar("request fail")
		defer ebridge.Free(cErr)
		ebridge.CopyString(unsafe.Pointer(resp), cErr, uint(szResp))
		return -3
	}

	cBody := ebridge.GoStringTChar(string(respBody))
	defer ebridge.Free(cBody)
	ebridge.CopyString(unsafe.Pointer(resp), cBody, uint(szResp))
	return 0
}

//export EventLoop
func EventLoop(uri *C.TCHAR, szURI C.uint, resp *C.TCHAR, szResp C.uint) C.uint64_t {
	select {
	default:
		return 0
	case e := <-ebridge.EventQueue():
		if e == nil {
			return 0
		}
		cURI := ebridge.GoStringTChar(e.URI)
		defer ebridge.Free(cURI)
		cBody := ebridge.GoStringTChar(string(e.Body))
		defer ebridge.Free(cBody)
		ebridge.CopyString(unsafe.Pointer(uri), cURI, uint(szURI))
		ebridge.CopyString(unsafe.Pointer(resp), cBody, uint(szResp))
		return C.uint64_t(e.RID)
	}
}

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
	cBridge = server.CallWrapper(ctx, func(e *server.EventData) {
		cb(e.RID, e.URI, e.Body)
	})
	event := s.Event(server.MethodCall, controller.CallSubject)
	go func() {
		if serveErr := event.Serve(ctx, 0, cBridge); serveErr != nil {
			log.Printf("[msg: event serve stopped] [err: %v]", serveErr)
		}
	}()

	_ = dataDir // 示例暂无持久化需求，保留参数以与通用 Init 签名一致
	return nil
}
