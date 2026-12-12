package server

import (
	"bytes"
	stdContext "context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lazygo/lazygo/cron"
	testify "github.com/stretchr/testify/assert"
)

type decoratedCronContext struct {
	Context
}

func TestServerCronContextAndLifecycle(t *testing.T) {
	var output bytes.Buffer
	finished := make(chan struct{})
	var mu sync.Mutex
	var contexts []*decoratedCronContext
	var attempts int
	s := New()
	s.Pre(func(next HandlerFunc) HandlerFunc {
		return func(ctx Context) error {
			return next(&decoratedCronContext{Context: ctx})
		}
	})
	s.Cron(
		"server-context",
		"@hourly",
		func(ctx Context) error {
			executionCtx, ok := ctx.(*decoratedCronContext)
			if !ok {
				return errors.New("cron context was not decorated")
			}
			mu.Lock()
			contexts = append(contexts, executionCtx)
			mu.Unlock()
			_, _ = executionCtx.ResponseWriter().Write([]byte("cron output\n"))
			attempts++
			if attempts == 1 {
				return errors.New("retry")
			}
			close(finished)
			return nil
		},
		cron.WithRunOnStart(),
		cron.WithRetry(cron.RetryPolicy{MaxAttempts: 2}),
	)
	s.EnableCronJobs(WithCronOutput(&output))
	ctx, cancel := stdContext.WithCancel(stdContext.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- s.Start(ctx, "127.0.0.1:0")
	}()

	select {
	case <-finished:
		cancel()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for cron job")
	}
	select {
	case err := <-result:
		testify.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for server shutdown")
	}

	mu.Lock()
	defer mu.Unlock()
	testify.Len(t, contexts, 2)
	testify.NotSame(t, contexts[0], contexts[1])
	testify.Equal(t, "cron output\ncron output\n", output.String())
}

func TestServerGroupCronHandlerAndRetry(t *testing.T) {
	finished := make(chan struct{})
	var preCalls atomic.Int32
	var globalCalls atomic.Int32
	var groupCalls atomic.Int32
	var handlerCalls atomic.Int32
	var httpErrorCalls atomic.Int32
	s := New()
	s.Pre(func(next HandlerFunc) HandlerFunc {
		return func(ctx Context) error {
			preCalls.Add(1)
			return next(ctx)
		}
	})
	s.Use(func(next HandlerFunc) HandlerFunc {
		return func(ctx Context) error {
			globalCalls.Add(1)
			return next(ctx)
		}
	})
	s.HTTPErrorHandler = func(error, Context) {
		httpErrorCalls.Add(1)
	}
	s.Group("orders", func(next HandlerFunc) HandlerFunc {
		return func(ctx Context) error {
			groupCalls.Add(1)
			return next(ctx)
		}
	}).Cron(
		"clean",
		"@hourly",
		func(ctx Context) error {
			if ctx.Request().Method != MethodCron {
				return errors.New("unexpected cron request method")
			}
			if ctx.GetRoutePath() != "orders/clean" || ctx.Value("cron.job") != "orders/clean" {
				return errors.New("unexpected cron task metadata")
			}
			if handlerCalls.Add(1) == 1 {
				return errors.New("retry")
			}
			close(finished)
			return nil
		},
		cron.WithRunOnStart(),
		cron.WithRetry(cron.RetryPolicy{MaxAttempts: 2}),
	)
	s.EnableCronJobs()
	ctx, cancel := stdContext.WithCancel(stdContext.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- s.Start(ctx, "127.0.0.1:0")
	}()
	select {
	case <-finished:
		cancel()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for group cron job")
	}
	select {
	case err := <-result:
		testify.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for server shutdown")
	}

	testify.Equal(t, int32(2), preCalls.Load())
	testify.Equal(t, int32(2), globalCalls.Load())
	testify.Equal(t, int32(2), groupCalls.Load())
	testify.Equal(t, int32(2), handlerCalls.Load())
	testify.Equal(t, int32(0), httpErrorCalls.Load())

	s.HTTPErrorHandler = s.DefaultHTTPErrorHandler
	response := httptest.NewRecorder()
	s.ServeHTTP(response, httptest.NewRequest(MethodCron, "/orders/clean", nil))
	testify.Equal(t, http.StatusNotFound, response.Code)
	testify.Equal(t, int32(2), handlerCalls.Load())
}

