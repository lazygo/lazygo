package middleware

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/lazygo/lazygo/examples/framework"
	"github.com/lazygo/lazygo/server"
	"github.com/lazygo/pkg/logger"
)

func TestRequestIDAttachesRequestLogger(t *testing.T) {
	s := server.New()
	ctx := framework.WrapContext(s.NewIOWriterContext(context.Background(), io.Discard))
	handler := RequestID(func(c server.Context) error {
		log, ok := c.Value(logger.LoggerContextKey).(*slog.Logger)
		if !ok || log == nil {
			t.Fatal("request logger is missing from context")
		}
		wrapped, cancel := context.WithTimeout(c, time.Second)
		defer cancel()
		if wrapped.Value(logger.LoggerContextKey) != log {
			t.Fatal("request logger was lost through context wrapping")
		}
		return nil
	})
	if err := handler(ctx); err != nil {
		t.Fatal(err)
	}
	if ctx.RequestID() == 0 {
		t.Fatal("request id was not generated")
	}
}
