package httpclient

import (
	"context"
	"log/slog"

	"github.com/lazygo/lazygo/server"
)

// Option configures a Manager before it creates clients and transports.
type Option func(*Manager)

// WithLogger injects the fallback logger used outside request contexts.
func WithLogger(log *slog.Logger) Option {
	return func(m *Manager) {
		if log != nil {
			m.logger = log.With("component", "httpclient")
		}
	}
}

func loggerFor(ctx context.Context, fallback *slog.Logger) *slog.Logger {
	if log, ok := ctx.Value(server.LoggerContextKey).(*slog.Logger); ok {
		return log.With("component", "httpclient")
	}
	if fallback != nil {
		return fallback
	}
	return slog.Default().With("component", "httpclient")
}
