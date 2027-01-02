package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Archive-At-Home/archive-at-home/node/internal/config"
	"github.com/Archive-At-Home/archive-at-home/node/internal/dashboard"
	"github.com/Archive-At-Home/archive-at-home/node/internal/database"
	"github.com/Archive-At-Home/archive-at-home/node/internal/ehentai"
	"github.com/Archive-At-Home/archive-at-home/node/internal/model"
	"github.com/Archive-At-Home/archive-at-home/node/internal/ws"
)

const (
	// Task queue buffer size
	TaskQueueSize = 10

	// Number of concurrent task processors
	WorkerCount = 5

	// Status refresh interval
	StatusRefreshInterval = 5 * time.Minute

	// Anti-replay timestamp tolerance for signed remote config commands
	remoteConfigMaxSkew = 5 * time.Minute
)

var (
	sampleURLPattern  = regexp.MustCompile(`(?i)^https://e[-x]hentai\.org/s/[0-9a-f]{10}/\d+-\d+/?$`)
	galleryURLPattern = regexp.MustCompile(`(?i)https://e[-x]hentai\.org/g/(\d+)/([0-9a-f]{10})`)
	sampleImgPattern  = regexp.MustCompile(`(?i)id="img"[^>]*\ssrc="([^"]+)"`)
)

// RemoteControlOptions configures remote parameter updates from the node owner.
type RemoteControlOptions struct {
	Enabled           bool
	RequireSignature  bool
	Secret            string
	AllowCookieUpdate bool
	DBPath            string
	InitialPaused     bool
	InitialFreeOnly   bool
}

// Node represents a worker node
type Node struct {
	nodeID    string
	signature string
	serverURL string
	ehClient  *ehentai.Client
	db        *database.DB
	wsClient  *ws.Client
	taskQueue chan *model.TaskAssignment
	wg        sync.WaitGroup
	dashboard *dashboard.Dashboard

	cfgMu                sync.RWMutex
	gpCostWillingness    int  // Contributor-defined willingness to spend GP (1-5)
	paused               bool // Owner-controlled pause switch
	freeQuotaOnly        bool // Owner-controlled free-quota-only switch
	remoteControlEnabled          bool
	remoteControlRequireSignature bool
	remoteControlSecret           string
	allowCookieUpdate             bool
	dbPath               string
	persistedOverrides   config.RuntimeOverrides

	replayMu       sync.Mutex
	seenRequestIDs map[string]time.Time

	FatalCh chan struct{} // Closed when a fatal error (e.g. igneous revoked) occurs
}

// NewNode creates a new worker node
func NewNode(nodeID, signature, serverURL string, ehClient *ehentai.Client, db *database.DB, maxGPCost, gpCostWillingness int) *Node {
	return NewNodeWithRemoteControl(nodeID, signature, serverURL, ehClient, db, maxGPCost, gpCostWillingness, RemoteControlOptions{})
}

// NewNodeWithRemoteControl creates a worker node with optional zero-trust remote control.
func NewNodeWithRemoteControl(
	nodeID, signature, serverURL string,
	ehClient *ehentai.Client,
	db *database.DB,
	maxGPCost, gpCostWillingness int,
	rc RemoteControlOptions,
) *Node {
	return &Node{
		nodeID:               nodeID,
		signature:            signature,
		serverURL:            serverURL,
		ehClient:             ehClient,
		db:                   db,
		taskQueue:            make(chan *model.TaskAssignment, TaskQueueSize),
		dashboard:            dashboard.NewDashboard(nodeID, serverURL, maxGPCost),
		gpCostWillingness:    gpCostWillingness,
		paused:               rc.InitialPaused,
		freeQuotaOnly:        rc.InitialFreeOnly,
		remoteControlEnabled:          rc.Enabled && (!rc.RequireSignature || strings.TrimSpace(rc.Secret) != ""),
		remoteControlRequireSignature: rc.RequireSignature,
		remoteControlSecret:           strings.TrimSpace(rc.Secret),
		allowCookieUpdate:             rc.AllowCookieUpdate,
		dbPath:               rc.DBPath,
		seenRequestIDs:       make(map[string]time.Time),
		FatalCh:              make(chan struct{}),
	}
}

// SetInitialOverrides seeds the in-memory persisted override struct so partial updates preserve previous fields.
func (n *Node) SetInitialOverrides(ov *config.RuntimeOverrides) {
	if ov == nil {
		return
	}
	n.cfgMu.Lock()
	n.persistedOverrides = *ov
	n.cfgMu.Unlock()
}

