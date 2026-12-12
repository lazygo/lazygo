package cron

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"runtime/debug"
	"sync"
	"time"

	robfig "github.com/robfig/cron/v3"
)

var (
	LogDebug = func(format string, v ...any) { log.Output(2, fmt.Sprintf(format, v...)) }
	LogInfo  = func(format string, v ...any) { log.Output(2, fmt.Sprintf(format, v...)) }
	LogError = func(format string, v ...any) { log.Output(2, fmt.Sprintf(format, v...)) }
)

var (
	ErrCronAlreadyStarted = errors.New("cron runner already started")
)

// RunnerOption 在Runner启动前修改其依赖或行为配置。
type RunnerOption func(*Runner)

// Runner 注册并调度任务，负责任务重入控制、失败重试、分布式协调和生命周期管理。
// Runner为一次性实例，任务必须在Start前注册，停止后不能重新启动。
type Runner struct {
	locker  Locker
	limiter TriggerLimiter

	mu      sync.Mutex
	jobs    []*scheduledJob
	names   map[string]struct{}
	started bool
	cancel  context.CancelFunc
	done    chan struct{}
	wg      sync.WaitGroup
}

// NewRunner 创建未启动的任务运行器。
// 默认使用进程内限流器和执行锁，options可注入共享存储实现。
func NewRunner(options ...RunnerOption) *Runner {
	r := &Runner{
		locker:  newLocalLocker(),
		limiter: newLocalLimiter(),
		names:   make(map[string]struct{}),
	}
	for _, option := range options {
		option(r)
	}
	return r
}

// Register 校验并注册任务，同时规范化重试次数和退避上限。
// Cron表达式无效、没有未来执行时间、任务重名或参数非法时返回错误；Start后禁止注册。
func (r *Runner) Register(job Job) error {
	if job.Name == "" {
		return errors.New("cron job name is required")
	}
	if job.Cron == "" {
		return fmt.Errorf("cron job %s: cron expression is required", job.Name)
	}
	schedule, err := robfig.ParseStandard(job.Cron)
	if err != nil {
		return fmt.Errorf("cron job %s: parse cron: %w", job.Name, err)
	}
	if schedule.Next(time.Now()).IsZero() {
		return fmt.Errorf("cron job %s: cron has no future activation", job.Name)
	}
	if job.Timeout < 0 {
		return fmt.Errorf("cron job %s: timeout cannot be negative", job.Name)
	}
	if job.Run == nil {
		return fmt.Errorf("cron job %s: run function is required", job.Name)
	}
	if job.Overlap > OverlapAllow {
		return fmt.Errorf("cron job %s: invalid overlap policy", job.Name)
	}
	if job.Retry.MaxAttempts < 0 || job.Retry.Backoff < 0 || job.Retry.MaxBackoff < 0 {
		return fmt.Errorf("cron job %s: invalid retry policy", job.Name)
	}
	if job.Distributed {
		if job.LockTTL == 0 {
			return fmt.Errorf("cron job %s: lock ttl is required", job.Name)
		}
		if job.Timeout > 0 && time.Duration(job.LockTTL)*time.Second <= job.Timeout {
			return fmt.Errorf("cron job %s: lock ttl must be greater than timeout", job.Name)
		}
	}
	if job.Retry.MaxAttempts == 0 {
		job.Retry.MaxAttempts = 1
	}
	if job.Retry.Backoff > 0 && job.Retry.MaxBackoff == 0 {
		job.Retry.MaxBackoff = time.Minute
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.started {
		return ErrCronAlreadyStarted
	}
	if _, ok := r.names[job.Name]; ok {
		return fmt.Errorf("cron job %s already registered", job.Name)
	}
	state := &scheduledJob{job: job, schedule: schedule}
	if job.Overlap != OverlapAllow {
		state.sem = make(chan struct{}, 1)
	}
	r.names[job.Name] = struct{}{}
	r.jobs = append(r.jobs, state)
	return nil
}

// Start 启动所有已注册任务，并返回而不阻塞调用方。
// ctx取消时会停止调度并取消运行中的任务；重复调用Start返回错误。
func (r *Runner) Start(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.started {
		return ErrCronAlreadyStarted
	}
	ctx, cancel := context.WithCancel(ctx)
	r.started = true
	r.cancel = cancel
	r.done = make(chan struct{})
	for _, state := range r.jobs {
		r.wg.Add(1)
		go r.schedule(ctx, state)
	}
	go func() {
		r.wg.Wait()
		close(r.done)
	}()
	return nil
}

// Stop 停止新调度并取消运行中的任务，等待全部任务退出或ctx超时。
// 未启动时直接返回nil；ctx超时会返回其错误，不响应取消的任务可能仍在运行。
func (r *Runner) Stop(ctx context.Context) error {
	r.mu.Lock()
	if !r.started {
		r.mu.Unlock()
		return nil
	}
	cancel := r.cancel
	done := r.done
	r.mu.Unlock()

	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// schedule 根据Cron结果逐次计算执行时间；启动执行会消费下一次计划，阻塞期间错过的周期不补跑。
func (r *Runner) schedule(ctx context.Context, state *scheduledJob) {
	defer r.wg.Done()
	now := time.Now()
	next := state.schedule.Next(now)
	if state.job.RunOnStart {
		following := state.schedule.Next(next)
		r.launch(ctx, state, following.Sub(next))
		next = following
	}
	for {
		if next.IsZero() {
			LogError("[msg: cron job has no future activation] [job: %s]", state.job.Name)
			return
		}
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			following := state.schedule.Next(next)
			r.launch(ctx, state, following.Sub(next))
			next = state.schedule.Next(time.Now())
		}
	}
}

// launch 先执行分布式周期去重，再按重入策略启动任务goroutine。
// 未通过限流、需要跳过或Context已取消时不会启动任务。
func (r *Runner) launch(ctx context.Context, state *scheduledJob, period time.Duration) {
	if ctx.Err() != nil {
		return
	}
	job := state.job
	if job.Distributed {
		allowed, err := r.limiter.Allow(ctx, job.Name, period)
		if err != nil {
			if ctx.Err() == nil {
				LogError("[msg: cron job limit error] [job: %s] [err: %v]", job.Name, err)
			}
			return
		}
		if !allowed {
			return
		}
	}
	if job.Overlap != OverlapAllow {
		if job.Overlap == OverlapSkip {
			select {
			case state.sem <- struct{}{}:
			default:
				LogInfo("[msg: cron job overlap skipped] [job: %s]", job.Name)
				return
			}
		} else {
			select {
			case <-ctx.Done():
				return
			case state.sem <- struct{}{}:
			}
		}
	}

	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		if state.sem != nil {
			defer func() { <-state.sem }()
		}
		r.execute(ctx, job)
	}()
}

