package request

import (
	"testing"

	"github.com/lazygo/lazygo/examples/config"
	testify "github.com/stretchr/testify/assert"
)

func TestHTTPStartRequestVerify(t *testing.T) {
	original := config.ServerConfig.Addr
	defer func() {
		config.ServerConfig.Addr = original
	}()

	config.ServerConfig.Addr = "127.0.0.1:8080"
	req := &HTTPStartRequest{}
	testify.NoError(t, req.Verify(nil))
	testify.Equal(t, "127.0.0.1:8080", req.Addr)

	req = &HTTPStartRequest{Addr: "127.0.0.1:9090"}
	testify.NoError(t, req.Verify(nil))
	testify.Equal(t, "127.0.0.1:9090", req.Addr)

	config.ServerConfig.Addr = ""
	req = &HTTPStartRequest{}
	testify.Error(t, req.Verify(nil))
}
