package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/Caigoh/IPTV-API-GO/internal/app"
	_ "github.com/Caigoh/IPTV-API-GO/internal/certpool"
	"github.com/Caigoh/IPTV-API-GO/internal/config"
	"github.com/Caigoh/IPTV-API-GO/internal/panel"
)

func main() {
	defaultWork := config.EnvOr("APP_WORKDIR", "/iptv-go")
	work := flag.String("workdir", defaultWork, "工作目录，包含 config/ 和 output/")
	flag.Parse()

	a, err := app.New(*work)
	if err != nil {
		log.Fatalf("初始化失败: %v", err)
	}
	srv, err := panel.New(a)
	if err != nil {
		log.Fatalf("初始化面板失败: %v", err)
	}
	port := config.EnvOr("PORT", strconv.Itoa(a.Config().Int("service_port")))
	if port == "" || port == "0" {
		port = "8080"
	}
	addr := config.EnvOr("HTTP_ADDR", ":"+port)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	a.Start(ctx)

	hs := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	go func() {
		log.Printf("IPTV-Go v%s 启动：工作目录 %s，监听 %s", app.Version, a.WorkDir, addr)
		if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("HTTP 服务异常: %v", err)
			stop()
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = hs.Shutdown(shutdownCtx)
	fmt.Println("已退出")
	_ = os.Stdout.Sync()
}