func TestServerCloseStopsCron(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	s := New()
	s.Cron("close", "@hourly", func(ctx Context) error {
		close(started)
		<-ctx.Done()
		close(stopped)
		return ctx.Err()
	}, cron.WithRunOnStart())
	s.EnableCronJobs()
	result := make(chan error, 1)
	go func() {
		result <- s.Start(stdContext.Background(), "127.0.0.1:0")
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for cron job")
	}
	testify.True(t, s.HTTPRunning())
	testify.NoError(t, s.Close())
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for cron job to stop")
	}
	select {
	case err := <-result:
		testify.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for server to close")
	}
	testify.False(t, s.HTTPRunning())
}

func TestServerHTTPControlKeepsUnifiedCronRunning(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	s := New()
	s.Cron("independent-control", "@hourly", func(ctx Context) error {
		close(started)
		<-ctx.Done()
		close(stopped)
		return ctx.Err()
	}, cron.WithRunOnStart())
	s.EnableCronJobs()
	ctx, cancel := stdContext.WithCancel(stdContext.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- s.Start(ctx, "127.0.0.1:0")
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for unified cron job")
	}

	stopCtx, stopCancel := stdContext.WithTimeout(stdContext.Background(), 2*time.Second)
	defer stopCancel()
	testify.NoError(t, s.StopHTTP(stopCtx))
	testify.False(t, s.HTTPRunning())
	select {
	case err := <-result:
		t.Fatalf("unified Start returned after StopHTTP: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	select {
	case <-stopped:
		t.Fatal("StopHTTP stopped the cron job")
	default:
	}

	testify.NoError(t, s.StartHTTP(stdContext.Background(), "127.0.0.1:0"))
	testify.True(t, s.HTTPRunning())
	cancel()
	select {
	case err := <-result:
		testify.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for unified Start to stop")
	}
	select {
	case <-stopped:
	default:
		t.Fatal("cron job did not stop with unified Start")
	}
}

func TestServerIndependentCronAndHTTPLifecycle(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	s := New()
	s.Cron("independent", "@hourly", func(ctx Context) error {
		close(started)
		<-ctx.Done()
		close(stopped)
		return ctx.Err()
	}, cron.WithRunOnStart())
	s.EnableCronJobs()
	testify.NoError(t, s.StartCron(stdContext.Background()))
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for independent cron start")
	}
	testify.False(t, s.HTTPRunning())
	testify.NoError(t, s.StartHTTP(stdContext.Background(), "127.0.0.1:0"))
	testify.True(t, s.HTTPRunning())
	testify.Error(t, s.StartHTTP(stdContext.Background(), "127.0.0.1:0"))

	stopCtx, cancel := stdContext.WithTimeout(stdContext.Background(), 2*time.Second)
	defer cancel()
	testify.NoError(t, s.StopHTTP(stopCtx))
	testify.False(t, s.HTTPRunning())
	testify.NoError(t, s.StartHTTP(stdContext.Background(), "127.0.0.1:0"))
	testify.True(t, s.HTTPRunning())
	testify.NoError(t, s.StopHTTP(stopCtx))
	testify.NoError(t, s.StopCron(stopCtx))
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for independent cron stop")
	}
}

func TestServerStartReturnsCronRegistrationError(t *testing.T) {
	s := New()
	s.Cron("invalid", "invalid", func(Context) error { return nil })
	s.EnableCronJobs()
	err := s.Start(stdContext.Background(), "127.0.0.1:0")
	testify.Error(t, err)
}

func TestServerCronRegistrationRejectsNilHandler(t *testing.T) {
	s := New()
	s.Cron("nil-handler", "@hourly", nil)
	s.EnableCronJobs()
	err := s.Start(stdContext.Background(), "127.0.0.1:0")
	testify.Error(t, err)
}