// Start connects to the server and starts processing tasks
func (n *Node) Start(ctx context.Context, dashboardAddr string) error {
	// Create WebSocket client with the lifecycle context
	n.wsClient = ws.NewClient(ctx, n.serverURL, n.nodeID, n.signature, n)

	// Setup dashboard callbacks
	n.dashboard.Configure(
		n.wsClient.Reconnect,
		func() error { return n.refreshAndLogStatus("manual") },
		n.db.GetAggregateStats,
		n.ehClient.GetStatus,
	)

	// Start dashboard server if enabled
	if dashboardAddr != "" {
		n.wg.Add(1)
		go func() {
			defer n.wg.Done()
			if err := n.dashboard.ServeHTTP(ctx, dashboardAddr); err != nil {
				log.Printf("[node] dashboard server error: %v", err)
			}
		}()
	}

	// Connect to WebSocket server
	if err := n.wsClient.Connect(); err != nil {
		return fmt.Errorf("websocket connect failed: %w", err)
	}

	// Start periodic status refresh (every 5 minutes)
	n.wg.Add(1)
	go n.statusRefreshLoop(ctx)

	// Start task processor workers
	for range WorkerCount {
		n.wg.Add(1)
		go n.taskProcessor(ctx)
	}

	// Initial status refresh
	n.refreshAndLogStatus("initial")

	return nil
}

// Stop gracefully shuts down the node
func (n *Node) Stop() error {
	close(n.taskQueue)
	n.wg.Wait()
	return n.wsClient.Close()
}

// ─────────────────────────────────────────────
// WebSocket Message Handlers (implements ws.MessageHandler)
// ─────────────────────────────────────────────

// OnTaskAssignment handles direct task assignment from server.
func (n *Node) OnTaskAssignment(ctx context.Context, task *model.TaskAssignment) {
	n.logf("task assigned: trace=%s, gallery=%s", task.TraceID, task.GalleryID)

	// Queue the task for async processing
	select {
	case n.taskQueue <- task:
	default:
		n.logf("task queue full, dropping task %s", task.TraceID)
	}
}

// OnGDataQuery handles a lightweight public E-Hentai gdata metadata query
// used by the server as a failover when its primary gdata proxy is unavailable.
// Uses a cookie-free public HTTP request (does not consume node GP or cookies).
func (n *Node) OnGDataQuery(ctx context.Context, q *model.GDataQuery) {
	res := &model.GDataResult{
		RequestID: q.RequestID,
		NodeID:    n.nodeID,
	}
	send := func() {
		if err := n.wsClient.SendGDataResult(res); err != nil {
			n.logf("failed to send GDATA_RESULT req=%s: %v", q.RequestID, err)
		}
	}

	gid, err := strconv.Atoi(q.GalleryID)
	if err != nil || gid <= 0 {
		res.Error = "invalid gallery id"
		send()
		return
	}

	payload, _ := json.Marshal(map[string]any{
		"method":    "gdata",
		"gidlist":   [][]any{{gid, q.GalleryKey}},
		"namespace": 1,
	})

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, "https://api.e-hentai.org/api.php", bytes.NewReader(payload))
	if err != nil {
		res.Error = err.Error()
		send()
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")

	client := n.ehClient.NewPublicHTTPClient(10 * time.Second)
	resp, err := client.Do(httpReq)
	if err != nil {
		res.Error = fmt.Sprintf("http request failed: %v", err)
		send()
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		res.Error = fmt.Sprintf("api status code: %d", resp.StatusCode)
		send()
		return
	}

	var parsed struct {
		Gmetadata []struct {
			Posted   string `json:"posted"`
			Filesize int64  `json:"filesize"`
			Error    string `json:"error"`
		} `json:"gmetadata"`
		Error string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		res.Error = fmt.Sprintf("decode json failed: %v", err)
		send()
		return
	}
	if parsed.Error != "" {
		res.Error = fmt.Sprintf("api returned error: %s", parsed.Error)
		send()
		return
	}
	if len(parsed.Gmetadata) == 0 {
		res.Error = "api returned error: empty metadata"
		send()
		return
	}
	meta := parsed.Gmetadata[0]
	if meta.Error != "" {
		res.Error = fmt.Sprintf("api returned error: %s", meta.Error)
		send()
		return
	}
	postedUnix, err := strconv.ParseInt(meta.Posted, 10, 64)
	if err != nil || postedUnix <= 0 {
		res.Error = fmt.Sprintf("invalid posted timestamp: %s", meta.Posted)
		send()
		return
	}

	res.Success = true
	res.Posted = postedUnix
	res.Filesize = meta.Filesize
	send()
}

