package httpclient

import (
	"net/http"
	"testing"
)

func TestDefaultRetryTimes(t *testing.T) {
	cases := map[string]int{
		http.MethodGet:     3,
		http.MethodHead:    3,
		http.MethodOptions: 3,
		http.MethodPut:     3,
		http.MethodDelete:  3,
		http.MethodPost:    0,
		http.MethodPatch:   0,
		"get":              3, // 大小写不敏感
		"post":             0,
	}
	for method, want := range cases {
		if got := defaultRetryTimes(method); got != want {
			t.Errorf("defaultRetryTimes(%q) = %d, want %d", method, got, want)
		}
	}
}
