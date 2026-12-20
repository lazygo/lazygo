package httpclient

import (
	"log/slog"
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
