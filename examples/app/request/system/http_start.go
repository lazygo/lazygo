package request

import (
	"errors"

	"github.com/lazygo/lazygo/examples/config"
	"github.com/lazygo/lazygo/examples/framework"
)

// HTTPStartRequest 定义独立启动HTTP服务的监听地址参数。
type HTTPStartRequest struct {
	Addr string `json:"addr"`
}

// Verify 在未显式传参时使用服务端配置，并拒绝空监听地址。
func (r *HTTPStartRequest) Verify(ctx framework.Context) error {
	if r.Addr == "" {
		r.Addr = config.ServerConfig.Addr
	}
	if r.Addr == "" {
		return errors.New("http listen address is required")
	}
	return nil
}