// OnSampleQuery fetches ONLY the lightweight public /s/ HTML text (~4 KB) using a cookie-free
// HTTP client (inheriting ehentai.proxy if configured) and extracts gallery link + image URL.
// It NEVER downloads or uploads any image bytes, keeping node bandwidth usage near zero.
func (n *Node) OnSampleQuery(ctx context.Context, q *model.SampleQuery) {
	res := &model.SampleResult{
		RequestID: q.RequestID,
		NodeID:    n.nodeID,
	}
	send := func() {
		if err := n.wsClient.SendSampleResult(res); err != nil {
			n.logf("failed to send SAMPLE_RESULT req=%s: %v", q.RequestID, err)
		}
	}

	rawURL := strings.TrimSpace(q.SampleURL)
	if !sampleURLPattern.MatchString(rawURL) {
		res.Error = "invalid sample url"
		send()
		return
	}
	targetURL := strings.Replace(rawURL, "exhentai.org", "e-hentai.org", 1)

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		res.Error = err.Error()
		send()
		return
	}
	httpReq.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36")
	httpReq.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")

	client := n.ehClient.NewPublicHTTPClient(8 * time.Second)
	resp, err := client.Do(httpReq)
	if err != nil {
		res.Error = fmt.Sprintf("http request failed: %v", err)
		send()
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		res.Error = fmt.Sprintf("sample page status code: %d", resp.StatusCode)
		send()
		return
	}

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		res.Error = fmt.Sprintf("read body failed: %v", err)
		send()
		return
	}
	page := string(bodyBytes)

	gm := galleryURLPattern.FindStringSubmatch(page)
	if len(gm) < 3 {
		if strings.Contains(strings.ToLower(page), "invalid page") {
			res.Error = "invalid page"
		} else {
			res.Error = "gallery link not found in sample page"
		}
		send()
		return
	}

	res.Success = true
	res.GalleryID = gm[1]
	res.GalleryKey = gm[2]
	res.GalleryURL = fmt.Sprintf("https://e-hentai.org/g/%s/%s/", gm[1], gm[2])
	if im := sampleImgPattern.FindStringSubmatch(page); len(im) >= 2 {
		res.ImgURL = html.UnescapeString(strings.TrimSpace(im[1]))
	}
	send()
}

