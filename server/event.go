package server

import (
	"bufio"
	"bytes"
	stdContext "context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/lazygo/pkg/waiter"
)

var (
	ErrEventCIDNotExists = errors.New("cid not exists")  // ErrEventCIDNotExists 表示目标连接未注册或已经结束服务。
	ErrEventRIDRequired  = errors.New("rid is required") // ErrEventRIDRequired 表示请求响应配对缺少非零RID。
	ErrEventURIRequired  = errors.New("uri is required") // ErrEventURIRequired 表示事件请求缺少用于路由匹配的URI。
)

// eventManager 按“传输方法+频道主题”保存Event，确保同一频道的连接和waiter共享。
type eventManager struct {
	event  sync.Map
	server *Server
}

// Get 获取指定方法下的频道，首次访问时创建连接表和响应waiter。
func (em *eventManager) Get(method, subject string) *Event {
	e, _ := em.event.LoadOrStore(fmt.Sprintf("%s:%s", method, subject), &Event{
		server:  em.server,
		method:  method,
		subject: subject,
		src:     make(map[uint64]SendReceiveCloser),
		waiter:  waiter.NewWaiter[*EventData](),
	})
	return e.(*Event)
}

// SendReceiveCloser 抽象WebSocket、CallBridge等事件传输通道。
// 实现负责具体的消息编码、传输和关闭，Event只处理连接管理、路由与响应配对。
type SendReceiveCloser interface {
	// Send 发送一个完整事件，用于响应回送、主动推送或宿主回调。
	Send(data *EventData) error
	// Receive 阻塞接收事件，并响应ctx取消。
	Receive(ctx stdContext.Context) (*EventData, error)
	// Close 关闭传输通道并释放底层资源。
	Close() error
}

// Event 表示一个传输方法和主题对应的事件频道。
// 它维护该频道的连接，并通过RID将入站响应配给正在等待的调用方。
type Event struct {
	mu      sync.RWMutex
	server  *Server
	method  string
	subject string
	src     map[uint64]SendReceiveCloser
	waiter  *waiter.Waiter[*EventData]
}

// Serve 将传输通道以cid注册到频道，并阻塞接收消息，直到连接失败或ctx取消。
// 同一频道内cid必须唯一；退出时移除连接并关闭通道。
func (e *Event) Serve(ctx stdContext.Context, cid uint64, src SendReceiveCloser) error {
	e.mu.Lock()
	if _, ok := e.src[cid]; ok {
		e.mu.Unlock()
		return errors.New("cid already exists")
	}
	e.src[cid] = src
	e.mu.Unlock()

	e.serve(ctx, src)

	e.mu.Lock()
	delete(e.src, cid)
	e.mu.Unlock()

	err := src.Close()
	if err != nil {
		return err
	}

	return nil
}

// Broadcast 向频道内当前所有连接发送事件，多个发送错误通过errors.Join合并返回。
// 调用期间新增或退出的连接不参与本次已确定的发送列表。
func (e *Event) Broadcast(ctx stdContext.Context, data *EventData) error {
	var list []SendReceiveCloser
	e.mu.RLock()
	for _, src := range e.src {
		list = append(list, src)
	}
	e.mu.RUnlock()

	var errs error
	for _, src := range list {
		err := src.Send(data)
		if err != nil {
			errs = errors.Join(errs, err)
		}
	}
	return errs
}

// Request 向指定连接发送带非零RID的请求，并返回响应等待函数。
// 调用方可使用ctx控制等待时限；发送失败时会注销waiter，避免残留等待项。
func (e *Event) Request(ctx stdContext.Context, cid uint64, data *EventData) (func() (*EventData, error), error) {
	e.mu.RLock()
	src, ok := e.src[cid]
	e.mu.RUnlock()
	if !ok {
		return nil, ErrEventCIDNotExists
	}
	if data.RID == 0 {
		return nil, ErrEventRIDRequired
	}
	wait, cancel := e.waiter.Get(ctx, strconv.FormatUint(data.RID, 10))
	err := src.Send(data)
	if err != nil {
		cancel()
		return nil, err
	}
	return wait, nil
}

