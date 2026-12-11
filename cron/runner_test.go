package cron

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	testify "github.com/stretchr/testify/assert"
)

type discardLogger struct{}

func (discardLogger) Info(string, ...any)  {}
func (discardLogger) Error(string, ...any) {}

type testReleaser struct {
	calls *atomic.Int32
}

type testLocker struct {
	tryLock func(resource string, ttl uint64) (Releaser, bool, error)
}

func (l testLocker) TryLock(resource string, ttl uint64) (Releaser, bool, error) {
	return l.tryLock(resource, ttl)
}

type intervalSchedule struct {
	interval time.Duration
}

func (s intervalSchedule) Next(t time.Time) time.Time {
	return t.Add(s.interval)
}

type observedLimiter struct {
	TriggerLimiter
	calls      atomic.Int32
	lastPeriod atomic.Int64
	both       chan struct{}
}

func (l *observedLimiter) Allow(ctx context.Context, jobName string, period time.Duration) (bool, error) {
	l.lastPeriod.Store(int64(period))
	allowed, err := l.TriggerLimiter.Allow(ctx, jobName, period)
	if l.calls.Add(1) == 2 {
		close(l.both)
	}
	return allowed, err
}

func (r testReleaser) Release() error {
	r.calls.Add(1)
	return nil
}

func waitForSignal(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for cron job")
	}
}

func stopRunner(t *testing.T, runner *Runner) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	testify.NoError(t, runner.Stop(ctx))
}

func TestRunnerGracefulStop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	stopped := make(chan struct{})
	runner := NewRunner()
	err := runner.Register(Job{
		Name:       "graceful-stop",
		Cron:       "@hourly",
		RunOnStart: true,
		Run: func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			close(stopped)
			return ctx.Err()
		},
	})
	testify.NoError(t, err)
	testify.NoError(t, runner.Start(ctx))
	waitForSignal(t, started)

	cancel()
	stopRunner(t, runner)
	waitForSignal(t, stopped)
	stopRunner(t, runner)
}

func TestRunnerOverlapPolicies(t *testing.T) {
	tests := []struct {
		name     string
		policy   OverlapPolicy
		multiple bool
	}{
		{name: "skip", policy: OverlapSkip},
		{name: "wait", policy: OverlapWait},
		{name: "allow", policy: OverlapAllow, multiple: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			started := make(chan struct{})
			var startedOnce sync.Once
			var calls atomic.Int32
			runner := NewRunner()
			err := runner.Register(Job{
				Name:       "overlap-" + tt.name,
				Cron:       "@hourly",
				RunOnStart: true,
				Overlap:    tt.policy,
				Run: func(ctx context.Context) error {
					calls.Add(1)
					startedOnce.Do(func() { close(started) })
					<-ctx.Done()
					return ctx.Err()
				},
			})
			testify.NoError(t, err)
			runner.jobs[0].schedule = intervalSchedule{interval: 5 * time.Millisecond}
			testify.NoError(t, runner.Start(ctx))
			waitForSignal(t, started)
			time.Sleep(40 * time.Millisecond)
			if tt.multiple {
				testify.Greater(t, calls.Load(), int32(1))
			} else {
				testify.Equal(t, int32(1), calls.Load())
			}
			cancel()
			stopRunner(t, runner)
		})
	}
}

func TestRunnerRetryAndPanicRecovery(t *testing.T) {
	succeeded := make(chan struct{})
	var calls atomic.Int32
	runner := NewRunner()
	err := runner.Register(Job{
		Name:       "retry-panic",
		Cron:       "@hourly",
		RunOnStart: true,
		Retry: RetryPolicy{
			MaxAttempts: 3,
			Backoff:     time.Millisecond,
			MaxBackoff:  5 * time.Millisecond,
		},
		Run: func(context.Context) error {
			switch calls.Add(1) {
			case 1:
				panic("boom")
			case 2:
				return errors.New("retry")
			default:
				close(succeeded)
				return nil
			}
		},
	})
	testify.NoError(t, err)
	testify.NoError(t, runner.Start(context.Background()))
	waitForSignal(t, succeeded)
	stopRunner(t, runner)
	testify.Equal(t, int32(3), calls.Load())
}

