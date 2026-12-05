package framework

import (
	"net/http"
	"testing"
)

func TestMaskHeaders(t *testing.T) {
	h := http.Header{
		"Authorization": {"Bearer secret-token"},
		"Cookie":        {"session=abc"},
		"X-Api-Key":     {"key"},
		"Accept":        {"application/json"},
		"X-Request-Id":  {"rid-1"},
	}
	masked := maskHeaders(h)

	for _, k := range []string{"Authorization", "Cookie", "X-Api-Key"} {
		if got := masked.Get(k); got != "***" {
			t.Errorf("%s should be masked, got %q", k, got)
		}
	}
	if masked.Get("Accept") != "application/json" {
		t.Error("non-sensitive header should be preserved")
	}
	if masked.Get("X-Request-Id") != "rid-1" {
		t.Error("non-sensitive header should be preserved")
	}
	// 不得修改原请求头
	if h.Get("Authorization") != "Bearer secret-token" {
		t.Error("original header must not be modified")
	}
}
