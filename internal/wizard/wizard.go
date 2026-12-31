package wizard

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// BundleOption represents a plain-English server feature bundle selectable during Guided Setup.
type BundleOption struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Tagline     string   `json:"tagline"`
	Description string   `json:"description"`
	Apps        []string `json:"apps"`
	NeedsVPN    bool     `json:"needs_vpn,omitempty"`
	DefaultOn   bool     `json:"default_on"`
}

// BuiltinBundles returns the plain-English bundles shown in the Guided Setup Wizard.
func BuiltinBundles() []BundleOption {
	return []BundleOption{
		{
			ID:          "media",
			Title:       "Movies, TV & Music",
			Tagline:     "Full Jellyfin + *arr + qBittorrent (VPN) + YouTube Archiver",
			Description: "Sets up Jellyfin, our clean modern media player, Seerr requests, Prowlarr, Radarr, Sonarr, Lidarr, Bazarr, Pinchflat, and qBittorrent locked behind your VPN kill-switch.",
			Apps:        []string{"solar-media-suite", "solar-media"},
			NeedsVPN:    true,
			DefaultOn:   true,
		},
		{
			ID:          "photos",
			Title:       "Private Photo Backup",
			Tagline:     "Self-hosted iCloud & Google Photos replacement",
			Description: "Automatically backs up photos and videos from your phones with local AI face & keyword search (Immich).",
			Apps:        []string{"immich"},
			DefaultOn:   true,
		},
		{
			ID:          "ai-search",
			Title:       "Local AI File Search",
			Tagline:     "Search your documents & files in plain English — zero cloud",
			Description: "Automatically indexes your Documents and Photos folders locally so you can find anything instantly without paying monthly fees.",
			Apps:        []string{},
			DefaultOn:   true,
		},
		{
			ID:          "arcade",
			Title:       "Game Servers (Arcade)",
			Tagline:     "1-click Minecraft, Palworld, Valheim, Rust & 20+ games",
			Description: "Prepares your game server storage dataset with automatic pre-mod ZFS snapshots and Modrinth 1-click mod installs.",
			Apps:        []string{},
			DefaultOn:   false,
		},
		{
			ID:          "privacy",
			Title:       "Ad-Blocking & Passwords",
			Tagline:     "Whole-home ad blocker + private password vault",
			Description: "Installs AdGuard Home for network-wide ad blocking and Vaultwarden (Bitwarden-compatible) for private passwords.",
			Apps:        []string{"adguard-home", "vaultwarden"},
			DefaultOn:   false,
		},
	}
}

// PlanRequest holds all plain-English answers collected by the Guided Setup Wizard.
type PlanRequest struct {
	ServerName    string   `json:"server_name"`
	Timezone      string   `json:"timezone"`
	CreatePool    bool     `json:"create_pool"`
	PoolName      string   `json:"pool_name"`
	PoolTopology  string   `json:"pool_topology"` // MIRROR | RAIDZ1 | RAIDZ2 | STRIPE
	PoolDisks     []string `json:"pool_disks"`
	Bundles       []string `json:"bundles"`
	VPNMode       string   `json:"vpn_mode"` // skip | wireguard_conf | openvpn_creds
	VPNProvider   string   `json:"vpn_provider"`
	VPNWG0Conf    string   `json:"vpn_wg0_conf"`
	VPNUsername   string   `json:"vpn_username"`
	VPNPassword   string   `json:"vpn_password"`
	VPNRegion     string   `json:"vpn_region"`
	RemoteMode    string   `json:"remote_mode"` // lan-only | cloudflare
	CFDomain      string   `json:"cf_domain"`
	CFAPIToken    string   `json:"cf_api_token"`
}

type StepStatus string

const (
	StepPending StepStatus = "pending"
	StepRunning StepStatus = "running"
	StepDone    StepStatus = "done"
	StepSkipped StepStatus = "skipped"
	StepError   StepStatus = "error"
)

type Step struct {
	ID      string     `json:"id"`
	Title   string     `json:"title"`
	Status  StepStatus `json:"status"`
	Message string     `json:"message,omitempty"`
}

type RunStatus struct {
	RunID      string    `json:"run_id"`
	Running    bool      `json:"running"`
	Complete   bool      `json:"complete"`
	HasError   bool      `json:"has_error"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
	Steps      []Step    `json:"steps"`
}

// Tracker holds live progress of the active Guided Setup Wizard orchestration run.
type Tracker struct {
	mu  sync.RWMutex
	cur *RunStatus
}

func NewTracker() *Tracker {
	return &Tracker{}
}

func (t *Tracker) Start(steps []Step) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	id := fmt.Sprintf("wiz-%d", time.Now().UnixNano())
	cp := make([]Step, len(steps))
	copy(cp, steps)
	t.cur = &RunStatus{
		RunID:     id,
		Running:   true,
		StartedAt: time.Now().UTC(),
		Steps:     cp,
	}
	return id
}

func (t *Tracker) SetStep(stepID string, st StepStatus, msg string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cur == nil {
		return
	}
	for i := range t.cur.Steps {
		if t.cur.Steps[i].ID == stepID {
			t.cur.Steps[i].Status = st
			t.cur.Steps[i].Message = msg
			if st == StepError {
				t.cur.HasError = true
			}
			return
		}
	}
}

func (t *Tracker) Finish() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cur == nil {
		return
	}
	t.cur.Running = false
	t.cur.Complete = true
	t.cur.FinishedAt = time.Now().UTC()
}

func (t *Tracker) Snapshot() *RunStatus {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.cur == nil {
		return nil
	}
	cp := *t.cur
	cp.Steps = make([]Step, len(t.cur.Steps))
	copy(cp.Steps, t.cur.Steps)
	return &cp
}

func HasBundle(bundles []string, id string) bool {
	for _, b := range bundles {
		if strings.EqualFold(strings.TrimSpace(b), id) {
			return true
		}
	}
	return false
}
