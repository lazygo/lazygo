package middleware

import (
	"context"
	"io"
	"testing"

	"github.com/lazygo/lazygo/examples/framework"
	"github.com/lazygo/lazygo/server"
)

func TestAccessLogHandlesFakeRequestBody(t *testing.T) {
	s := server.New()
	s.Debug = true
	ctx := framework.WrapContext(s.NewIOWriterContext(context.Background(), io.Discard))

	called := false
	handler := AccessLog(func(server.Context) error {
		called = true
		return nil
	})
	if err := handler(ctx); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("next handler was not called")
	}
	if ctx.Request().Body == nil {
		t.Fatal("request body remained nil")
	}
}
