package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Archive-At-Home/archive-at-home/node/internal/config"
	"github.com/Archive-At-Home/archive-at-home/node/internal/database"
	"github.com/Archive-At-Home/archive-at-home/node/internal/ehentai"
	"github.com/Archive-At-Home/archive-at-home/node/internal/node"
	"github.com/Archive-At-Home/archive-at-home/node/internal/version"
)

func printMountGuide(targetPath string, created bool, reason string) {
	log.Printf("==================================================================")
	if created {
		log.Printf("[首次启动] 已自动生成配置文件模板：%s", targetPath)
	} else {
		log.Printf("[等待配置] 当前配置尚未就绪：%s", reason)
	}
	log.Printf("")
	log.Printf("推荐部署方式（爱快 / 群晖 / 飞牛 / 1Panel / Docker）：")
	log.Printf("  1. 目录挂载（最推荐）：将宿主机目录映射到容器 /data")
	log.Printf("     → 配置文件 /data/config.yaml 与数据库 /data/db.db 均持久化在同一目录")
	log.Printf("  2. 单文件挂载：将宿主机 config.yaml 映射到容器 /config.yaml（或目录映射到 /config）")
	log.Printf("  3. 纯环境变量（免配置文件）：直接设置 AAH_NODE_ID、AAH_NODE_SIGNATURE、AAH_EHENTAI_COOKIE")
	log.Printf("")
	log.Printf("请编辑 %s 填入 node.id、node.signature 与 ehentai.cookie，保存后每 10 秒自动重试启动（无需反复崩溃重启）。", targetPath)
	log.Printf("==================================================================")
}

func loadConfigOrWait(explicitPath string, sigChan <-chan os.Signal) (*config.Config, bool) {
	lastMsg := ""
	for {
		if explicitPath == "" && config.HasEnvConfig() {
			cfg, err := config.LoadFromEnv()
			if err == nil {
				log.Printf("Loaded configuration from environment variables (AAH_*)")
				return cfg, true
			}
			msg := err.Error()
			if msg != lastMsg {
				log.Printf("Failed to load config from AAH_* env vars: %v", err)
				lastMsg = msg
			}
		} else {
			resolved, created, err := config.ResolveOrInit(explicitPath)
			if err != nil {
				msg := err.Error()
				if msg != lastMsg {
					printMountGuide(resolved, false, msg)
					lastMsg = msg
				}
			} else if created {
				printMountGuide(resolved, true, "")
				lastMsg = "created:" + resolved
			} else {
				cfg, loadErr := config.Load(resolved)
				if loadErr == nil {
					log.Printf("Loaded config from %s", resolved)
					return cfg, true
				}
				msg := loadErr.Error()
				if msg != lastMsg {
					if errors.Is(loadErr, config.ErrConfigNeedsSetup) {
						printMountGuide(resolved, false, msg)
					} else {
						log.Printf("Invalid config (%s): %v — fix and save the file, retrying every 10s...", resolved, loadErr)
					}
					lastMsg = msg
				}
			}
		}

		select {
		case <-sigChan:
			log.Printf("Received shutdown signal while waiting for configuration, exiting.")
			return nil, false
		case <-time.After(10 * time.Second):
		}
	}
}

