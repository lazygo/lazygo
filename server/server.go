package server

import (
	stdContext "context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"sync"

	"github.com/lazygo/lazygo/cron"
)

type (
	// HTTPErrorHandler is a centralized HTTP error handler.
	HTTPErrorHandler func(error, Context)

	// HTTPOKHandler is a centralized HTTP ok handler.
	HTTPOKHandler func(any, Context) error

	// MiddlewareFunc defines a function to process middleware.
	MiddlewareFunc func(HandlerFunc) HandlerFunc

	// HandlerFunc defines a function to serve HTTP requests.
	HandlerFunc func(Context) error

	// Map defines a generic map of type `map[string]interface{}`.
	Map map[string]any
)

// Server is the top-level framework instance.
type Server struct {
	common
	premiddleware    []MiddlewareFunc
	middleware       []MiddlewareFunc
	maxParam         *int
	router           *Router
	pool             sync.Pool
	eventManager     *eventManager
	cronManager      *cronManager
	Http             *http.Server
	Listener         net.Listener
	Debug            bool
	HTTPErrorHandler HTTPErrorHandler
	HTTPOKHandler    HTTPOKHandler
	Logger           *slog.Logger
	ListenerNetwork  string
	httpMu           sync.Mutex
	httpRunning      bool
	httpDone         chan struct{}
	httpErr          error
	lifecycleDone    chan struct{}
	lifecycleOnce    sync.Once
}

var (
	methods = [...]string{
		http.MethodConnect,
		http.MethodDelete,
		http.MethodGet,
		http.MethodHead,
		http.MethodOptions,
		http.MethodPatch,
		http.MethodPost,
		MethodPropfind,
		http.MethodPut,
		http.MethodTrace,
		MethodReport,
		MethodWebSocket,
		MethodCall,
	}
)

// New creates an instance of Server.
func New() (s *Server) {
	s = &Server{
		Http:            new(http.Server),
		maxParam:        new(int),
		ListenerNetwork: "tcp",
		lifecycleDone:   make(chan struct{}),
	}
	s.common.add = s.Add
	s.eventManager = &eventManager{server: s}
	s.cronManager = &cronManager{config: cronConfig{output: io.Discard}}
	s.Http.Handler = s
	s.HTTPOKHandler = s.DefaultHTTPOKHandler
	s.HTTPErrorHandler = s.DefaultHTTPErrorHandler
	s.Logger = slog.Default()
	s.pool.New = func() any {
		return s.newContext(nil, nil)
	}
	s.router = NewRouter(s)
	return
}

// newContext returns a Context instance.
func (s *Server) newContext(r *http.Request, w http.ResponseWriter) Context {
	return &context{
		request:        r,
		responseWriter: NewResponseWriter(w),
		store:          make(map[any]any),
		server:         s,
		pvalues:        make([]string, *s.maxParam),
		handler:        NotFoundHandler,
	}
}

// Router returns the default router.
func (s *Server) Router() *Router {
	return s.router
}

// DefaultHTTPErrorHandler is the default HTTP error handler. It sends a JSON response
// with status code.
func (s *Server) DefaultHTTPErrorHandler(err error, c Context) {
	he, ok := err.(*HTTPError)
	if ok {
		if he.Internal != nil {
			if herr, ok := he.Internal.(*HTTPError); ok {
				he = herr
			}
		}
	} else {
		he = &HTTPError{
			Code:    http.StatusInternalServerError,
			Errno:   http.StatusInternalServerError,
			Message: http.StatusText(http.StatusInternalServerError),
		}
	}

	// Issue #1426
	code := he.Code
	message := he.Message
	if m, ok := he.Message.(string); ok {
		if s.Debug {
			message = Map{"code": code, "message": m, "error": err.Error()}
		} else {
			message = Map{"code": code, "message": m}
		}
	}

	// Send response
	if !c.ResponseWriter().Committed {
		if c.Request().Method == http.MethodHead { // Issue #608
			err = c.NoContent(he.Code)
		} else {
			err = c.JSON(code, message)
		}
		if err != nil {
			panic(err)
		}
	}
}

