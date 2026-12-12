package server

import (
	"bytes"
	stdContext "context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/lazygo/lazygo/cron"
)

const cronShutdownTimeout = 10 * time.Second

// CronOption 配置Server持有的Cron任务、Runner依赖和执行输出。
type CronOption func(*cronConfig)

type cronConfig struct {
	runnerOptions []cron.RunnerOption
	output        io.Writer
}

type cronTask struct {
	name       string
	spec       string
	handler    HandlerFunc
	middleware []MiddlewareFunc
	options    []cron.JobOption
}

type cronManager struct {
	enabled  bool
	config   cronConfig
	tasks    []*cronTask
	runner   *cron.Runner
	err      error
	outputMu sync.Mutex
}

// WithCronRunnerOptions 向Cron Runner传递限流器、执行锁等底层选项。
func WithCronRunnerOptions(options ...cron.RunnerOption) CronOption {
	return func(config *cronConfig) {
		config.runnerOptions = append(config.runnerOptions, options...)
	}
}

// WithCronOutput 设置Cron执行Context的输出目标，nil表示丢弃输出。
func WithCronOutput(output io.Writer) CronOption {
	return func(config *cronConfig) {
		config.output = output
	}
}

// Cron 在根命名空间注册Handler任务，不加入HTTP路由。
func (s *Server) Cron(name, spec string, handler HandlerFunc, options ...cron.JobOption) {
	newGroup("", s).Cron(name, spec, handler, options...)
}

// EnableCronJobs 启用Cron并保存配置，实际任务在Start时统一校验和注册。
// 重复启用或Start前发生的配置错误都会由Start返回。
func (s *Server) EnableCronJobs(options ...CronOption) *Server {
	if s.cronManager.enabled {
		s.cronManager.err = errors.New("cron jobs already enabled")
		return s
	}
	s.cronManager.enabled = true
	for _, option := range options {
		option(&s.cronManager.config)
	}
	if s.cronManager.config.output == nil {
		s.cronManager.config.output = io.Discard
	}
	return s
}

// addCron 将Group命名空间和中间件绑定到任务，注册过程不修改HTTP路由表。
func (s *Server) addCron(task *cronTask) {
	if s.cronManager.runner != nil {
		s.cronManager.err = errors.New("cannot register cron task after start")
		return
	}
	if task.handler == nil {
		s.cronManager.err = fmt.Errorf("cron task %s: handler is required", task.name)
		return
	}
	s.cronManager.tasks = append(s.cronManager.tasks, task)
}

// StartCron 仅校验并启动Cron任务，不启动HTTP服务。
func (s *Server) StartCron(ctx stdContext.Context) error {
	return s.startCron(ctx)
}

// startCron 在HTTP监听前编译全部任务并启动Runner。
func (s *Server) startCron(ctx stdContext.Context) error {
	if !s.cronManager.enabled {
		return nil
	}
	if s.cronManager.err != nil {
		return s.cronManager.err
	}
	if s.cronManager.runner == nil {
		s.cronManager.runner = cron.NewRunner(s.cronManager.config.runnerOptions...)
		if err := s.registerCronJobs(s.cronManager); err != nil {
			s.cronManager.err = err
			return err
		}
	}
	return s.cronManager.runner.Start(ctx)
}

// registerCronJobs 将Server和Group Handler任务注册到同一个Runner。
func (s *Server) registerCronJobs(manager *cronManager) error {
	for _, task := range manager.tasks {
		job := cron.NewJob(task.name, task.spec, func(ctx stdContext.Context) error {
			return s.runCronTask(ctx, manager, task)
		}, task.options...)
		if err := manager.runner.Register(job); err != nil {
			return err
		}
	}
	return nil
}

// runCronTask 按Pre、Use、Group顺序应用中间件，不经过HTTP路由和错误渲染。
func (s *Server) runCronTask(ctx stdContext.Context, manager *cronManager, task *cronTask) error {
	executionCtx, output := s.newCronContext(ctx, task.name)
	handler := applyMiddleware(task.handler, task.middleware...)
	handler = applyMiddleware(handler, s.middleware...)
	handler = applyMiddleware(handler, s.premiddleware...)
	err := handler(executionCtx)
	return errors.Join(err, manager.flushOutput(output))
}

// newCronContext 为单次任务尝试创建独立Context，并写入Cron元数据。
func (s *Server) newCronContext(ctx stdContext.Context, name string) (Context, *bytes.Buffer) {
	output := &bytes.Buffer{}
	executionCtx := s.NewIOWriterContext(ctx, output)
	executionCtx.Request().Method = MethodCron
	executionCtx.c().path = name
	executionCtx.WithValue("cron.job", name)
	return executionCtx, output
}

// flushOutput 串行写出单次执行结果，避免并发任务交错写同一个writer。
func (s *cronManager) flushOutput(output *bytes.Buffer) error {
	if output.Len() == 0 || s.config.output == nil {
		return nil
	}
	s.outputMu.Lock()
	defer s.outputMu.Unlock()
	_, err := s.config.output.Write(output.Bytes())
	return err
}

// StopCron 仅停止Cron调度和运行中的任务，不影响HTTP服务。
func (s *Server) StopCron(ctx stdContext.Context) error {
	return s.stopCron(ctx)
}

// stopCron 停止调度并等待任务退出或ctx超时；未启用或未启动Cron时直接返回nil。
func (s *Server) stopCron(ctx stdContext.Context) error {
	if s.cronManager.runner == nil {
		return nil
	}
	return s.cronManager.runner.Stop(ctx)
}
