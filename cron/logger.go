package cron

import "log/slog"

// WithLogger injects an application logger for this Runner only.
func WithLogger(log *slog.Logger) RunnerOption {
	return func(r *Runner) {
		if log != nil {
			r.logger = log.With("component", "cron")
		}
	}
}
