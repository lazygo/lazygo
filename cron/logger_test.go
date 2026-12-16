package cron

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"
)

func TestRunnerLoggerInjection(t *testing.T) {
	var output bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&output, nil))
	runner := NewRunner(WithLogger(log))
	runner.execute(context.Background(), Job{
		Name:  "logged-job",
		Retry: RetryPolicy{MaxAttempts: 1},
		Run:   func(context.Context) error { return nil },
	})

	var record map[string]any
	if err := json.Unmarshal(output.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	if record["msg"] != "cron job finished" || record["job"] != "logged-job" {
		t.Fatalf("unexpected record: %#v", record)
	}
	if record["component"] != "cron" || record["attempt"] != float64(1) {
		t.Fatalf("missing logger fields: %#v", record)
	}
}
