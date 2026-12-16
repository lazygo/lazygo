package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/lazygo/lazygo/cron"
	"github.com/lazygo/lazygo/examples/config"
	"github.com/lazygo/lazygo/examples/framework"
	cacheModel "github.com/lazygo/lazygo/examples/model/cache"
	"github.com/lazygo/lazygo/examples/router"
	"github.com/lazygo/lazygo/locker"
	"github.com/lazygo/lazygo/server"
	"github.com/lazygo/pkg/logger"
)

func main() {

	fmt.Println("Version:", framework.Version)
	fmt.Println("BuildID:", framework.BuildID)
	ptrConfigPath := flag.String("c", "./config.toml", "config path")
	flag.Parse()

	err := config.Init(*ptrConfigPath)
	if err != nil {
		log.Fatalf("[msg: load config file error] [err: %v]", err)
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := logger.Close(closeCtx); err != nil {
			log.Printf("close logger: %v", err)
		}
	}()

	app := framework.Server()
	app.Debug = config.ServerConfig.Debug

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	lockerInstance, err := locker.Instance(locker.DefaultName())
	if err != nil {
		log.Fatalf("[msg: get locker error] [err: %v]", err)
	}

	fmt.Println("Listen " + config.ServerConfig.Addr)
	app = router.Attach(app).EnableCronJobs(
		server.WithCronOutput(os.Stdout),
		server.WithCronRunnerOptions(
			cron.WithLimiter(cacheModel.NewTickerCache(nil)),
			cron.WithLocker(lockerInstance),
		),
	)
	if err := app.Start(ctx, config.ServerConfig.Addr); err != nil {
		log.Printf("[msg: application stopped with error] [err: %v]", err)
	}
}
