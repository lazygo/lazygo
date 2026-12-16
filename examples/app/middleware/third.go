package middleware

import (
	"strings"

	"github.com/lazygo/lazygo/examples/framework"
	dbModel "github.com/lazygo/lazygo/examples/model/db"
	"github.com/lazygo/lazygo/examples/utils"
	"github.com/lazygo/lazygo/server"
	"github.com/lazygo/pkg/token/jwt"
)

// Third 合作方解析用户token，设置uid
func Third(next server.HandlerFunc) server.HandlerFunc {
	return framework.BaseHandlerFunc(func(ctx framework.Context) error {
		// 从请求中获取token,解析uid,如果没有传递token,uid设置为0
		token := ctx.RequestHeader(server.HeaderAuthorization)
		token = strings.Trim(token, "\"") // todo: 老版本临时兼容
		token = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(token), "Bearer"))
		if token != "" {
			// 兼容jwt认证方式
			checkCode := func(code string) error {

				auth, ok := dbModel.ThirdMap[code]
				if !ok {
					return nil
				}

				ctx.Logger().InfoContext(ctx, "third-party auth info", "auth", auth)
				// WithValue 设置uid，可使用ctx.GetUID()取出
				ctx.WithValue("uid", auth.UID)
				ctx.WithValue("appid", auth.Appid)
				return nil
			}
			validator := []jwt.Validator{
				jwt.VerifyIssuer("lazygo.dev"),
				jwt.VerifyAudience("t"),
				func(claims *jwt.Claims) error { return checkCode(claims.ID) },
			}
			_, _, err := jwt.ParseToken(utils.JwtDec, token, validator...)
			if err != nil {
				ctx.Logger().WarnContext(ctx, "parse user token failed; trying direct code", "token", token)
			}
		}

		return next(ctx)
	})
}