func main() {
	configPath := flag.String("config", "", "path to config file (default: auto-search config.yaml, /data/config.yaml, /config/config.yaml)")
	flag.Parse()

	// Catch termination signals early so container stops cleanly even while waiting for initial config
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	// Load configuration (or generate starter template and wait cleanly without crash-looping)
	cfg, ok := loadConfigOrWait(*configPath, sigChan)
	if !ok {
		return
	}

	log.Printf("Starting Archive-at-Home node %s (version %s)", cfg.Node.ID, version.Version)
	log.Printf("Connecting to server: %s", cfg.Server.URL)

	// Initialize database
	db, err := database.NewDB(cfg.Database.Path)
	if err != nil {
		log.Fatalf("Failed to init database: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			log.Printf("Failed to close database: %v", err)
		}
	}()

	// Load persisted runtime overrides from /data/node_overrides.json (if remote control was used previously)
	effectiveCookie := cfg.EHentai.Cookie
	effectiveMaxGP := cfg.EHentai.MaxGPCost
	effectiveWillingness := cfg.Task.GPCostWillingness
	initialPaused := false
	initialFreeOnly := false

	savedOv, ovErr := config.LoadOverrides(cfg.Database.Path)
	if ovErr != nil {
		log.Printf("Warning: failed to load persisted runtime overrides: %v", ovErr)
	} else if savedOv != nil && cfg.RemoteControl.Enabled {
		log.Printf("Loaded persisted runtime overrides from %s", config.OverridesPath(cfg.Database.Path))
		if savedOv.MaxGPCost != nil && *savedOv.MaxGPCost >= -1 {
			effectiveMaxGP = *savedOv.MaxGPCost
		}
		if savedOv.GPCostWillingness != nil && *savedOv.GPCostWillingness >= 1 && *savedOv.GPCostWillingness <= 5 {
			effectiveWillingness = *savedOv.GPCostWillingness
		}
		if savedOv.Paused != nil {
			initialPaused = *savedOv.Paused
		}
		if savedOv.FreeQuotaOnly != nil {
			initialFreeOnly = *savedOv.FreeQuotaOnly
		}
		if savedOv.Cookie != nil && *savedOv.Cookie != "" && cfg.RemoteControl.AllowCookieUpdate {
			effectiveCookie = *savedOv.Cookie
		}
	}

	// Create EHentai client (with optional dedicated E-Hentai proxy)
	ehClient, err := ehentai.NewClientWithProxy(
		effectiveCookie,
		effectiveMaxGP,
		cfg.EHentai.Proxy,
		db,
	)
	if err != nil {
		log.Fatalf("Failed to create EHentai client: %v", err)
	}

	// Create node
	n := node.NewNodeWithRemoteControl(
		cfg.Node.ID,
		cfg.Node.Signature,
		cfg.Server.URL,
		ehClient,
		db,
		effectiveMaxGP,
		effectiveWillingness,
		node.RemoteControlOptions{
			Enabled:           cfg.RemoteControl.Enabled,
			RequireSignature:  cfg.RemoteControlRequiresSignature(),
			Secret:            cfg.RemoteControl.Secret,
			AllowCookieUpdate: cfg.RemoteControl.AllowCookieUpdate,
			DBPath:            cfg.Database.Path,
			InitialPaused:     initialPaused,
			InitialFreeOnly:   initialFreeOnly,
		},
	)
	n.SetInitialOverrides(savedOv)
	if cfg.RemoteControl.Enabled {
		mode := "account-bound (passwordless)"
		if cfg.RemoteControlRequiresSignature() {
			mode = "zero-trust HMAC-signed"
		}
		log.Printf("Owner remote control ENABLED (mode=%s, allow_cookie_update=%v)", mode, cfg.RemoteControl.AllowCookieUpdate)
	}

	// Start node
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Check for updates in the background
	version.StartUpdateCheck(ctx)

	// Determine dashboard address
	dashboardAddr := ""
	if cfg.Dashboard.Enabled {
		dashboardAddr = cfg.Dashboard.Address
		log.Printf("Dashboard enabled on %s", dashboardAddr)
	}

	if err := n.Start(ctx, dashboardAddr); err != nil {
		log.Fatalf("Failed to start node: %v", err)
	}

	log.Printf("Node started successfully")

	select {
	case <-sigChan:
		log.Printf("Shutting down...")
	case <-n.FatalCh:
		log.Printf("[node] exhentai access revoked, shutting down...")
	}

	cancel()
	if err := n.Stop(); err != nil {
		log.Printf("Error during shutdown: %v", err)
	}

	log.Printf("Node stopped")
}