// DefaultHTTPOKHandler is the default HTTP ok handler. It sends a JSON response
// with status code.
func (s *Server) DefaultHTTPOKHandler(data any, c Context) error {

	message := Map{"errno": 0, "data": data}

	var err error
	// Send response
	if !c.ResponseWriter().Committed {
		if c.Request().Method == http.MethodHead { // Issue #608
			err = c.NoContent(http.StatusOK)
		} else {
			err = c.JSON(http.StatusOK, message)
		}
	}
	return err
}

// Pre adds middleware to the chain which is run before router.
func (s *Server) Pre(middleware ...MiddlewareFunc) {
	s.premiddleware = append(s.premiddleware, middleware...)
}

// Use adds middleware to the chain which is run after router.
func (s *Server) Use(middleware ...MiddlewareFunc) {
	s.middleware = append(s.middleware, middleware...)
}

// Add registers a new route for an HTTP method and path with matching handler
// in the router with optional route-level middleware.
func (s *Server) Add(method, path string, handler HandlerFunc, middleware ...MiddlewareFunc) {
	s.router.Add(method, path, func(c Context) error {
		h := applyMiddleware(handler, middleware...)
		return h(c)
	})
}

// Group creates a new router group with prefix and optional group-level middleware.
func (s *Server) Group(prefix string, m ...MiddlewareFunc) *Group {
	g := newGroup(prefix, s)
	g.Use(m...)
	return g
}

// AcquireContext returns an empty `Context` instance from the pool.
// You must return the context by calling `ReleaseContext()`.
func (s *Server) AcquireContext() Context {
	return s.pool.Get().(Context)
}

// ReleaseContext returns the `Context` instance back to the pool.
// You must call it after `AcquireContext()`.
func (s *Server) ReleaseContext(c Context) {
	s.pool.Put(c)
}

func (s *Server) NewIOWriterContext(ctx stdContext.Context, w io.Writer) Context {
	return s.newContext(FakeRequest(ctx), &ioWriterResponseWriter{Writer: w})
}

// ServeHTTP implements `http.Handler` interface, which serves HTTP requests.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Acquire context
	c := s.pool.Get().(*context)
	// Release context
	defer s.pool.Put(c)
	c.reset(r, w)

	ctx := Context(c)

	h := func(c Context) error {
		// premiddleware 在路由查找之前加载
		// 可以在premiddleware中处理url路径等参数以改变路由查找的行为
		s.router.Find(r.Method, r.URL.EscapedPath(), ctx.c())
		h := c.Handler()
		h = applyMiddleware(h, s.middleware...)
		ctx = c
		return h(c)
	}
	h = applyMiddleware(h, s.premiddleware...)

	defer func() {
		rec := recover()
		if rec != nil {
			fmt.Println("panic:", rec)
			debug.PrintStack()
			// panic后若响应尚未提交，通过统一错误处理返回500，避免客户端收到EOF断连
			if !ctx.ResponseWriter().Committed {
				s.HTTPErrorHandler(ErrInternalServerError, ctx)
			}
		}
	}()
	// Execute chain
	if err := h(c); err != nil {
		s.HTTPErrorHandler(err, ctx)
	}
}

func (s *Server) Event(method, subject string) *Event {
	return s.eventManager.Get(method, subject)
}

// Start 启动Cron和HTTP服务并阻塞，直到ctx取消、Shutdown或Close关闭整个Server。
// 独立停止或重启HTTP不会结束Start，也不会停止Cron；HTTP启动失败时会自动停止Cron。
func (s *Server) Start(ctx stdContext.Context, address string) error {
	cronAlreadyStarted := false
	if err := s.startCron(ctx); err != nil {
		if !errors.Is(err, cron.ErrCronAlreadyStarted) {
			return err
		}
		cronAlreadyStarted = true
	}
	if err := s.StartHTTP(ctx, address); err != nil {
		if cronAlreadyStarted {
			return err
		}
		shutdownCtx, cancel := stdContext.WithTimeout(stdContext.Background(), cronShutdownTimeout)
		defer cancel()
		return errors.Join(err, s.stopCron(shutdownCtx))
	}

	select {
	case <-ctx.Done():
	case <-s.lifecycleDone:
	}
	shutdownCtx, cancel := stdContext.WithTimeout(stdContext.Background(), cronShutdownTimeout)
	defer cancel()
	shutdownErr := s.Shutdown(shutdownCtx)
	s.httpMu.Lock()
	done := s.httpDone
	s.httpMu.Unlock()
	<-done
	startErr := s.httpResult()
	if errors.Is(startErr, http.ErrServerClosed) {
		startErr = nil
	}
	return errors.Join(shutdownErr, startErr)
}

