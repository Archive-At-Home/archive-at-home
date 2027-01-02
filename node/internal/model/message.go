package model

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

// MsgType represents the WebSocket message type
type MsgType string

const (
	// Server → Node
	MsgTypeTaskAssignment   MsgType = "TASK_ASSIGNMENT"
	MsgTypeNodeConfigUpdate MsgType = "NODE_CONFIG_UPDATE"
	MsgTypeGDataQuery       MsgType = "GDATA_QUERY"
	MsgTypeSampleQuery      MsgType = "SAMPLE_QUERY"

	// Node → Server
	MsgTypeTaskResult    MsgType = "TASK_RESULT"
	MsgTypeNodeStatus    MsgType = "NODE_STATUS"
	MsgTypeNodeConfigAck MsgType = "NODE_CONFIG_ACK"
	MsgTypeGDataResult   MsgType = "GDATA_RESULT"
	MsgTypeSampleResult  MsgType = "SAMPLE_RESULT"
)

// Envelope is the top-level WebSocket frame
type Envelope struct {
	Type    MsgType `json:"type"`
	Payload any     `json:"payload"`
}

// TaskAssignment is sent by the server to assign a task to this node.
type TaskAssignment struct {
	TraceID    string `json:"trace_id"`
	GalleryID  string `json:"gallery_id"`
	GalleryKey string `json:"gallery_key"`
}

// TaskResult is submitted by node after completing a parse
type TaskResult struct {
	TraceID    string `json:"trace_id"`
	NodeID     string `json:"node_id"`
	Success    bool   `json:"success"`
	Retriable  bool   `json:"retriable,omitempty"` // true = server may retry with another node
	ActualGP   int    `json:"actual_gp"`
	ArchiveURL string `json:"archive_url,omitempty"`
	Error      string `json:"error,omitempty"`
}

// NodeStatus is periodically reported by a node to the server.
type NodeStatus struct {
	HaveFreeQuota                 bool `json:"have_free_quota"`
	GPBalance                     int  `json:"gp_balance"`
	GPCostWillingness             int  `json:"gp_cost_willingness"` // 1-5, only used for GP task ordering
	Paused                        bool `json:"paused,omitempty"`
	FreeQuotaOnly                 bool `json:"free_quota_only,omitempty"`
	MaxGPCost                     *int `json:"max_gp_cost,omitempty"`
	RemoteControlEnabled          bool `json:"remote_control_enabled,omitempty"`
	RemoteControlRequireSignature bool `json:"remote_control_require_signature"`
	AllowCookieUpdate             bool `json:"allow_cookie_update,omitempty"`
	SupportsGDataQuery            bool `json:"supports_gdata_query,omitempty"`
	SupportsSampleQuery           bool `json:"supports_sample_query,omitempty"`
}

// GDataQuery requests the node to fetch public E-Hentai gdata metadata as a failover relay.
type GDataQuery struct {
	RequestID  string `json:"request_id"`
	GalleryID  string `json:"gallery_id"`
	GalleryKey string `json:"gallery_key"`
}

// GDataResult returns the public posted timestamp and filesize from E-Hentai gdata API.
type GDataResult struct {
	RequestID string `json:"request_id"`
	NodeID    string `json:"node_id,omitempty"`
	Success   bool   `json:"success"`
	Posted    int64  `json:"posted,omitempty"`
	Filesize  int64  `json:"filesize,omitempty"`
	Error     string `json:"error,omitempty"`
}

// SampleQuery requests the node to fetch ONLY the lightweight public /s/ HTML page
// (~4 KB text, never downloads images) and extract gallery metadata + image URL.
type SampleQuery struct {
	RequestID string `json:"request_id"`
	SampleURL string `json:"sample_url"`
}

// SampleResult returns the extracted gallery link and H@H image URL from a /s/ page.
type SampleResult struct {
	RequestID  string `json:"request_id"`
	NodeID     string `json:"node_id,omitempty"`
	Success    bool   `json:"success"`
	GalleryURL string `json:"gallery_url,omitempty"`
	GalleryID  string `json:"gallery_id,omitempty"`
	GalleryKey string `json:"gallery_key,omitempty"`
	ImgURL     string `json:"img_url,omitempty"`
	Error      string `json:"error,omitempty"`
}

// NodeConfigUpdate is an owner-signed remote configuration command.
// The signature is verified locally by the node with remote_control.secret.
type NodeConfigUpdate struct {
	RequestID         string  `json:"request_id"`
	NodeID            string  `json:"node_id"`
	Timestamp         int64   `json:"timestamp"`
	Paused            *bool   `json:"paused,omitempty"`
	FreeQuotaOnly     *bool   `json:"free_quota_only,omitempty"`
	GPCostWillingness *int    `json:"gp_cost_willingness,omitempty"`
	MaxGPCost         *int    `json:"max_gp_cost,omitempty"`
	Cookie            *string `json:"cookie,omitempty"`
	Signature         string  `json:"signature,omitempty"`
}

// NodeConfigAck reports the result of applying a NodeConfigUpdate back to the server.
type NodeConfigAck struct {
	RequestID string      `json:"request_id"`
	NodeID    string      `json:"node_id"`
	Success   bool        `json:"success"`
	Message   string      `json:"message,omitempty"`
	Error     string      `json:"error,omitempty"`
	Status    *NodeStatus `json:"status,omitempty"`
}

// CanonicalConfigUpdatePayload builds the deterministic signing string for HMAC-SHA256 verification.
func CanonicalConfigUpdatePayload(u *NodeConfigUpdate) string {
	boolStr := func(p *bool) string {
		if p == nil {
			return ""
		}
		if *p {
			return "true"
		}
		return "false"
	}
	intStr := func(p *int) string {
		if p == nil {
			return ""
		}
		return strconv.Itoa(*p)
	}
	cookieHash := ""
	if u.Cookie != nil && *u.Cookie != "" {
		sum := sha256.Sum256([]byte(*u.Cookie))
		cookieHash = hex.EncodeToString(sum[:])
	}
	return strings.Join([]string{
		"aah-node-ctrl-v1",
		u.NodeID,
		u.RequestID,
		strconv.FormatInt(u.Timestamp, 10),
		boolStr(u.Paused),
		boolStr(u.FreeQuotaOnly),
		intStr(u.GPCostWillingness),
		intStr(u.MaxGPCost),
		cookieHash,
	}, "\n")
}

// VerifyConfigUpdateSignature performs constant-time HMAC-SHA256 verification against the owner's local secret.
func VerifyConfigUpdateSignature(secret string, u *NodeConfigUpdate) bool {
	if secret == "" || u == nil || u.Signature == "" {
		return false
	}
	sigBytes, err := hex.DecodeString(strings.TrimSpace(u.Signature))
	if err != nil || len(sigBytes) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(CanonicalConfigUpdatePayload(u)))
	expected := mac.Sum(nil)
	return hmac.Equal(sigBytes, expected)
}

// SignConfigUpdate computes the hex HMAC-SHA256 signature (useful for tests/CLI).
func SignConfigUpdate(secret string, u *NodeConfigUpdate) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(CanonicalConfigUpdatePayload(u)))
	return fmt.Sprintf("%x", mac.Sum(nil))
}
