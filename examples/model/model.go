package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lazygo/lazygo/cache"
	"github.com/lazygo/lazygo/httpclient"
	"github.com/lazygo/lazygo/redis"
	"github.com/lazygo/lazygo/server"
	"github.com/lazygo/lazygo/sqldb"
	"github.com/lazygo/pkg/logger"
	goredis "github.com/redis/go-redis/v9"
)

var (
	ErrRequestApiFail = errors.New("request api fail")
	ErrRequestFail    = errors.New("request fail")
	ErrInvaildContent = errors.New("response content error")
)

type BaseResp struct {
	Code  int    `json:"code"`
	Errno int    `json:"errno"`
	Msg   string `json:"msg"`
	Rid   uint64 `json:"rid"`
	Time  int64  `json:"t"`
}
type TxModel[T any] struct {
	sqldb.TxModel[T]
}
type CacheModel[T any] struct {
	cache.Cache[T]
}

func (m *CacheModel[T]) SetCache(name string) {
	c, err := cache.Instance[T](name)
	if err != nil {
		panic(fmt.Sprintln(name, err))
	}
	m.Cache = c
}

type RedisModel struct {
	*goredis.Client
}

func (m *RedisModel) SetClient(name string) {
	m.Client = m.client(name)
}

func (m *RedisModel) client(name string) *goredis.Client {
	instance, err := redis.Client(name)
	if err != nil {
		panic(fmt.Sprintln(name, err))
	}
	return instance
}

var (
	client     *httpclient.Client
	clientOnce sync.Once
)

func DefaultClient() *httpclient.Client {
	clientOnce.Do(func() {
		options := make([]httpclient.Option, 0, 1)
		if appLog, err := logger.Default(); err == nil {
			options = append(options, httpclient.WithLogger(appLog.Logger))
		}
		client = httpclient.New(&httpclient.Config{
			// DNSResolverAddr:"",
			HTTPDNSAdapter: "baidu",
		}, options...).Client(&httpclient.HttpConfig{
			Timeout:             10 * time.Second,
			MaxIdleConnsPerHost: 20,
		})
	})
	return client
}

type RequestError struct {
	status int
	errno  int
	err    error
}

func NewRequestError(status int, errno int, err error) *RequestError {
	return &RequestError{
		status: status,
		errno:  errno,
		err:    err,
	}
}

func (re *RequestError) Status() int {
	return re.status
}

func (re *RequestError) Errno() int {
	return re.errno
}

func (re *RequestError) Error() string {
	e := re.err.Error()
	i := strings.LastIndex(e, ":")
	if i == -1 {
		return e
	}
	return e[i:]
}

// Unwrap 支持 errors.Is/As 穿透到底层错误（如 context.DeadlineExceeded）
func (re *RequestError) Unwrap() error {
	return re.err
}

type RPCModel struct {
	BaseURL string
	IPs     []netip.Addr
	token   atomic.Value
	time    atomic.Value
}

func (mdl *RPCModel) Time() time.Time {
	if value := mdl.time.Load(); value != nil {
		return value.(time.Time)
	}
	return time.Time{}
}

func (mdl *RPCModel) Request[T any](ctx context.Context, method string, uri string, headers map[string]string, data []byte) (*T, *RequestError) {
	var v T
	url := strings.TrimRight(mdl.BaseURL, "/") + "/" + strings.TrimLeft(uri, "/")

	headers = maps.Clone(headers)
	if headers == nil {
		headers = make(map[string]string)
	}
	if token := mdl.GetToken(); token != "" {
		headers["Authorization"] = token
	}
	if headers["Content-Type"] == "" && method == http.MethodPost {
		headers["Content-Type"] = server.MIMEApplicationForm
	}

	var ips []string
	for _, ip := range mdl.IPs {
		ips = append(ips, ip.String())
	}
	if len(ips) > 0 {
		headers[httpclient.HeaderSpecifiedIP] = strings.Join(ips, ",")
	}

	log := logger.LoggerFor(ctx, slog.Default(), "model")
	log.DebugContext(ctx, "rpc request", "method", method, "url", url, "headers", headers)
	body, status, err := DefaultClient().Request(ctx, method, url, data, headers)
	log.DebugContext(ctx, "rpc response", "body", string(body))
	if err != nil {
		return nil, NewRequestError(status, -1, fmt.Errorf("%w %s %w", ErrRequestFail, url, err))
	}
	var resp struct {
		BaseResp
		Data json.RawMessage `json:"data"`
	}
	err = json.Unmarshal(body, &resp)
	if err != nil {
		return nil, NewRequestError(status, resp.Errno, errors.Join(ErrInvaildContent, err))
	}
	if resp.Errno != 0 {
		return nil, NewRequestError(status, resp.Errno, fmt.Errorf("%w: %s", ErrRequestApiFail, resp.Msg))
	}
	if status != http.StatusOK {
		return nil, NewRequestError(status, resp.Errno, fmt.Errorf("%w: %s", ErrRequestApiFail, "network error"))
	}
	mdl.time.Store(time.Unix(resp.BaseResp.Time, 0))
	if len(resp.Data) == 0 {
		return &v, nil
	}
	err = json.Unmarshal(resp.Data, &v)
	if err != nil {
		return nil, NewRequestError(status, resp.Errno, errors.Join(ErrInvaildContent, err))
	}
	return &v, nil
}

func (mdl *RPCModel) SetToken(token string) {
	mdl.token.Store(token)
}

func (mdl *RPCModel) GetToken() string {
	if value := mdl.token.Load(); value != nil {
		return value.(string)
	}
	return ""
}
