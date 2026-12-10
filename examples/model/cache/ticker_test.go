package model

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	baseModel "github.com/lazygo/lazygo/examples/model"
	goredis "github.com/redis/go-redis/v9"
	testify "github.com/stretchr/testify/assert"
)

func TestTickerCacheAllowUsesSharedPeriod(t *testing.T) {
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "127.0.0.1:6379"
	}
	client := goredis.NewClient(&goredis.Options{
		Addr:     addr,
		Password: os.Getenv("REDIS_PASSWORD"),
	})
	defer client.Close()
	ctx := context.Background()
	if err := client.Ping(ctx).Err(); err != nil {
		t.Skipf("redis %s 不可用: %v", addr, err)
	}

	const ttl = time.Hour
	format := t.Name() + ":%s:%d"
	scene := "worker:job:" + t.Name()
	key := fmt.Sprintf(format, scene, time.Now().Unix()/int64(ttl.Seconds()))
	defer client.Del(ctx, key)
	testify.NoError(t, client.Del(ctx, key).Err())

	newLimiter := func() *TickerCache {
		return &TickerCache{
			RedisModel: baseModel.RedisModel{Client: client},
			format:     format,
		}
	}
	allowed, err := newLimiter().Allow(ctx, t.Name(), ttl)
	testify.NoError(t, err)
	testify.True(t, allowed)
	allowed, err = newLimiter().Allow(ctx, t.Name(), ttl)
	testify.NoError(t, err)
	testify.False(t, allowed)
}
