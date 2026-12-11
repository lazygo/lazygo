package redis

import (
	goredis "github.com/redis/go-redis/v9"
)

// incrWithExpireScript 原子完成窗口计数自增，并仅在首次创建 key 时设置过期时间，
// 避免 INCR 与 EXPIRE 分两次调用时进程崩溃导致 key 永不过期。
const incrWithExpireScript = `
local val = redis.call("INCR", KEYS[1])
if val == 1 then
	redis.call("EXPIRE", KEYS[1], ARGV[1])
end
return val
`

// IncrWithExpireScript 是原子窗口计数脚本，首次自增时同时设置key过期时间。
var IncrWithExpireScript = goredis.NewScript(incrWithExpireScript)
