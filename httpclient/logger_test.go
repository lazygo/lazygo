package httpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/lazygo/lazygo/server"
)

func TestRequestLoggerSurvivesContextWrapping(t *testing.T) {
	var fallbackOutput bytes.Buffer
	fallback := slog.New(slog.NewJSONHandler(&fallbackOutput, &slog.HandlerOptions{Level: slog.LevelDebug}))
	manager := New(&Config{}, WithLogger(fallback))
	host := "logger.test"
	dnscache.Set(host, []netip.Addr{netip.MustParseAddr("127.0.0.1")}, time.Minute)
	defer dnscache.Delete(host)

	var requestOutput bytes.Buffer
	requestLog := slog.New(slog.NewJSONHandler(&requestOutput, &slog.HandlerOptions{Level: slog.LevelDebug})).With("request_id", "request-1")
	requestCtx := context.WithValue(context.Background(), server.LoggerContextKey, requestLog)
	ctx, cancel := context.WithTimeout(requestCtx, time.Second)
	defer cancel()
	if _, err := manager.lookupHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	if fallbackOutput.Len() != 0 {
		t.Fatalf("fallback logger received request log: %s", fallbackOutput.String())
	}
	record := decodeLogRecord(t, requestOutput.String())
	if record["request_id"] != "request-1" || record["component"] != "httpclient" {
		t.Fatalf("missing request fields: %#v", record)
	}

	if _, err := manager.lookupHost(context.Background(), host); err != nil {
		t.Fatal(err)
	}
	record = decodeLogRecord(t, fallbackOutput.String())
	if record["component"] != "httpclient" {
		t.Fatalf("missing fallback component: %#v", record)
	}
	if _, exists := record["request_id"]; exists {
		t.Fatalf("background log inherited request id: %#v", record)
	}
}

func decodeLogRecord(t *testing.T, output string) map[string]any {
	t.Helper()
	var record map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(output)), &record); err != nil {
		t.Fatal(err)
	}
	return record
}
