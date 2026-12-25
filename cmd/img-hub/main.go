package main

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"img-hub/internal/imagehub"
	"img-hub/internal/imagehub/web"
)

func main() {
	cfg, err := imagehub.LoadConfig()
	if err != nil {
		log.Fatalf("配置错误: %v", err)
	}
	svc, err := imagehub.NewService(cfg)
	if err != nil {
		log.Fatalf("初始化数据库失败: %v", err)
	}
	if cfg.MaxBytes > imagehub.JSDelivrMaxFileBytes {
		log.Printf("警告: IMG_HUB_MAX_BYTES=%d 超过 jsDelivr 单文件上限 %d，超限图片将无法通过 CDN 访问",
			cfg.MaxBytes, imagehub.JSDelivrMaxFileBytes)
	}

	accounts, _ := svc.ListAccounts(context.Background())
	repos, _ := svc.ListRepositories(context.Background())

	r := gin.New()
	r.Use(gin.Recovery())
	// SetHTMLTemplate 必须在任何路由注册前调用，避免 Gin 的线程安全警告。
	web.Mount(r, svc, cfg)
	svc.MountMCP(r)
	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status":       "ok",
			"accounts":     len(accounts),
			"repositories": len(repos),
			"db":           cfg.DBPath,
		})
	})

	server := &http.Server{
		Addr:              cfg.Addr,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
	}
	envFile, _ := imagehub.LoadDotEnv()
	log.Printf("img-hub 已启动: Web=/ MCP=%s accounts=%d repos=%d db=%s maxBytes=%d proxy=%s envFile=%s",
		cfg.MCPPath, len(accounts), len(repos), cfg.DBPath, cfg.MaxBytes,
		imagehub.ProxySummary(cfg.ProxyURL), envFile)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("服务退出: %v", err)
	}
}
