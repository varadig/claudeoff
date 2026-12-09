// Package protocol a CLI és a szerver közötti JSON-üzenetek típusai (/api/v1).
package protocol

import (
	"time"

	"github.com/varadig/claudeoff/internal/gitinfo"
	"github.com/varadig/claudeoff/internal/warning"
)

// APIVersion: inkompatibilis változásnál nő; a CLI ezt veti össze a health válasszal.
const APIVersion = 1

// Fejlécek.
const (
	HeaderSHA256 = "X-Content-SHA256"
)

// Handoff státuszok.
const (
	StatusWaiting    = "waiting"
	StatusPicked     = "picked"
	StatusSuperseded = "superseded"
	StatusArchived   = "archived"
)

// HandoffMeta a push multipart `meta` része.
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
	Git              gitinfo.Info      `json:"git"`
	Warnings         []warning.Warning `json:"warnings"`
	Note             string            `json:"note"`
	HasPatch         bool              `json:"has_patch"`
	HasHistory       bool              `json:"has_history"`
	BundleSHA256     string            `json:"bundle_sha256"`
	BundleSize       int64             `json:"bundle_size"`
}

// Project egy projekt (normalizált remote vagy mappanév alapján).
type Project struct {
	Key         string `json:"key"`
	DisplayName string `json:"display_name"`
	RemoteURL   string `json:"remote_url,omitempty"`
	IsGitHub    bool   `json:"is_github"`
}

// Device egy regisztrált gép. A token soha nem szerepel benne.
type Device struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	OS         string     `json:"os,omitempty"`
	Arch       string     `json:"arch,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	LastSeenAt *time.Time `json:"last_seen_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// Pickup egy átvétel.
type Pickup struct {
	Device    string    `json:"device"`
	PickedAt  time.Time `json:"picked_at"`
	TargetCwd string    `json:"target_cwd"`
}

// Handoff a szerver által tárolt handoff.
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

// HandoffList a lista válasz; NextCursor üres, ha nincs több.
type HandoffList struct {
	Handoffs   []Handoff `json:"handoffs"`
	NextCursor string    `json:"next_cursor,omitempty"`
}

// CreateResponse a push válasza.
type CreateResponse struct {
	ID         string            `json:"id"`
	Superseded []string          `json:"superseded,omitempty"`
	Warnings   []warning.Warning `json:"warnings"`
}

// PickupRequest az átvétel rögzítése.
type PickupRequest struct {
	TargetCwd string `json:"target_cwd"`
	OS        string `json:"os,omitempty"`
	Arch      string `json:"arch,omitempty"`
}

// Health az /api/v1/health válasza.
type Health struct {
	Version    string `json:"version"`
	APIVersion int    `json:"api_version"`
	UptimeSec  int64  `json:"uptime_sec"`
}

// Error minden hibaválasz törzse.
type Error struct {
	Error string `json:"error"`
}
