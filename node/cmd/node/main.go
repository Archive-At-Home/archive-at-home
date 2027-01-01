package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/Archive-At-Home/archive-at-home/node/internal/config"
	"github.com/Archive-At-Home/archive-at-home/node/internal/database"
	"github.com/Archive-At-Home/archive-at-home/node/internal/ehentai"
	"github.com/Archive-At-Home/archive-at-home/node/internal/node"
	"github.com/Archive-At-Home/archive-at-home/node/internal/version"
)

func main() {
	configPath := flag.String("config", "config.yaml", "path to config file")
	flag.Parse()

	// Load configuration
	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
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

	// Create EHentai client
	ehClient, err := ehentai.NewClient(
		effectiveCookie,
		effectiveMaxGP,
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
			Secret:            cfg.RemoteControl.Secret,
			AllowCookieUpdate: cfg.RemoteControl.AllowCookieUpdate,
			DBPath:            cfg.Database.Path,
			InitialPaused:     initialPaused,
			InitialFreeOnly:   initialFreeOnly,
		},
	)
	n.SetInitialOverrides(savedOv)
	if cfg.RemoteControl.Enabled {
		log.Printf("Zero-trust owner remote control ENABLED (allow_cookie_update=%v)", cfg.RemoteControl.AllowCookieUpdate)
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

	// Wait for interrupt signal
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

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
