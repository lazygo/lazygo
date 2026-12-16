package framework

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/lazygo/lazygo/server"
)

// logSensitiveHeaders 记录错误日志时需脱敏的请求头（含凭据/Cookie）
var logSensitiveHeaders = map[string]bool{
	"Authorization":       true,
	"Proxy-Authorization": true,
	"Cookie":              true,
	"Set-Cookie":          true,
	"X-Api-Key":           true,
}

// maskHeaders 返回脱敏后的请求头副本：敏感头值统一替换为 ***，不修改原值
func maskHeaders(h http.Header) http.Header {
	masked := make(http.Header, len(h))
	for k, vs := range h {
		if logSensitiveHeaders[http.CanonicalHeaderKey(k)] {
			masked[k] = []string{"***"}
			continue
		}
		masked[k] = vs
	}
	return masked
}

func AppHTTPErrorHandler(err error, ctx Context) {
	ctx.Logger().WarnContext(ctx, "http return error",
		"url", ctx.Request().RequestURI,
		"headers", maskHeaders(ctx.Request().Header),
		"err", err,
	)
	if ctx.ResponseWriter().Committed {
		return
	}
	he, ok := err.(*server.HTTPError)
	if ok {
		if he.Internal != nil {
			if herr, ok := he.Internal.(*server.HTTPError); ok {
				he = herr
			}
		}
	} else {
		he = &server.HTTPError{
			Code:    http.StatusInternalServerError,
			Errno:   http.StatusInternalServerError,
			Message: http.StatusText(http.StatusInternalServerError),
		}
	}

	resp := Response[any]{
		Code:  he.Code,
		Errno: he.Errno,
		Rid:   ctx.RequestID(),
		Time:  time.Now().Unix(),
		Data:  nil,
	}

	switch msg := he.Message.(type) {
	case string:
		resp.Msg = msg
		if ctx.IsDebug() {
			resp.Error = err.Error()
		}
	case json.Marshaler:
		// do nothing - this type knows how to format itself to JSON
	case error:
		resp.Error = msg.Error()
	}

	// Send response
	if ctx.Request().Method == http.MethodHead {
		err = ctx.NoContent(he.Code)
	} else {
		err = ctx.JSON(200, resp)
	}
	if err != nil {
		ctx.Logger().ErrorContext(ctx, "write error response failed", "err", err)
	}

}