// OnNodeConfigUpdate verifies an owner-signed NODE_CONFIG_UPDATE with local remote_control.secret
// and hot-applies permitted runtime parameter changes.
func (n *Node) OnNodeConfigUpdate(ctx context.Context, upd *model.NodeConfigUpdate) {
	ack := &model.NodeConfigAck{
		RequestID: upd.RequestID,
		NodeID:    n.nodeID,
	}

	replyErr := func(msg string) {
		ack.Success = false
		ack.Error = msg
		n.logf("rejected remote config update req=%s: %s", upd.RequestID, msg)
		if err := n.wsClient.SendNodeConfigAck(ack); err != nil {
			n.logf("failed to send NODE_CONFIG_ACK: %v", err)
		}
	}

	n.cfgMu.RLock()
	enabled := n.remoteControlEnabled
	requireSig := n.remoteControlRequireSignature
	secret := n.remoteControlSecret
	allowCookie := n.allowCookieUpdate
	n.cfgMu.RUnlock()

	if !enabled {
		replyErr("remote control is disabled on this node (set remote_control.enabled: true in config.yaml)")
		return
	}
	if requireSig && secret == "" {
		replyErr("remote control requires HMAC signature but remote_control.secret is empty")
		return
	}
	if upd.RequestID == "" {
		replyErr("missing request_id")
		return
	}
	if upd.NodeID != "" && upd.NodeID != n.nodeID {
		replyErr("node_id mismatch")
		return
	}
	upd.NodeID = n.nodeID

	// Anti-replay: timestamp window check
	now := time.Now()
	diff := now.Sub(time.Unix(upd.Timestamp, 0))
	if diff < -remoteConfigMaxSkew || diff > remoteConfigMaxSkew {
		replyErr("request timestamp expired or skewed (>5m)")
		return
	}

	// Cryptographic zero-trust verification when require_signature is enabled
	if requireSig && !model.VerifyConfigUpdateSignature(secret, upd) {
		replyErr("invalid owner HMAC signature — rejected locally by node")
		return
	}

	// Anti-replay: request_id deduplication
	n.replayMu.Lock()
	cutoff := now.Add(-10 * time.Minute)
	for id, ts := range n.seenRequestIDs {
		if ts.Before(cutoff) {
			delete(n.seenRequestIDs, id)
		}
	}
	if _, exists := n.seenRequestIDs[upd.RequestID]; exists {
		n.replayMu.Unlock()
		replyErr("replayed request_id")
		return
	}
	n.seenRequestIDs[upd.RequestID] = now
	n.replayMu.Unlock()

	// Validate parameter bounds before mutating anything
	if upd.GPCostWillingness != nil && (*upd.GPCostWillingness < 1 || *upd.GPCostWillingness > 5) {
		replyErr("gp_cost_willingness must be between 1 and 5")
		return
	}
	if upd.MaxGPCost != nil && *upd.MaxGPCost < -1 {
		replyErr("max_gp_cost must be -1 (unlimited) or >= 0")
		return
	}
	if upd.Cookie != nil && *upd.Cookie != "" && !allowCookie {
		replyErr("remote cookie update is disabled on this node (set remote_control.allow_cookie_update: true in config.yaml to opt in)")
		return
	}

	// Apply cookie hot-swap first (validates against E-Hentai/ExHentai before saving)
	if upd.Cookie != nil && *upd.Cookie != "" {
		if err := n.ehClient.UpdateCookie(*upd.Cookie); err != nil {
			replyErr("cookie validation failed: " + err.Error())
			return
		}
		n.logf("remote config: hot-reloaded E-Hentai cookie (req=%s)", upd.RequestID)
	}

	n.cfgMu.Lock()
	if upd.Paused != nil {
		n.paused = *upd.Paused
		v := *upd.Paused
		n.persistedOverrides.Paused = &v
	}
	if upd.FreeQuotaOnly != nil {
		n.freeQuotaOnly = *upd.FreeQuotaOnly
		v := *upd.FreeQuotaOnly
		n.persistedOverrides.FreeQuotaOnly = &v
	}
	if upd.GPCostWillingness != nil {
		n.gpCostWillingness = *upd.GPCostWillingness
		v := *upd.GPCostWillingness
		n.persistedOverrides.GPCostWillingness = &v
	}
	if upd.MaxGPCost != nil {
		n.ehClient.SetMaxGPCost(*upd.MaxGPCost)
		n.dashboard.UpdateMaxGPCost(*upd.MaxGPCost)
		v := *upd.MaxGPCost
		n.persistedOverrides.MaxGPCost = &v
	}
	if upd.Cookie != nil && *upd.Cookie != "" {
		v := *upd.Cookie
		n.persistedOverrides.Cookie = &v
	}
	n.persistedOverrides.UpdatedAt = now.Unix()
	ovCopy := n.persistedOverrides
	dbPath := n.dbPath
	n.cfgMu.Unlock()

	persistNote := ""
	if dbPath != "" {
		if err := config.SaveOverrides(dbPath, &ovCopy); err != nil {
			n.logf("warning: failed to persist node_overrides.json: %v", err)
			persistNote = " (applied in memory; failed to persist to disk)"
		} else {
			persistNote = " (persisted to data/node_overrides.json)"
		}
	}

	// Refresh EH status immediately so max_gp_cost / cookie changes take effect right away
	_ = n.ehClient.RefreshStatus()
	st := n.buildNodeStatus()
	_ = n.wsClient.SendNodeStatusDetail(st)

	ack.Success = true
	ack.Message = "node configuration updated and verified locally" + persistNote
	ack.Status = &st
	n.logf("applied owner-signed remote config update req=%s (paused=%v, freeOnly=%v, willingness=%d, maxGP=%d)",
		upd.RequestID, st.Paused, st.FreeQuotaOnly, st.GPCostWillingness, n.ehClient.GetMaxGPCost())
	if err := n.wsClient.SendNodeConfigAck(ack); err != nil {
		n.logf("failed to send NODE_CONFIG_ACK: %v", err)
	}
}

// OnConnected handles WebSocket connection established
func (n *Node) OnConnected() {
	n.logf("connected to server")
	n.dashboard.UpdateConnectionStatus(true)
}

// OnDisconnected handles WebSocket disconnection
func (n *Node) OnDisconnected() {
	n.logf("disconnected from server")
	n.dashboard.UpdateConnectionStatus(false)
}

// ─────────────────────────────────────────────
// Task Processing
// ─────────────────────────────────────────────

func (n *Node) taskProcessor(ctx context.Context) {
	defer n.wg.Done()

	for {
		select {
		case <-ctx.Done():
			return

		case task, ok := <-n.taskQueue:
			if !ok {
				return
			}

			n.processTask(task)
		}
	}
}

