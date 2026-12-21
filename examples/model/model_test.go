package model

import (
	"errors"
	"testing"
	"time"
)

func TestRPCModelTimeBeforeFirstResponse(t *testing.T) {
	var model RPCModel
	if got := model.Time(); !got.IsZero() {
		t.Fatalf("Time() = %v, want zero time", got)
	}
}

func TestRPCModelTimeFromResponse(t *testing.T) {
	var model RPCModel
	want := time.Unix(123, 0)
	model.time.Store(want)
	if got := model.Time(); !got.Equal(want) {
		t.Fatalf("Time() = %v, want %v", got, want)
	}
}

func TestRequestErrorUnwrap(t *testing.T) {
	sentinel := errors.New("request failed")
	err := NewRequestError(500, 1001, sentinel)
	if !errors.Is(err, sentinel) {
		t.Fatal("RequestError does not unwrap the underlying error")
	}
	if got := err.Error(); got != "request failed" {
		t.Fatalf("Error() = %q, want %q", got, "request failed")
	}
	if err.Status() != 500 || err.Errno() != 1001 {
		t.Fatalf("Status()/Errno() = %d/%d, want 500/1001", err.Status(), err.Errno())
	}
}

func TestRPCModelToken(t *testing.T) {
	var model RPCModel
	if got := model.GetToken(); got != "" {
		t.Fatalf("GetToken() = %q, want empty token", got)
	}
	model.SetToken("signed-token")
	if got := model.GetToken(); got != "signed-token" {
		t.Fatalf("GetToken() = %q, want signed-token", got)
	}
}
