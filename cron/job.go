package cron

import (
	"context"
	"time"

	robfig "github.com/robfig/cron/v3"
)

// OverlapPolicy 定义前一次执行尚未结束时，如何处理新的任务触发。
type OverlapPolicy uint8

const (
	// OverlapSkip 跳过新的触发，是任务的默认重入策略。
	OverlapSkip OverlapPolicy = iota
	// OverlapWait 等待前一次执行结束，等待期间响应Context取消。
	OverlapWait
	// OverlapAllow 允许同一任务的多次执行并发运行。
	OverlapAllow
)

// RetryPolicy 定义任务失败后的重试策略，零值表示仅执行一次。
type RetryPolicy struct {
	MaxAttempts int           // 最大执行次数，包含首次执行；0表示仅执行一次
	Backoff     time.Duration // 首次重试前的基础退避时间，后续指数增加并加入抖动；0表示立即重试
	MaxBackoff  time.Duration // 单次退避时间上限；Backoff大于0且该值为0时默认1分钟
}

// Job 定义一个由Runner周期性调度和执行的任务。
type Job struct {
	Name        string                      // 任务名称，同一Runner内必须唯一，同时用于分布式限流和锁的资源标识
	Cron        string                      // 标准五段Cron表达式，支持@daily、@hourly、@every及CRON_TZ时区前缀
	Timeout     time.Duration               // 单次尝试的超时时间；0表示不限制，任务应响应Context取消
	RunOnStart  bool                        // 是否在启动时提前执行下一次计划，并消费该次计划
	Overlap     OverlapPolicy               // 前一次执行未结束时的重入策略，默认OverlapSkip
	Retry       RetryPolicy                 // 失败后的重试策略，零值表示仅执行一次
	Distributed bool                        // 是否通过共享限流器按周期去重，并使用TryLock防止跨实例重叠
	LockTTL     uint64                      // 分布式锁TTL（秒），应覆盖全部尝试及退避时间，且必须大于非零Timeout
	Run         func(context.Context) error // 任务执行函数，应在Context取消或超时后及时返回
}

// JobOption 设置Job的可选属性，应与NewJob一起使用。
type JobOption func(*Job)

// NewJob 创建任务，并依次应用可选属性。
// 名称、Cron表达式和执行函数为必填参数，配置合法性由Runner.Register统一校验。
func NewJob(name, cronExpression string, run func(context.Context) error, options ...JobOption) Job {
	job := Job{Name: name, Cron: cronExpression, Run: run}
	for _, option := range options {
		option(&job)
	}
	return job
}

// WithTimeout 设置单次尝试的超时时间；传入0表示不限制。
func WithTimeout(timeout time.Duration) JobOption {
	return func(job *Job) {
		job.Timeout = timeout
	}
}

// WithRunOnStart 设置任务在Runner启动时提前执行下一次计划，并消费该次计划。
func WithRunOnStart() JobOption {
	return func(job *Job) {
		job.RunOnStart = true
	}
}

// WithOverlap 设置前一次执行尚未结束时的重入策略，默认OverlapSkip。
func WithOverlap(policy OverlapPolicy) JobOption {
	return func(job *Job) {
		job.Overlap = policy
	}
}

// WithRetry 设置任务失败后的重试策略，默认仅执行一次。
func WithRetry(policy RetryPolicy) JobOption {
	return func(job *Job) {
		job.Retry = policy
	}
}

// WithDistributed 启用多实例协调，并设置分布式锁TTL（秒）。
// 共享限流器按周期去重，TryLock防止跨实例重叠；TTL应覆盖全部尝试及退避时间。
func WithDistributed(lockTTL uint64) JobOption {
	return func(job *Job) {
		job.Distributed = true
		job.LockTTL = lockTTL
	}
}

type scheduledJob struct {
	job      Job
	schedule robfig.Schedule
	sem      chan struct{}
}