func TestRunnerJobTimeout(t *testing.T) {
	result := make(chan error, 1)
	runner := NewRunner()
	err := runner.Register(Job{
		Name:       "timeout",
		Cron:       "@hourly",
		Timeout:    20 * time.Millisecond,
		RunOnStart: true,
		Run: func(ctx context.Context) error {
			<-ctx.Done()
			result <- ctx.Err()
			return ctx.Err()
		},
	})
	testify.NoError(t, err)
	testify.NoError(t, runner.Start(context.Background()))
	select {
	case err := <-result:
		testify.ErrorIs(t, err, context.DeadlineExceeded)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for job timeout")
	}
	stopRunner(t, runner)
}

func TestRunnerDistributedLock(t *testing.T) {
	finished := make(chan struct{})
	var releases atomic.Int32
	var lockCalls atomic.Int32
	var resource string
	var ttl uint64
	runner := NewRunner()
	runner.locker = testLocker{tryLock: func(name string, seconds uint64) (Releaser, bool, error) {
		lockCalls.Add(1)
		resource = name
		ttl = seconds
		return testReleaser{calls: &releases}, true, nil
	}}
	err := runner.Register(Job{
		Name:        "distributed",
		Cron:        "@hourly",
		Timeout:     10 * time.Millisecond,
		RunOnStart:  true,
		Distributed: true,
		LockTTL:     60,
		Run: func(context.Context) error {
			close(finished)
			return nil
		},
	})
	testify.NoError(t, err)
	testify.NoError(t, runner.Start(context.Background()))
	waitForSignal(t, finished)
	stopRunner(t, runner)
	testify.Equal(t, int32(1), lockCalls.Load())
	testify.Equal(t, int32(1), releases.Load())
	testify.Equal(t, "cron:job:distributed", resource)
	testify.Equal(t, uint64(60), ttl)
}

func TestRunnerDistributedTriggerDeduplication(t *testing.T) {
	limiter := &observedLimiter{
		TriggerLimiter: newLocalLimiter(),
		both:           make(chan struct{}),
	}
	var runs atomic.Int32
	var lockCalls atomic.Int32
	var releases atomic.Int32
	finished := make(chan struct{}, 2)
	newDistributedRunner := func() *Runner {
		runner := NewRunner(WithLimiter(limiter))
		runner.locker = testLocker{tryLock: func(string, uint64) (Releaser, bool, error) {
			lockCalls.Add(1)
			return testReleaser{calls: &releases}, true, nil
		}}
		err := runner.Register(Job{
			Name:        "shared-trigger",
			Cron:        "@hourly",
			RunOnStart:  true,
			Distributed: true,
			LockTTL:     60,
			Run: func(context.Context) error {
				runs.Add(1)
				finished <- struct{}{}
				return nil
			},
		})
		testify.NoError(t, err)
		return runner
	}
	runnerA := newDistributedRunner()
	runnerB := newDistributedRunner()
	testify.NoError(t, runnerA.Start(context.Background()))
	testify.NoError(t, runnerB.Start(context.Background()))
	waitForSignal(t, limiter.both)
	waitForSignal(t, finished)
	stopRunner(t, runnerA)
	stopRunner(t, runnerB)

	testify.Equal(t, int32(2), limiter.calls.Load())
	testify.Equal(t, int64(time.Hour), limiter.lastPeriod.Load())
	testify.Equal(t, int32(1), runs.Load())
	testify.Equal(t, int32(1), lockCalls.Load())
	testify.Equal(t, int32(1), releases.Load())
}