func (n *Node) processTask(task *model.TaskAssignment) {
	n.cfgMu.RLock()
	isPaused := n.paused
	n.cfgMu.RUnlock()
	if isPaused {
		n.logf("node is paused by owner, declining task %s as retriable", task.TraceID)
		_ = n.wsClient.SendTaskResult(&model.TaskResult{
			TraceID:   task.TraceID,
			Success:   false,
			Retriable: true,
			Error:     "node is paused by owner",
		})
		return
	}

	n.logf("processing task %s (gallery=%s)", task.TraceID, task.GalleryID)

	// Download the archive
	archiveURL, actualGP, sizeMiB, err := n.ehClient.GetArchiveURL(task.GalleryID, task.GalleryKey)

	result := &model.TaskResult{
		TraceID:  task.TraceID,
		ActualGP: actualGP,
	}

	fatal := false
	if err != nil {
		n.logf("task %s failed: %v", task.TraceID, err)
		result.Success = false
		result.Error = err.Error()

		if errors.Is(err, ehentai.ErrCopyrightRestriction) {
			result.Retriable = false
		} else {
			result.Retriable = true
		}

		if errors.Is(err, ehentai.ErrIgneousRevoked) {
			fatal = true
		}
	} else {
		n.logf("task %s completed: archiveURL=%s, actualGP=%d, size=%.1fMiB",
			task.TraceID, archiveURL, actualGP, sizeMiB)
		result.Success = true
		result.ArchiveURL = archiveURL
	}

	if logErr := n.db.InsertParseLog(&database.ParseLog{
		ID:            task.TraceID,
		GID:           task.GalleryID,
		Token:         task.GalleryKey,
		ActualGP:      actualGP,
		EstimatedSize: sizeMiB,
		Success:       result.Success,
		ErrorMessage:  result.Error,
		CreatedAt:     time.Now(),
	}); logErr != nil {
		n.logf("failed to record task log: %v", logErr)
	}

	// Send result to server
	if err := n.wsClient.SendTaskResult(result); err != nil {
		n.logf("failed to send task result: %v", err)
	}

	if fatal {
		n.logf("exhentai access revoked, initiating shutdown")
		close(n.FatalCh)
		return
	}

	// Refresh status after task completion
	n.refreshAndLogStatus("updated")
}

// ─────────────────────────────────────────────
// Background Jobs
// ─────────────────────────────────────────────

func (n *Node) statusRefreshLoop(ctx context.Context) {
	defer n.wg.Done()

	ticker := time.NewTicker(StatusRefreshInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n.refreshAndLogStatus("refreshed")
		}
	}
}

// ─────────────────────────────────────────────
// Helper functions
// ─────────────────────────────────────────────

// logf logs a message with the [node] prefix
func (n *Node) logf(format string, args ...any) {
	log.Printf("[node] "+format, args...)
}

func (n *Node) buildNodeStatus() model.NodeStatus {
	haveFree, gpBalance := n.ehClient.GetStatus()
	maxGP := n.ehClient.GetMaxGPCost()
	n.cfgMu.RLock()
	st := model.NodeStatus{
		HaveFreeQuota:        haveFree,
		GPBalance:            gpBalance,
		GPCostWillingness:    n.gpCostWillingness,
		Paused:               n.paused,
		FreeQuotaOnly:        n.freeQuotaOnly,
		MaxGPCost:                     &maxGP,
		RemoteControlEnabled:          n.remoteControlEnabled,
		RemoteControlRequireSignature: n.remoteControlEnabled && n.remoteControlRequireSignature,
		AllowCookieUpdate:             n.allowCookieUpdate,
		SupportsGDataQuery:            true,
		SupportsSampleQuery:           true,
	}
	n.cfgMu.RUnlock()
	return st
}

// refreshAndLogStatus refreshes EH status and reports it to the server.
func (n *Node) refreshAndLogStatus(label string) error {
	if err := n.ehClient.RefreshStatus(); err != nil {
		n.logf("%s status refresh failed: %v", label, err)
		return err
	}
	st := n.buildNodeStatus()
	n.logf("status %s: haveFreeQuota=%v, gpBalance=%d, willingness=%d, paused=%v, freeOnly=%v, remoteCtrl=%v",
		label, st.HaveFreeQuota, st.GPBalance, st.GPCostWillingness, st.Paused, st.FreeQuotaOnly, st.RemoteControlEnabled)
	if err := n.wsClient.SendNodeStatusDetail(st); err != nil {
		n.logf("failed to send node status: %v", err)
	}
	return nil
}