// execute 执行单次计划，分布式锁覆盖全部尝试，失败时按策略退避重试，成功或耗尽次数后返回。
func (r *Runner) execute(ctx context.Context, job Job) {
	if job.Distributed {
		if ctx.Err() != nil {
			return
		}
		release, acquired, err := r.locker.TryLock("cron:job:"+job.Name, job.LockTTL)
		if err != nil {
			LogError("[msg: cron job lock error] [job: %s] [err: %v]", job.Name, err)
			return
		}
		if !acquired {
			LogInfo("[msg: cron job lock skipped] [job: %s]", job.Name)
			return
		}
		defer func() {
			if err := release.Release(); err != nil {
				LogError("[msg: cron job unlock error] [job: %s] [err: %v]", job.Name, err)
			}
		}()
	}

	for attempt := 1; attempt <= job.Retry.MaxAttempts; attempt++ {
		if ctx.Err() != nil {
			return
		}
		started := time.Now()
		attemptCtx := ctx
		cancel := func() {}
		if job.Timeout > 0 {
			attemptCtx, cancel = context.WithTimeout(ctx, job.Timeout)
		}
		err := invoke(attemptCtx, job.Run)
		cancel()
		if err == nil {
			LogInfo("[msg: cron job finished] [job: %s] [attempt: %d] [cost: %s]", job.Name, attempt, time.Since(started))
			return
		}
		if ctx.Err() != nil {
			return
		}
		LogError("[msg: cron job failed] [job: %s] [attempt: %d] [cost: %s] [err: %v]", job.Name, attempt, time.Since(started), err)
		if attempt < job.Retry.MaxAttempts && !sleep(ctx, retryDelay(job.Retry, attempt)) {
			return
		}
	}
}

// invoke 调用任务函数，将panic转换为包含堆栈的错误，避免单个任务导致Runner退出。
func invoke(ctx context.Context, run func(context.Context) error) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("cron panic: %v\n%s", value, debug.Stack())
		}
	}()
	return run(ctx)
}

// sleep 等待重试退避结束，等待完成返回true，Context取消时提前返回false。
func sleep(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// retryDelay 计算指数退避时间，在上限内返回计算值的50%到100%随机抖动结果。
func retryDelay(policy RetryPolicy, attempt int) time.Duration {
	delay := policy.Backoff
	if delay <= 0 {
		return 0
	}
	maxDelay := policy.MaxBackoff
	for i := 1; i < attempt && delay < maxDelay; i++ {
		if delay > maxDelay/2 {
			delay = maxDelay
			break
		}
		delay *= 2
	}
	if delay > maxDelay {
		delay = maxDelay
	}
	half := delay / 2
	return half + time.Duration(rand.Int64N(int64(delay-half)+1))
}