// listenAndServe 配置并阻塞运行指定HTTP Server，是Start和StartHTTP共用的内部实现。
func (s *Server) listenAndServe(ctx stdContext.Context, h *http.Server) (err error) {
	// Setup
	if s.Logger != nil {
		h.ErrorLog = slog.NewLogLogger(s.Logger.Handler(), slog.LevelError)
	}
	h.Handler = s
	h.BaseContext = func(l net.Listener) stdContext.Context {
		return ctx
	}

	if s.Listener == nil {
		s.Listener, err = newListener(h.Addr, s.ListenerNetwork)
		if err != nil {
			return err
		}
	}
	return h.Serve(s.Listener)
}

// StartHTTP 以非阻塞方式仅启动HTTP服务，成功绑定监听地址后返回。
// 重复启动返回错误；停止后再次调用会创建新的http.Server实例。
func (s *Server) StartHTTP(ctx stdContext.Context, address string) error {
	s.httpMu.Lock()
	if s.httpRunning {
		s.httpMu.Unlock()
		return errors.New("http server already running")
	}
	listener, err := newListener(address, s.ListenerNetwork)
	if err != nil {
		s.httpMu.Unlock()
		return err
	}
	s.Http = &http.Server{Addr: address}
	s.Listener = listener
	s.httpRunning = true
	s.httpDone = make(chan struct{})
	s.httpErr = nil
	done := s.httpDone
	h := s.Http
	s.httpMu.Unlock()

	go func() {
		err := s.listenAndServe(ctx, h)
		s.httpMu.Lock()
		s.httpErr = err
		s.httpRunning = false
		close(done)
		s.httpMu.Unlock()
	}()
	return nil
}

// HTTPRunning 返回通过Start或StartHTTP启动的HTTP服务当前是否正在运行。
func (s *Server) HTTPRunning() bool {
	s.httpMu.Lock()
	defer s.httpMu.Unlock()
	return s.httpRunning
}

// httpResult 返回本次HTTP服务退出时的错误，由done关闭保证可见性。
func (s *Server) httpResult() error {
	s.httpMu.Lock()
	defer s.httpMu.Unlock()
	return s.httpErr
}

// StopHTTP 仅停止HTTP服务并等待退出，不影响Cron任务；未运行时直接返回nil。
func (s *Server) StopHTTP(ctx stdContext.Context) error {
	s.httpMu.Lock()
	if !s.httpRunning {
		s.httpMu.Unlock()
		return nil
	}
	h := s.Http
	done := s.httpDone
	s.httpMu.Unlock()

	err := h.Shutdown(ctx)
	select {
	case <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// stopLifecycle 通知阻塞中的Start退出，重复调用保持幂等。
func (s *Server) stopLifecycle() {
	s.lifecycleOnce.Do(func() {
		close(s.lifecycleDone)
	})
}

// Close 立即关闭HTTP服务，并取消Cron任务、等待其退出或达到关闭时限。
func (s *Server) Close() error {
	defer s.stopLifecycle()
	httpErr := s.Http.Close()
	ctx, cancel := stdContext.WithTimeout(stdContext.Background(), cronShutdownTimeout)
	defer cancel()
	return errors.Join(httpErr, s.stopCron(ctx))
}

// Shutdown 并发停止Cron调度、取消任务并关闭HTTP服务，等待完成或ctx超时。
func (s *Server) Shutdown(ctx stdContext.Context) error {
	defer s.stopLifecycle()
	cronResult := make(chan error, 1)
	go func() {
		cronResult <- s.stopCron(ctx)
	}()
	httpErr := s.Http.Shutdown(ctx)
	var cronErr error
	if cronResult != nil {
		cronErr = <-cronResult
	}
	return errors.Join(httpErr, cronErr)
}

func applyMiddleware(h HandlerFunc, middleware ...MiddlewareFunc) HandlerFunc {
	if len(middleware) == 0 {
		return h
	}
	for i := len(middleware) - 1; i >= 0; i-- {
		h = middleware[i](h)
	}
	return h
}
