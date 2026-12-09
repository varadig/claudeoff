// Package protocol defines the JSON message types between the CLI and the server (/api/v1).
package protocol

import (
	"time"

	"github.com/varadig/claudeoff/internal/gitinfo"
	"github.com/varadig/claudeoff/internal/warning"
)

// APIVersion grows on incompatible changes; the CLI compares it with the health response.
const APIVersion = 1

// Headers.
const (
	HeaderSHA256 = "X-Content-SHA256"
)

// Handoff statuses.
const (
	StatusWaiting    = "waiting"
	StatusPicked     = "picked"
	StatusSuperseded = "superseded"
	StatusArchived   = "archived"
)

// HandoffMeta is the `meta` part of the push multipart request.
type HandoffMeta struct {
	SessionID        string            `json:"session_id"`
	Cwd              string            `json:"cwd"`
	OS               string            `json:"os"`
	Arch             string            `json:"arch"`
	SessionFirstTS   time.Time         `json:"session_first_ts"`
	SessionLastTS    time.Time         `json:"session_last_ts"`
	ClaudeVersion    string            `json:"claude_version"`
	Title            string            `json:"title"`
	FirstPrompt      string            `json:"first_prompt"`
	LastUserMsg      string            `json:"last_user_msg"`
	LastAssistantMsg string            `json:"last_assistant_msg"`
	MsgCount         int               `json:"msg_count"`
	ContextTokens    int               `json:"context_tokens"` // model context size at the last reply; 0 = unknown
	Git              gitinfo.Info      `json:"git"`
	Warnings         []warning.Warning `json:"warnings"`
	Note             string            `json:"note"`
	HasPatch         bool              `json:"has_patch"`
	HasHistory       bool              `json:"has_history"`
	BundleSHA256     string            `json:"bundle_sha256"`
	BundleSize       int64             `json:"bundle_size"`
}

// Project is a project (based on the normalized remote or the directory name).
type Project struct {
	Key         string `json:"key"`
	DisplayName string `json:"display_name"`
	RemoteURL   string `json:"remote_url,omitempty"`
	IsGitHub    bool   `json:"is_github"`
}

// Device is a registered machine. It never contains the token.
type Device struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	OS   string `json:"os,omitempty"`
	Arch string `json:"arch,omitempty"`
	// ClientVersion is the CLI version the machine last reported.
	ClientVersion string     `json:"client_version,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	LastSeenAt    *time.Time `json:"last_seen_at,omitempty"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
}

// Pickup is a pickup.
type Pickup struct {
	Device    string    `json:"device"`
	PickedAt  time.Time `json:"picked_at"`
	TargetCwd string    `json:"target_cwd"`
}

// Handoff is a handoff stored by the server.
type Handoff struct {
	ID               string            `json:"id"`
	SessionID        string            `json:"session_id"`
	Project          Project           `json:"project"`
	Device           string            `json:"device"`
	DeviceOS         string            `json:"device_os,omitempty"`
	CreatedAt        time.Time         `json:"created_at"`
	SessionLastTS    *time.Time        `json:"session_last_ts,omitempty"`
	Cwd              string            `json:"cwd"`
	Git              gitinfo.Info      `json:"git"`
	Title            string            `json:"title"`
	FirstPrompt      string            `json:"first_prompt"`
	LastUserMsg      string            `json:"last_user_msg"`
	LastAssistantMsg string            `json:"last_assistant_msg"`
	MsgCount         int               `json:"msg_count"`
	ContextTokens    int               `json:"context_tokens"`
	ClaudeVersion    string            `json:"claude_version"`
	Note             string            `json:"note,omitempty"`
	HasPatch         bool              `json:"has_patch"`
	HasHistory       bool              `json:"has_history"`
	BundleSHA256     string            `json:"bundle_sha256"`
	BundleSize       int64             `json:"bundle_size"`
	BundleAvailable  bool              `json:"bundle_available"`
	Status           string            `json:"status"`
	Warnings         []warning.Warning `json:"warnings"`
	Pickups          []Pickup          `json:"pickups"`
}

// HandoffList is the list response; NextCursor is empty when there are no more.
type HandoffList struct {
	Handoffs   []Handoff `json:"handoffs"`
	NextCursor string    `json:"next_cursor,omitempty"`
}

// CreateResponse is the push response.
type CreateResponse struct {
	ID         string            `json:"id"`
	Superseded []string          `json:"superseded,omitempty"`
	Warnings   []warning.Warning `json:"warnings"`
}

// PickupRequest records a pickup.
type PickupRequest struct {
	TargetCwd string `json:"target_cwd"`
	OS        string `json:"os,omitempty"`
	Arch      string `json:"arch,omitempty"`
}

// ServiceName identifies a claudeoff server in the health response.
const ServiceName = "claudeoff"

// EnrollRequest asks the server to register this machine (POST /api/v1/enroll, no token needed).
type EnrollRequest struct {
	Name string `json:"name"`
	Code string `json:"code,omitempty"` // two-factor code, when the server has TOTP set up
}

// EnrollResponse carries the new machine and its token; the token is shown only once.
type EnrollResponse struct {
	Device Device `json:"device"`
	Token  string `json:"token"`
}

// Health is the response of /api/v1/health.
type Health struct {
	Service    string `json:"service"` // always ServiceName: lets clients recognise the server during discovery
	Version    string `json:"version"`
	APIVersion int    `json:"api_version"`
	UptimeSec  int64  `json:"uptime_sec"`
	// EnrollCodeRequired: registering a machine needs a two-factor code (the setup scripts ask for it).
	EnrollCodeRequired bool `json:"enroll_code_required,omitempty"`
}

// Error is the body of every error response.
type Error struct {
	Error string `json:"error"`
}