func TestRunnerStopTimeout(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	runner := NewRunner()
	err := runner.Register(Job{
		Name:       "stop-timeout",
		Cron:       "@hourly",
		RunOnStart: true,
		Run: func(context.Context) error {
			close(started)
			<-release
			return nil
		},
	})
	testify.NoError(t, err)
	testify.NoError(t, runner.Start(context.Background()))
	waitForSignal(t, started)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	testify.ErrorIs(t, runner.Stop(ctx), context.DeadlineExceeded)
	close(release)
	stopRunner(t, runner)
}

func TestNewJobOptions(t *testing.T) {
	run := func(context.Context) error { return nil }
	retry := RetryPolicy{MaxAttempts: 3, Backoff: time.Second, MaxBackoff: time.Minute}
	job := NewJob(
		"options",
		"@hourly",
		run,
		WithTimeout(30*time.Second),
		WithRunOnStart(),
		WithOverlap(OverlapAllow),
		WithRetry(retry),
		WithDistributed(300),
	)
	testify.Equal(t, "options", job.Name)
	testify.Equal(t, "@hourly", job.Cron)
	testify.Equal(t, 30*time.Second, job.Timeout)
	testify.True(t, job.RunOnStart)
	testify.Equal(t, OverlapAllow, job.Overlap)
	testify.Equal(t, retry, job.Retry)
	testify.True(t, job.Distributed)
	testify.Equal(t, uint64(300), job.LockTTL)
	testify.NoError(t, job.Run(context.Background()))

	defaultJob := NewJob("default", "@daily", run)
	testify.Equal(t, OverlapSkip, defaultJob.Overlap)
	testify.False(t, defaultJob.RunOnStart)
	testify.False(t, defaultJob.Distributed)
}

func TestRunnerCronSchedule(t *testing.T) {
	runner := NewRunner()
	err := runner.Register(Job{
		Name: "cron-timezone",
		Cron: "CRON_TZ=UTC 0 2 * * *",
		Run:  func(context.Context) error { return nil },
	})
	testify.NoError(t, err)
	from := time.Date(2026, time.December, 11, 1, 30, 0, 0, time.UTC)
	next := runner.jobs[0].schedule.Next(from)
	testify.Equal(t, time.Date(2026, time.December, 11, 2, 0, 0, 0, time.UTC), next)

	testify.Error(t, runner.Register(Job{
		Name: "invalid-cron",
		Cron: "invalid",
		Run:  func(context.Context) error { return nil },
	}))
	testify.Error(t, runner.Register(Job{
		Name: "impossible-cron",
		Cron: "0 0 30 2 *",
		Run:  func(context.Context) error { return nil },
	}))
}

func TestLocalLimiterPeriod(t *testing.T) {
	limiter := newLocalLimiter()
	allowed, err := limiter.Allow(context.Background(), "job", time.Hour)
	testify.NoError(t, err)
	testify.True(t, allowed)
	allowed, err = limiter.Allow(context.Background(), "job", time.Hour)
	testify.NoError(t, err)
	testify.False(t, allowed)
	allowed, err = limiter.Allow(context.Background(), "other-job", time.Hour)
	testify.NoError(t, err)
	testify.True(t, allowed)
	allowed, err = limiter.Allow(context.Background(), "invalid", 0)
	testify.Error(t, err)
	testify.False(t, allowed)
}

func TestRunnerRegistrationValidation(t *testing.T) {
	runner := NewRunner()
	testify.Error(t, runner.Register(Job{}))
	job := Job{
		Name: "duplicate",
		Cron: "@hourly",
		Run:  func(context.Context) error { return nil },
	}
	testify.NoError(t, runner.Register(job))
	testify.Error(t, runner.Register(job))
	testify.Error(t, runner.Register(Job{
		Name:        "invalid-lock",
		Cron:        "@hourly",
		Timeout:     time.Second,
		Distributed: true,
		LockTTL:     1,
		Run:         func(context.Context) error { return nil },
	}))
	testify.NoError(t, runner.Start(context.Background()))
	testify.Error(t, runner.Register(Job{
		Name: "late",
		Cron: "@hourly",
		Run:  func(context.Context) error { return nil },
	}))
	testify.Error(t, runner.Start(context.Background()))
	stopRunner(t, runner)
}