// serve 持续接收事件，每条消息交给独立goroutine处理，避免业务执行阻塞接收循环。
func (e *Event) serve(ctx stdContext.Context, src SendReceiveCloser) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			req, err := src.Receive(ctx)
			if err != nil {
				return err
			}
			if req == nil {
				continue
			}
			go e.handle(ctx, src, req)
		}
	}
}

// handle 优先尝试将带RID的消息配给已有waiter；没有等待项时作为新请求进入统一路由。
// 已完成配对的消息会回送一个空事件作为确认，业务响应收集后作为单条完整事件发送。
func (e *Event) handle(ctx stdContext.Context, src SendReceiveCloser, req *EventData) error {
	if req.RID > 0 {
		ctxT, cancel := stdContext.WithTimeout(ctx, time.Second)
		defer cancel()
		ok, err := e.waiter.Put(ctxT, strconv.FormatUint(req.RID, 10), req)
		if err != nil || ok {
			// 返回空响应，避免客户端长时间等待
			_ = src.Send(&EventData{
				RID:    req.RID,
				URI:    req.URI,
				Header: http.Header{},
				Body:   nil,
			})
			if err != nil {
				return err
			}
			return nil
		}
	}
	// 使用 buffer 收集完整响应，避免 ServeHTTP 多次 Write 被拆成多条 WebSocket 消息
	buf := &bytes.Buffer{}
	w := &eventResponseWriter{ctx: ctx, Writer: buf, header: http.Header{}}
	r, err := newEventRequest(ctx, e.method, req)
	if err != nil {
		c := e.server.AcquireContext()
		c.SetRequest(&http.Request{})
		c.SetResponseWriter(NewResponseWriter(w))
		c.Error(err)
		e.server.ReleaseContext(c)

		e.server.Logger.Printf("[msg: new websocket request error] [err: %v]", err)
		if buf.Len() > 0 {
			_ = src.Send(&EventData{
				RID:    req.RID,
				URI:    req.URI,
				Header: w.Header(),
				Body:   buf.Bytes(),
			})
		}
		return err
	}

	e.server.ServeHTTP(w, r)
	// 整份响应作为一条 WebSocket 消息发送，保证不被截断
	if buf.Len() > 0 {
		_ = src.Send(&EventData{
			RID:    req.RID,
			URI:    req.URI,
			Header: w.Header(),
			Body:   buf.Bytes(),
		})
	}
	return nil
}

// eventResponseWriter 将一次内部请求的响应头和完整Body缓存为单个事件。
type eventResponseWriter struct {
	ctx stdContext.Context
	io.Writer
	header http.Header
}

// Header 返回随事件一起发送的响应头。
func (w *eventResponseWriter) Header() http.Header {
	return w.header
}

// WriteHeader 满足http.ResponseWriter接口；事件Body已包含业务状态，无需额外写入HTTP状态行。
func (w *eventResponseWriter) WriteHeader(int) {}

// Hijack 明确拒绝事件响应中的连接劫持，WebSocket升级只发生在外部连接入口。
func (w *eventResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nil, nil, errors.New("hijack not supported")
}

// EventData 是WebSocket和Call共用的传输消息。
type EventData = struct {
	RID    uint64          `json:"rid"`              // 请求响应配对ID；需要响应时必须非零
	URI    string          `json:"uri"`              // 内部路由URI，或主动推送时的业务主题
	Header http.Header     `json:"header,omitempty"` // 透传给内部请求的Header
	Body   json.RawMessage `json:"body"`             // 请求或响应Body
}

// newEventRequest 将事件转换为带指定内部方法、URI、Header和Body的HTTP请求。
// RID同时写入Context的HeaderXRequestID，供日志和中间件追踪。
func newEventRequest(ctx stdContext.Context, method string, e *EventData) (*http.Request, error) {

	if e.URI == "" {
		return nil, ErrEventURIRequired
	}

	ctx = stdContext.WithValue(ctx, HeaderXRequestID, e.RID)
	req, err := http.NewRequestWithContext(ctx, method, e.URI, bytes.NewReader(e.Body))
	if err != nil {
		return nil, fmt.Errorf("invalid request: %w", err)
	}
	req.RequestURI = e.URI
	req.ContentLength = int64(len(e.Body))
	req.Header = e.Header
	if host := e.Header.Get("Host"); host != "" {
		req.Host = host
	}

	return req, nil
}
