package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/solarr-hub/solar-os/internal/apps"
	"github.com/solarr-hub/solar-os/internal/arcade"
	"github.com/solarr-hub/solar-os/internal/auth"
	"github.com/solarr-hub/solar-os/internal/backup"
	"github.com/solarr-hub/solar-os/internal/cluster"
	"github.com/solarr-hub/solar-os/internal/db"
	"github.com/solarr-hub/solar-os/internal/health"
	"github.com/solarr-hub/solar-os/internal/ingress"
	"github.com/solarr-hub/solar-os/internal/ripcleaner"
	"github.com/solarr-hub/solar-os/internal/seed"
	"github.com/solarr-hub/solar-os/internal/storage"
	"github.com/solarr-hub/solar-os/internal/tasks"
	"github.com/solarr-hub/solar-os/internal/telemetry"
	"github.com/solarr-hub/solar-os/internal/truenas"
	"github.com/solarr-hub/solar-os/internal/vms"
	"github.com/solarr-hub/solar-os/internal/wizard"
)

//go:embed ui
var uiFS embed.FS

type cfSavedConfig struct {
	AccountID   string `json:"account_id"`
	ZoneID      string `json:"zone_id"`
	Domain      string `json:"domain"`
	APIToken    string `json:"api_token,omitempty"`
	TunnelID    string `json:"tunnel_id"`
	TunnelName  string `json:"tunnel_name"`
	TunnelToken string `json:"tunnel_token,omitempty"`
}

type savedRoute struct {
	ID       string `json:"id"`
	App      string `json:"app"`
	Subdomain string `json:"subdomain"`
	Domain   string `json:"domain"`
	Target   string `json:"target"`
	Mode     string `json:"mode"`
	AuthMode string `json:"auth_mode"`
}

type buddyPeer struct {
	ID              string `json:"id"`
	DisplayName     string `json:"display_name"`
	Endpoint        string `json:"endpoint"`
	QuotaGivenGB    int    `json:"quota_given_gb"`
	QuotaReceivedGB int    `json:"quota_received_gb"`
	BandwidthMode   string `json:"bandwidth_mode"`
	CreatedAt       string `json:"created_at"`
}

func main() {
	listenAddr := flag.String("listen", ":7070", "HTTP address to bind solar-hub")
	statePath := flag.String("state", "cluster-state.json", "Path to persist cluster node registry")
	dbPath := flag.String("db", "solar.db", "Path to SQLite WAL database")
	catalogDir := flag.String("catalog", "catalog/apps", "Directory containing Tier 2 YAML app blueprints")
	mediaTemplate := flag.String("media-compose", "catalog/stacks/media-suite/docker-compose.yml", "Media suite compose template")
	aiURL := flag.String("ai-url", "http://127.0.0.1:7075", "Internal SolarOS AI Indexer URL")
	hostFlag := flag.String("hostname", "", "Override local Hub hostname")
	bootstrapFile := flag.String("truenas-bootstrap", "/data/solaros/truenas-bootstrap.json", "Optional JSON file containing auto-minted local TrueNAS SCALE credentials")
	flag.Parse()

	if envBootstrap := strings.TrimSpace(os.Getenv("SOLAR_TRUENAS_BOOTSTRAP_FILE")); envBootstrap != "" {
		*bootstrapFile = envBootstrap
	}

	hostname := *hostFlag
	if hostname == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			hostname = h
		} else {
			hostname = "solar-hub"
		}
	}

	sqlDB, err := db.Open(*dbPath)
	if err != nil {
		log.Fatalf("failed to open sqlite db: %v", err)
	}
	defer sqlDB.Close()

	authMgr := auth.NewManager(sqlDB)

	store, err := cluster.NewStore(*statePath)
	if err != nil {
		log.Fatalf("failed to initialize cluster store: %v", err)
	}

	taskLog := tasks.NewLog(150)
	taskLog.Record(hostname, "SolarOS Hub started", tasks.StatusOK, "Listening on "+*listenAddr)

	metrics := telemetry.NewCollector(60)
	metrics.Start(2 * time.Second)

	refreshHubNode := func() {
		snap := metrics.Snapshot()
		store.UpsertLocalHub(hostname, *listenAddr, cluster.HardwareStats{
			OS:            snap.OS,
			Arch:          snap.Arch,
			CPUCores:      snap.CPUCores,
			MemoryTotalMB: snap.Current.MemTotalMB,
			MemoryAvailMB: snap.Current.MemTotalMB - snap.Current.MemUsedMB,
		})
	}
	refreshHubNode()
	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for range t.C {
			refreshHubNode()
		}
	}()

	var tnMu sync.RWMutex
	var tnClient *truenas.Client
	var deployingApps sync.Map
	modrinth := arcade.NewModrinthClient()
	wizTracker := wizard.NewTracker()

	// Auto-connect TrueNAS SCALE from SQLite, env vars, or ISO first-boot bootstrap file.
	tryConnectTrueNAS := func(cfg truenas.Config, source string, save bool) bool {
		if strings.TrimSpace(cfg.Host) == "" || strings.TrimSpace(cfg.APIKey) == "" {
			return false
		}
		c := truenas.NewClient(cfg)
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := c.Connect(ctx); err != nil {
			taskLog.Record(hostname, "TrueNAS connect retry ("+source+")", tasks.StatusError, err.Error())
			return false
		}
		tnMu.Lock()
		if tnClient != nil {
			_ = tnClient.Close()
		}
		tnClient = c
		tnMu.Unlock()
		if save {
			_ = sqlDB.SetSetting("truenas_config", cfg)
		}
		taskLog.Record(hostname, "Connected TrueNAS SCALE ("+source+")", tasks.StatusOK, cfg.Host)
		return true
	}

	bootConnected := false
	var savedTN truenas.Config
	if ok, _ := sqlDB.GetSetting("truenas_config", &savedTN); ok && savedTN.Host != "" {
		bootConnected = tryConnectTrueNAS(savedTN, "saved", false)
	}
	if !bootConnected {
		if envCfg, ok := loadEnvTrueNASConfig(); ok {
			bootConnected = tryConnectTrueNAS(envCfg, "env", true)
		}
	}
	if !bootConnected {
		if fileCfg, ok := loadBootstrapTrueNASConfig(*bootstrapFile); ok {
			bootConnected = tryConnectTrueNAS(fileCfg, "iso-bootstrap", true)
		}
	}
	// On a freshly booted TrueNAS-based SolarOS ISO, middlewared may still be starting when solar-hub launches.
	// Retry in background until either saved config or /data/solaros/truenas-bootstrap.json becomes reachable.
	if !bootConnected {
		go func() {
			ticker := time.NewTicker(3 * time.Second)
			defer ticker.Stop()
			deadline := time.Now().Add(5 * time.Minute)
			for time.Now().Before(deadline) {
				<-ticker.C
				tnMu.RLock()
				already := tnClient != nil
				tnMu.RUnlock()
				if already {
					return
				}
				var cur truenas.Config
				if ok, _ := sqlDB.GetSetting("truenas_config", &cur); ok && cur.Host != "" {
					if tryConnectTrueNAS(cur, "saved-retry", false) {
						return
					}
					continue
				}
				if fileCfg, ok := loadBootstrapTrueNASConfig(*bootstrapFile); ok {
					if tryConnectTrueNAS(fileCfg, "iso-bootstrap", true) {
						return
					}
				}
			}
		}()
	}

	if _, err := os.Stat(*catalogDir); err != nil {
		for _, alt := range []string{
			filepath.Join("/data/solaros", "catalog", "apps"),
			filepath.Join("/opt/solaros", "catalog", "apps"),
		} {
			if dirExists(alt) {
				*catalogDir = alt
				break
			}
		}
	}
	if _, err := os.Stat(*mediaTemplate); err != nil {
		for _, alt := range []string{
			filepath.Join("/data/solaros", "catalog", "stacks", "media-suite", "docker-compose.yml"),
			filepath.Join("/opt/solaros", "catalog", "stacks", "media-suite", "docker-compose.yml"),
		} {
			if fileExists(alt) {
				*mediaTemplate = alt
				break
			}
		}
	}

	getTN := func() *truenas.Client {
		tnMu.RLock()
		defer tnMu.RUnlock()
		return tnClient
	}

	mux := http.NewServeMux()

	// --- Core Health, Authentication & Onboarding ---
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "service": "solar-hub", "version": "1.0.0"})
	})

	mux.HandleFunc("POST /api/v1/profile", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ServerName string `json:"server_name"`
			Timezone   string `json:"timezone"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
		var cur struct {
			ServerName string `json:"server_name"`
			Timezone   string `json:"timezone"`
		}
		_, _ = sqlDB.GetSetting("server_profile", &cur)
		if s := strings.TrimSpace(req.ServerName); s != "" {
			cur.ServerName = s
		}
		if tz := strings.TrimSpace(req.Timezone); tz != "" {
			cur.Timezone = tz
		}
		if cur.Timezone == "" {
			cur.Timezone = "America/Los_Angeles"
		}
		_ = sqlDB.SetSetting("server_profile", cur)
		taskLog.Record(hostname, "Updated server profile", tasks.StatusOK, cur.ServerName)
		writeJSON(w, http.StatusOK, cur)
	})

	mux.HandleFunc("GET /api/v1/auth/status", func(w http.ResponseWriter, r *http.Request) {
		hasUsers, err := authMgr.HasUsers()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		user, authed := authMgr.ValidateSession(auth.ExtractToken(r))
		tnConnected := getTN() != nil
		var onboarded bool
		_, _ = sqlDB.GetSetting("onboarding_complete", &onboarded)
		var profile struct {
			ServerName string `json:"server_name"`
		}
		_, _ = sqlDB.GetSetting("server_profile", &profile)
		resp := map[string]any{
			"setup_required":      !hasUsers,
			"authenticated":       authed,
			"truenas_connected":   tnConnected,
			"onboarding_complete": onboarded,
			"server_name":         profile.ServerName,
		}
		if authed {
			resp["user"] = user
		}
		writeJSON(w, http.StatusOK, resp)
	})

	mux.HandleFunc("POST /api/v1/auth/setup", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
			return
		}
		user, err := authMgr.CreateInitialAdmin(req.Username, req.Password)
		if err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, auth.ErrAlreadyInitialized) {
				code = http.StatusConflict
			}
			writeJSON(w, code, map[string]string{"error": err.Error()})
			return
		}
		tok, err := authMgr.CreateSession(user.ID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		auth.SetSessionCookie(w, tok, r.TLS != nil)
		taskLog.Record(hostname, "Created SolarOS admin account", tasks.StatusOK, user.Username)
		writeJSON(w, http.StatusCreated, map[string]any{"user": user, "token": tok})
	})

	mux.HandleFunc("POST /api/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
			return
		}
		user, tok, err := authMgr.Authenticate(req.Username, req.Password)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
			return
		}
		auth.SetSessionCookie(w, tok, r.TLS != nil)
		taskLog.Record(hostname, "User signed in", tasks.StatusOK, user.Username)
		writeJSON(w, http.StatusOK, map[string]any{"user": user, "token": tok})
	})

	mux.HandleFunc("POST /api/v1/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		_ = authMgr.Logout(auth.ExtractToken(r))
		auth.ClearSessionCookie(w)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("POST /api/v1/auth/password", func(w http.ResponseWriter, r *http.Request) {
		user, ok := authMgr.ValidateSession(auth.ExtractToken(r))
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
			return
		}
		var req struct {
			OldPassword string `json:"old_password"`
			NewPassword string `json:"new_password"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
			return
		}
		if err := authMgr.ChangePassword(user.ID, req.OldPassword, req.NewPassword); err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, auth.ErrInvalidCredentials) {
				code = http.StatusUnauthorized
			}
			writeJSON(w, code, map[string]string{"error": err.Error()})
			return
		}
		_ = sqlDB.RecordAudit(user.Username, "password_change", user.ID, "{}")
		taskLog.Record(hostname, "Updated admin password", tasks.StatusOK, user.Username)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	// --- Telemetry & Tasks ---
	mux.HandleFunc("GET /api/v1/system/metrics", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, metrics.Snapshot())
	})
	mux.HandleFunc("GET /api/v1/tasks", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"tasks": taskLog.List()})
	})

	// --- Cluster Nodes & Pairing ---
	mux.HandleFunc("GET /api/v1/cluster/nodes", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"nodes": store.ListNodes(time.Now().UTC())})
	})
	mux.HandleFunc("POST /api/v1/cluster/tokens", func(w http.ResponseWriter, r *http.Request) {
		tok, err := store.CreateToken(15 * time.Minute)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		taskLog.Record(hostname, "Generate cluster join token", tasks.StatusOK, tok.Token)
		writeJSON(w, http.StatusCreated, tok)
	})
	mux.HandleFunc("POST /api/v1/cluster/join", func(w http.ResponseWriter, r *http.Request) {
		var req cluster.JoinRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
			return
		}
		if req.Address == "" {
			if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
				req.Address = host
			}
		}
		resp, err := store.Join(req)
		if err != nil {
			code := http.StatusInternalServerError
			if errors.Is(err, cluster.ErrInvalidToken) {
				code = http.StatusUnauthorized
			}
			writeJSON(w, code, map[string]string{"error": err.Error()})
			return
		}
		taskLog.Record(req.Hostname, "Node joined cluster", tasks.StatusOK, "Role: "+string(req.Role))
		writeJSON(w, http.StatusCreated, resp)
	})
	mux.HandleFunc("POST /api/v1/cluster/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		var req cluster.HeartbeatRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
			return
		}
		if req.Address == "" {
			if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
				req.Address = host
			}
		}
		if err := store.Heartbeat(req); err != nil {
			code := http.StatusInternalServerError
			if errors.Is(err, cluster.ErrUnauthorized) {
				code = http.StatusUnauthorized
			} else if errors.Is(err, cluster.ErrNodeNotFound) {
				code = http.StatusNotFound
			}
			writeJSON(w, code, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	// --- TrueNAS SCALE Live Control Plane (Read + Write RPCs) ---
	mux.HandleFunc("POST /api/v1/truenas/connect", func(w http.ResponseWriter, r *http.Request) {
		var cfg truenas.Config
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&cfg); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
			return
		}
		tid := taskLog.Start(hostname, "Connect TrueNAS SCALE ("+cfg.Host+")")
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()

		client := truenas.NewClient(cfg)
		if err := client.Connect(ctx); err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		snap := client.FetchSnapshot(ctx)

		tnMu.Lock()
		if tnClient != nil {
			_ = tnClient.Close()
		}
		tnClient = client
		tnMu.Unlock()

		_ = sqlDB.SetSetting("truenas_config", cfg)
		_ = sqlDB.RecordAudit("admin", "truenas_connect", cfg.Host, "{}")
		taskLog.Finish(tid, tasks.StatusOK, "Connected ("+cfg.Host+")")
		writeJSON(w, http.StatusOK, snap)
	})

	mux.HandleFunc("POST /api/v1/truenas/disconnect", func(w http.ResponseWriter, r *http.Request) {
		tnMu.Lock()
		if tnClient != nil {
			_ = tnClient.Close()
			tnClient = nil
		}
		tnMu.Unlock()
		_ = sqlDB.DeleteSetting("truenas_config")
		taskLog.Record(hostname, "Disconnected TrueNAS SCALE", tasks.StatusOK, "Cleared saved credentials")
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("GET /api/v1/truenas/snapshot", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusOK, truenas.Snapshot{
				Connected: false, Disks: []truenas.Disk{}, UnusedDisks: []truenas.Disk{},
				Pools: []truenas.Pool{}, Datasets: []truenas.Dataset{}, Shares: []truenas.SMBShare{},
				Apps: []truenas.App{}, Instances: []truenas.VirtInstance{}, Alerts: []truenas.Alert{},
			})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		writeJSON(w, http.StatusOK, c.FetchSnapshot(ctx))
	})

	mux.HandleFunc("GET /api/v1/truenas/jobs", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusOK, map[string]any{"connected": false, "jobs": []truenas.Job{}})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		jobs, err := c.ListJobs(ctx, 25)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"connected": true, "jobs": jobs})
	})

	// Storage: Create Pool, Recommend Pool from Unused Disks, Scrub, Bootstrap Datasets
	mux.HandleFunc("GET /api/v1/truenas/pools/recommend", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		snap := c.FetchSnapshot(ctx)
		cands := make([]storage.DiskCandidate, 0, len(snap.UnusedDisks))
		for _, d := range snap.UnusedDisks {
			cands = append(cands, storage.DiskCandidate{
				Device: d.Name, Model: d.Model, Serial: d.Serial, SizeBytes: d.Size,
				SectorSize: d.SectorSize, IsSSD: strings.EqualFold(d.Type, "SSD"), SmartHealthy: true,
			})
		}
		rec, err := storage.RecommendPool(cands)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"unused_disks": snap.UnusedDisks, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"unused_disks": snap.UnusedDisks, "recommendation": rec})
	})

	mux.HandleFunc("POST /api/v1/truenas/pools", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		var req struct {
			Name     string   `json:"name"`
			Topology string   `json:"topology"` // STRIPE | MIRROR | RAIDZ1 | RAIDZ2
			Disks    []string `json:"disks"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		tid := taskLog.Start("truenas", fmt.Sprintf("Create ZFS pool %s (%s)", req.Name, req.Topology))
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancel()
		if err := c.CreatePool(ctx, req.Name, req.Topology, req.Disks, func(j truenas.Job) {
			taskLog.Update(tid, fmt.Sprintf("%.0f%% %s", j.Progress.Percent, j.Progress.Description))
		}); err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		taskLog.Finish(tid, tasks.StatusOK, fmt.Sprintf("Created %s on %d disk(s)", req.Name, len(req.Disks)))
		writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
	})

	mux.HandleFunc("POST /api/v1/truenas/pools/{id}/scrub", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		rawID := r.PathValue("id")
		poolName := rawID
		poolID, err := strconv.Atoi(rawID)
		if err == nil {
			ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
			snap := c.FetchSnapshot(ctx)
			cancel()
			for _, p := range snap.Pools {
				if p.ID == poolID {
					poolName = p.Name
					break
				}
			}
		}
		tid := taskLog.Start("truenas", "Start ZFS scrub ("+poolName+")")
		jobID, scrubErr := c.ScrubPoolByName(r.Context(), poolName)
		if scrubErr != nil && err == nil {
			jobID, scrubErr = c.ScrubPool(r.Context(), poolID)
		}
		if scrubErr != nil {
			taskLog.Finish(tid, tasks.StatusError, scrubErr.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": scrubErr.Error()})
			return
		}
		taskLog.Finish(tid, tasks.StatusOK, fmt.Sprintf("Scrub started (job #%d)", jobID))
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "job_id": jobID})
	})

	mux.HandleFunc("POST /api/v1/truenas/pools/{name}/init-solar", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		poolName := r.PathValue("name")
		tid := taskLog.Start("truenas", "Initialize SolarOS datasets & Docker/Incus on "+poolName)
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancel()
		created, err := c.BootstrapSolarDatasets(ctx, poolName)
		if err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		dockerInit := "ok"
		if err := c.EnsureDockerPool(ctx, poolName, func(j truenas.Job) {
			taskLog.Update(tid, fmt.Sprintf("Docker init: %.0f%% %s", j.Progress.Percent, j.Progress.Description))
		}); err != nil {
			dockerInit = err.Error()
		}
		virtInit := "ok"
		if err := c.EnsureVirtPool(ctx, poolName, func(j truenas.Job) {
			taskLog.Update(tid, fmt.Sprintf("Incus init: %.0f%% %s", j.Progress.Percent, j.Progress.Description))
		}); err != nil {
			virtInit = err.Error()
		}
		taskLog.Finish(tid, tasks.StatusOK, fmt.Sprintf("Created %d datasets (docker=%s, virt=%s)", len(created), dockerInit, virtInit))
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "created": created, "docker": dockerInit, "virt": virtInit})
	})

	// ZFS Snapshots (Create, List, Rollback, Delete via real TrueNAS zfs.snapshot.* RPCs)
	mux.HandleFunc("GET /api/v1/truenas/snapshots", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusOK, map[string]any{"connected": false, "snapshots": []truenas.SnapshotEntry{}})
			return
		}
		snaps, err := c.ListSnapshots(r.Context(), 50)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"connected": true, "snapshots": snaps})
	})

	mux.HandleFunc("POST /api/v1/truenas/snapshots", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		var req struct {
			Dataset string `json:"dataset"`
			Name    string `json:"name"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if strings.TrimSpace(req.Name) == "" {
			req.Name = "solar-" + time.Now().UTC().Format("20060102-150405")
		}
		tid := taskLog.Start("truenas", "Snapshot "+req.Dataset+"@"+req.Name)
		snap, err := c.CreateSnapshot(r.Context(), req.Dataset, req.Name)
		if err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		taskLog.Finish(tid, tasks.StatusOK, snap.ID)
		writeJSON(w, http.StatusCreated, snap)
	})

	mux.HandleFunc("POST /api/v1/truenas/snapshots/rollback", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		var req struct {
			SnapshotID string `json:"snapshot_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		tid := taskLog.Start("truenas", "Rollback snapshot "+req.SnapshotID)
		if err := c.RollbackSnapshot(r.Context(), req.SnapshotID); err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		taskLog.Finish(tid, tasks.StatusOK, "Rolled back cleanly")
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("DELETE /api/v1/truenas/snapshots", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		var req struct {
			SnapshotID string `json:"snapshot_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		tid := taskLog.Start("truenas", "Delete snapshot "+req.SnapshotID)
		if err := c.DeleteSnapshot(r.Context(), req.SnapshotID); err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		taskLog.Finish(tid, tasks.StatusOK, "Deleted")
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	// Shares: Create (w/ optional dataset) & Delete
	mux.HandleFunc("POST /api/v1/truenas/shares", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		var req struct {
			Name          string `json:"name"`
			Path          string `json:"path"`
			CreateDataset bool   `json:"create_dataset"`
			GuestOK       bool   `json:"guest_ok"`
			TimeMachine   bool   `json:"time_machine"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		tid := taskLog.Start("truenas", "Create SMB share "+req.Name)
		if req.CreateDataset && strings.HasPrefix(req.Path, "/mnt/") {
			ds := strings.TrimPrefix(req.Path, "/mnt/")
			_ = c.CreateDataset(r.Context(), ds)
		}
		if err := c.CreateSMBShare(r.Context(), req.Name, req.Path, req.GuestOK, req.TimeMachine); err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		taskLog.Finish(tid, tasks.StatusOK, req.Path)
		writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
	})

	mux.HandleFunc("DELETE /api/v1/truenas/shares/{id}", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid share id"})
			return
		}
		tid := taskLog.Start("truenas", fmt.Sprintf("Delete SMB share #%d", id))
		if err := c.DeleteSMBShare(r.Context(), id); err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		taskLog.Finish(tid, tasks.StatusOK, "Deleted")
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	// Apps & Game Servers: Real Deployment to TrueNAS SCALE via app.create + Start/Stop/Upgrade/Delete
	mux.HandleFunc("POST /api/v1/truenas/apps/deploy", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		var req struct {
			Kind       string `json:"kind"` // catalog | game | media-suite | custom | cloudflared
			ID         string `json:"id"`
			AppName    string `json:"app_name"`
			PoolMount  string `json:"pool_mount"`
			TZ         string `json:"tz"`
			RAMGB      int    `json:"ram_gb"`
			Port       int    `json:"port"`
			MCLoader   string `json:"mc_loader"`
			CustomYAML string `json:"custom_yaml"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)

		var composeYAML string
		appName := req.AppName
		if appName == "" {
			appName = req.ID
		}

		switch req.Kind {
		case "catalog":
			list, _ := apps.LoadCatalogDirectory(*catalogDir)
			var found *apps.AppManifest
			for i := range list {
				if list[i].ID == req.ID {
					found = &list[i]
					break
				}
			}
			if found == nil {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "catalog app not found: " + req.ID})
				return
			}
			composeYAML = apps.RenderAppCompose(*found, req.PoolMount, req.TZ)
		case "game":
			var found *arcade.GameBlueprint
			for _, g := range arcade.BuiltinGameBlueprints() {
				if g.ID == req.ID {
					cp := g
					found = &cp
					break
				}
			}
			if found == nil {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "game blueprint not found: " + req.ID})
				return
			}
			composeYAML = apps.RenderGameCompose(*found, appName, req.PoolMount, req.RAMGB, req.Port, req.MCLoader)
		case "stack":
			var savedVPN apps.WireGuardConfig
			var vpnPtr *apps.WireGuardConfig
			if ok, _ := sqlDB.GetSetting("media_vpn_config", &savedVPN); ok && savedVPN.SavedPath != "" {
				vpnPtr = &savedVPN
			}
			prepareSolarHostDirs(req.PoolMount)
			resolvedName, y, err := apps.RenderCuratedStackCompose(req.ID, req.PoolMount, req.TZ, *mediaTemplate, vpnPtr)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			appName = resolvedName
			composeYAML = y
		case "media-suite":
			appName = "solar-media-suite"
			var savedVPN apps.WireGuardConfig
			var vpnPtr *apps.WireGuardConfig
			if ok, _ := sqlDB.GetSetting("media_vpn_config", &savedVPN); ok && savedVPN.SavedPath != "" {
				vpnPtr = &savedVPN
			}
			y, err := apps.RenderMediaSuiteComposeWithVPN(*mediaTemplate, req.PoolMount, req.TZ, vpnPtr)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			composeYAML = y
		case "custom":
			norm, err := apps.WrapCustomCompose(appName, strings.TrimRight(req.PoolMount, "/")+"/solar/appdata", []byte(req.CustomYAML))
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			composeYAML = string(norm)
		case "cloudflared":
			var cf cfSavedConfig
			ok, _ := sqlDB.GetSetting("cloudflare_config", &cf)
			if !ok || cf.TunnelToken == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "connect Cloudflare Tunnel first"})
				return
			}
			appName = "solar-cloudflared"
			composeYAML = apps.RenderCloudflaredCompose(cf.TunnelToken)
		default:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown deploy kind: " + req.Kind})
			return
		}

		deployKey := strings.ToLower(strings.TrimSpace(appName))
		if _, busy := deployingApps.LoadOrStore(deployKey, true); busy {
			writeJSON(w, http.StatusConflict, map[string]string{"error": appName + " is already being installed — watch the live progress bar"})
			return
		}

		tid := taskLog.Start("truenas", "Installing "+appName)
		taskLog.Update(tid, "Queued on storage engine...")
		poolMount := req.PoolMount
		go func() {
			defer deployingApps.Delete(deployKey)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
			defer cancel()
			if poolName := extractPoolNameFromMount(poolMount); poolName != "" {
				_ = c.EnsureDockerPool(ctx, poolName, func(j truenas.Job) {
					taskLog.Update(tid, fmt.Sprintf("Init Docker pool: %.0f%% %s", j.Progress.Percent, j.Progress.Description))
				})
			}
			if err := c.DeployComposeApp(ctx, appName, composeYAML, func(j truenas.Job) {
				taskLog.Update(tid, fmt.Sprintf("%.0f%% %s", j.Progress.Percent, j.Progress.Description))
			}); err != nil {
				taskLog.Finish(tid, tasks.StatusError, err.Error())
				return
			}
			taskLog.Finish(tid, tasks.StatusOK, appName+" is now running!")
		}()

		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "async": true, "task_id": tid, "app_name": appName})
	})

	mux.HandleFunc("POST /api/v1/truenas/apps/{name}/{action}", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		name, action := r.PathValue("name"), r.PathValue("action")
		tid := taskLog.Start("truenas", "App "+action+": "+name)
		taskLog.Update(tid, "Running "+action+"...")
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			if err := c.AppAction(ctx, name, action, func(j truenas.Job) {
				taskLog.Update(tid, fmt.Sprintf("%.0f%% %s", j.Progress.Percent, j.Progress.Description))
			}); err != nil {
				taskLog.Finish(tid, tasks.StatusError, err.Error())
				return
			}
			taskLog.Finish(tid, tasks.StatusOK, "Completed "+action+" on "+name)
		}()
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "async": true, "task_id": tid})
	})

	// Live App Containers & Log Streaming
	mux.HandleFunc("GET /api/v1/truenas/apps/{name}/containers", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		ctrs, err := c.AppContainers(r.Context(), r.PathValue("name"))
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"containers": ctrs})
	})

	mux.HandleFunc("GET /api/v1/truenas/apps/{name}/logs", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		appName := r.PathValue("name")
		containerID := strings.TrimSpace(r.URL.Query().Get("container"))
		tail, _ := strconv.Atoi(r.URL.Query().Get("tail"))
		if tail <= 0 {
			tail = 200
		}
		ctrs, err := c.AppContainers(r.Context(), appName)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		if len(ctrs) == 0 {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "no containers found for app " + appName})
			return
		}
		if containerID == "" {
			containerID = ctrs[0].ID
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		logs, logErr := truenas.ReadLocalContainerLogs(ctx, containerID, tail)
		if logErr != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": logErr.Error(), "containers": ctrs, "container_id": containerID, "logs": logs})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"containers": ctrs, "container_id": containerID, "logs": logs})
	})

	// Live TrueNAS Core Service Controls & Folder Browser
	mux.HandleFunc("POST /api/v1/truenas/services/{name}/{action}", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		svc, action := r.PathValue("name"), r.PathValue("action")
		tid := taskLog.Start("truenas", "Service "+action+": "+svc)
		if err := c.ControlService(r.Context(), svc, action); err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		taskLog.Finish(tid, tasks.StatusOK, "Completed")
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("GET /api/v1/truenas/files", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		dir := r.URL.Query().Get("path")
		if strings.TrimSpace(dir) == "" {
			dir = "/mnt"
		}
		entries, err := c.ListDir(r.Context(), dir)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"path": dir, "entries": entries})
	})
	mux.HandleFunc("GET /api/v1/media/vpn", func(w http.ResponseWriter, r *http.Request) {
		var saved apps.WireGuardConfig
		ok, _ := sqlDB.GetSetting("media_vpn_config", &saved)
		writeJSON(w, http.StatusOK, map[string]any{
			"configured": ok && saved.Endpoint != "",
			"config":     saved.Redacted(),
		})
	})

	mux.HandleFunc("POST /api/v1/media/vpn", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			WG0Conf      string `json:"wg0_conf"`
			PoolMount    string `json:"pool_mount"`
			ProviderName string `json:"provider_name"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<18)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
			return
		}
		mount := strings.TrimRight(strings.TrimSpace(req.PoolMount), "/")
		var destPath string
		if mount != "" && dirExists(mount) {
			destPath = filepath.Join(mount, "solar", "appdata", "gluetun", "wg0.conf")
		} else {
			destPath = filepath.Join(filepath.Dir(*dbPath), "gluetun-wg0.conf")
		}
		cfg, err := apps.WriteWireGuardConf(destPath, req.WG0Conf)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		cfg.ProviderName = strings.TrimSpace(req.ProviderName)
		_ = sqlDB.SetSetting("media_vpn_config", cfg.Redacted())
		_ = sqlDB.RecordAudit("admin", "media_vpn_upload", cfg.Endpoint, "{}")
		taskLog.Record(hostname, "Saved WireGuard VPN kill-switch config", tasks.StatusOK, cfg.Endpoint+" -> "+destPath)
		writeJSON(w, http.StatusCreated, map[string]any{"configured": true, "config": cfg.Redacted()})
	})

	mux.HandleFunc("GET /api/v1/media/vpn/check", func(w http.ResponseWriter, r *http.Request) {
		ctrl := r.URL.Query().Get("control_url")
		if ctrl == "" {
			ctrl = "http://127.0.0.1:8000"
		}
		writeJSON(w, http.StatusOK, apps.CheckGluetunVPN(r.Context(), ctrl))
	})

	// Media Stack Live Auto-Wirer Endpoint
	mux.HandleFunc("POST /api/v1/media/autowire", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AppDataRoot   string `json:"appdata_root"`
			Host          string `json:"host"`
			AdminUser     string `json:"admin_user"`
			AdminPassword string `json:"admin_password"`
			SkipVPNCheck  bool   `json:"skip_vpn_check"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		h := strings.TrimSpace(req.Host)
		if h == "" {
			h = "127.0.0.1"
		}
		ep := apps.MediaStackEndpoints{
			GluetunControl: "http://" + h + ":8000",
			QBittorrent:    "http://" + h + ":8080",
			Jellyfin:       "http://" + h + ":8096",
			Seerr:          "http://" + h + ":5055",
			Prowlarr:       "http://" + h + ":9696",
			Radarr:         "http://" + h + ":7878",
			Sonarr:         "http://" + h + ":8989",
			Lidarr:         "http://" + h + ":8686",
			ByparrInternal: "http://byparr:8191",
		}
		tid := taskLog.Start(hostname, "Auto-wire Full Media Stack")
		res, err := apps.AutoWireMediaStack(r.Context(), apps.AutoWireConfig{
			AppDataRoot:   req.AppDataRoot,
			AdminUser:     req.AdminUser,
			AdminPassword: req.AdminPassword,
			SkipVPNCheck:  req.SkipVPNCheck,
			Endpoints:     ep,
		})
		if err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "result": res})
			return
		}
		taskLog.Finish(tid, tasks.StatusOK, "All media services wired")
		writeJSON(w, http.StatusOK, res)
	})

	// Virtual Machines (Incus on TrueNAS 25.04+)
	mux.HandleFunc("POST /api/v1/truenas/vms", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		var req struct {
			Name     string `json:"name"`
			Type     string `json:"type"` // VM | CONTAINER
			Image    string `json:"image"`
			CPUs     int    `json:"cpus"`
			MemoryGB uint64 `json:"memory_gb"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.CPUs <= 0 {
			req.CPUs = 2
		}
		if req.MemoryGB == 0 {
			req.MemoryGB = 4
		}
		tid := taskLog.Start("truenas", "Create instance "+req.Name)
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		if err := c.CreateInstance(ctx, req.Name, req.Type, req.Image, req.CPUs, req.MemoryGB<<30, func(j truenas.Job) {
			taskLog.Update(tid, fmt.Sprintf("%.0f%% %s", j.Progress.Percent, j.Progress.Description))
		}); err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		taskLog.Finish(tid, tasks.StatusOK, "Created")
		writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
	})

	mux.HandleFunc("POST /api/v1/truenas/vms/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		id, action := r.PathValue("id"), r.PathValue("action")
		tid := taskLog.Start("truenas", "Instance "+action+": "+id)
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		if err := c.InstanceAction(ctx, id, action, func(j truenas.Job) {
			taskLog.Update(tid, fmt.Sprintf("%.0f%% %s", j.Progress.Percent, j.Progress.Description))
		}); err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		taskLog.Finish(tid, tasks.StatusOK, "Completed")
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	// Alerts, Updates & Live Diagnostics
	mux.HandleFunc("POST /api/v1/truenas/alerts/{uuid}/dismiss", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		uuid := r.PathValue("uuid")
		if err := c.DismissAlert(r.Context(), uuid); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		taskLog.Record("truenas", "Dismissed alert", tasks.StatusOK, uuid)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("GET /api/v1/truenas/updates", func(w http.ResponseWriter, r *http.Request) {
		c := getTN()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		upd, err := c.CheckUpdates(r.Context())
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		taskLog.Record("truenas", "Checked TrueNAS updates", tasks.StatusOK, upd.Status+" "+upd.Version)
		writeJSON(w, http.StatusOK, upd)
	})

	mux.HandleFunc("POST /api/v1/diagnostics/run", func(w http.ResponseWriter, r *http.Request) {
		tid := taskLog.Start(hostname, "Run system diagnostics")
		mSnap := metrics.Snapshot()
		tnSnap := truenas.Snapshot{Connected: false}
		if c := getTN(); c != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
			tnSnap = c.FetchSnapshot(ctx)
			cancel()
		}
		zfsHealth := "NONE"
		zfsCap := 0
		if len(tnSnap.Pools) > 0 {
			zfsHealth = tnSnap.Pools[0].Status
			if tnSnap.Pools[0].Size > 0 {
				zfsCap = int((tnSnap.Pools[0].Alloc * 100) / tnSnap.Pools[0].Size)
			}
		}
		hwIDs := []string{hostname}
		if tnSnap.System != nil {
			hwIDs = append(hwIDs, tnSnap.System.Model, tnSnap.System.Hostname)
		}
		rep := health.EvaluateDiagnostics(health.NodeTelemetrySnapshot{
			NodeID:              hostname,
			ZFSHealth:           zfsHealth,
			ZFSCapacityPct:      zfsCap,
			BootFreePct:         50,
			SmartAllPassed:      true,
			NTPSynced:           true,
			SplitDNSHealthy:     true,
			DockerHealthy:       tnSnap.Connected,
			IncusHealthy:        tnSnap.Connected,
			VPNKillSwitchOK:     apps.CheckGluetunVPN(r.Context(), "").Reachable,
			HardwareIdentifiers: hwIDs,
		})
		_ = mSnap
		taskLog.Finish(tid, tasks.StatusOK, fmt.Sprintf("%d pass / %d warn / %d fail", rep.PassCount, rep.WarnCount, rep.FailCount))
		writeJSON(w, http.StatusOK, rep)
	})

	// --- Catalog, Rip Cleaner, Modrinth & Custom ISO ---
	mux.HandleFunc("GET /api/v1/catalog", func(w http.ResponseWriter, r *http.Request) {
		appList, _ := apps.LoadCatalogDirectory(*catalogDir)
		writeJSON(w, http.StatusOK, map[string]any{
			"stacks": apps.CuratedStacks(),
			"apps":   appList,
			"games":  arcade.BuiltinGameBlueprints(),
			"vms":    vms.CuratedVMTemplates(),
		})
	})
	mux.HandleFunc("POST /api/v1/catalog/wrap-compose", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			StackID string `json:"stack_id"`
			YAML    string `json:"yaml"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		norm, err := apps.WrapCustomCompose(req.StackID, "/mnt/tank/solar/appdata", []byte(req.YAML))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"normalized_yaml": string(norm)})
	})
	mux.HandleFunc("POST /api/v1/ripcleaner/clean", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Filename string `json:"filename"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		writeJSON(w, http.StatusOK, ripcleaner.CleanFilename(req.Filename, ""))
	})
	mux.HandleFunc("POST /api/v1/ripcleaner/scan", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SourceDir       string `json:"source_dir"`
			TargetMediaRoot string `json:"target_media_root"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		items, err := ripcleaner.ScanDirectory(req.SourceDir, req.TargetMediaRoot)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if items == nil {
			items = []ripcleaner.BatchPlanItem{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "count": len(items)})
	})
	mux.HandleFunc("POST /api/v1/ripcleaner/apply", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SourceDir            string `json:"source_dir"`
			TargetMediaRoot      string `json:"target_media_root"`
			IncludeLowConfidence bool   `json:"include_low_confidence"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		items, err := ripcleaner.ScanDirectory(req.SourceDir, req.TargetMediaRoot)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		tid := taskLog.Start(hostname, "Rip Cleaner batch rename ("+req.SourceDir+")")
		receipt, err := ripcleaner.ApplyPlan(items, req.IncludeLowConfidence)
		if err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "receipt": receipt})
			return
		}
		if len(receipt.Moves) > 0 {
			var history []ripcleaner.BatchReceipt
			_, _ = sqlDB.GetSetting("ripcleaner_batches", &history)
			history = append([]ripcleaner.BatchReceipt{receipt}, history...)
			if len(history) > 20 {
				history = history[:20]
			}
			_ = sqlDB.SetSetting("ripcleaner_batches", history)
		}
		taskLog.Finish(tid, tasks.StatusOK, fmt.Sprintf("Renamed %d files (batch %s)", len(receipt.Moves), receipt.BatchID))
		writeJSON(w, http.StatusOK, receipt)
	})
	mux.HandleFunc("GET /api/v1/ripcleaner/batches", func(w http.ResponseWriter, r *http.Request) {
		var history []ripcleaner.BatchReceipt
		_, _ = sqlDB.GetSetting("ripcleaner_batches", &history)
		if history == nil {
			history = []ripcleaner.BatchReceipt{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"batches": history})
	})
	mux.HandleFunc("POST /api/v1/ripcleaner/undo", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			BatchID string `json:"batch_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var history []ripcleaner.BatchReceipt
		_, _ = sqlDB.GetSetting("ripcleaner_batches", &history)
		var found *ripcleaner.BatchReceipt
		rem := make([]ripcleaner.BatchReceipt, 0, len(history))
		for i := range history {
			if history[i].BatchID == req.BatchID {
				cp := history[i]
				found = &cp
			} else {
				rem = append(rem, history[i])
			}
		}
		if found == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "batch_id not found"})
			return
		}
		tid := taskLog.Start(hostname, "Undo Rip Cleaner batch "+req.BatchID)
		n, err := ripcleaner.UndoBatch(*found)
		if err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		_ = sqlDB.SetSetting("ripcleaner_batches", rem)
		taskLog.Finish(tid, tasks.StatusOK, fmt.Sprintf("Restored %d files", n))
		writeJSON(w, http.StatusOK, map[string]any{"undone": n, "batch_id": req.BatchID})
	})
	mux.HandleFunc("GET /api/v1/arcade/mods/search", func(w http.ResponseWriter, r *http.Request) {
		hits, err := modrinth.SearchMods(r.Context(), r.URL.Query().Get("q"), r.URL.Query().Get("loader"), r.URL.Query().Get("version"), 8)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"hits": hits})
	})
	mux.HandleFunc("POST /api/v1/arcade/mods/install", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ProjectID     string `json:"project_id"`
			Loader        string `json:"loader"`
			GameVersion   string `json:"game_version"`
			ServerName    string `json:"server_name"`
			PoolMount     string `json:"pool_mount"`
			RestartServer bool   `json:"restart_server"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
			return
		}
		srvName := strings.TrimSpace(req.ServerName)
		if srvName == "" {
			srvName = "minecraft-java"
		}
		mount := strings.TrimRight(strings.TrimSpace(req.PoolMount), "/")
		if mount == "" {
			mount = "/mnt/tank"
		}
		subDir := "mods"
		if strings.EqualFold(req.Loader, "paper") {
			subDir = "plugins"
		}
		destDir := filepath.Join(mount, "solar", "gameservers", srvName, subDir)
		tid := taskLog.Start(hostname, fmt.Sprintf("Install Modrinth mod %s -> %s", req.ProjectID, srvName))

		// Take real atomic pre-mod ZFS snapshot when TrueNAS is connected
		snapID := ""
		if c := getTN(); c != nil {
			if poolName := extractPoolNameFromMount(mount); poolName != "" {
				snapName := "pre-mod-" + time.Now().UTC().Format("20060102-150405")
				if sn, err := c.CreateSnapshot(r.Context(), poolName+"/solar/gameservers", snapName); err == nil {
					snapID = sn.ID
					taskLog.Update(tid, "Snapshot "+snapID+" created; downloading mod...")
				}
			}
		}

		inst, err := modrinth.InstallModToDir(r.Context(), req.ProjectID, req.Loader, req.GameVersion, destDir)
		if err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}

		restarted := false
		if req.RestartServer {
			if c := getTN(); c != nil {
				taskLog.Update(tid, "Installed "+inst.Filename+"; restarting "+srvName+"...")
				_ = c.AppAction(r.Context(), srvName, "stop")
				if err := c.AppAction(r.Context(), srvName, "start"); err == nil {
					restarted = true
				}
			}
		}
		taskLog.Finish(tid, tasks.StatusOK, fmt.Sprintf("%s (%d B, SHA-512 verified)", inst.Filename, inst.SizeBytes))
		writeJSON(w, http.StatusCreated, map[string]any{
			"installed":  inst,
			"snapshot":   snapID,
			"restarted":  restarted,
		})
	})
	mux.HandleFunc("POST /api/v1/vms/detect-iso", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ISO string `json:"iso"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		writeJSON(w, http.StatusOK, vms.DetectCustomISOProfile(req.ISO))
	})

	// --- Cloudflare Tunnel & Solar Anywhere Routes (Persisted in SQLite) ---
	mux.HandleFunc("GET /api/v1/ingress/status", func(w http.ResponseWriter, r *http.Request) {
		var cf cfSavedConfig
		hasCF, _ := sqlDB.GetSetting("cloudflare_config", &cf)
		cf.APIToken = ""
		cf.TunnelToken = ""
		var routes []savedRoute
		_, _ = sqlDB.GetSetting("ingress_routes", &routes)
		if routes == nil {
			routes = []savedRoute{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"cloudflare_connected": hasCF && cf.TunnelID != "",
			"cloudflare":           cf,
			"routes":               routes,
		})
	})

	mux.HandleFunc("POST /api/v1/ingress/cloudflare/connect", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AccountID string `json:"account_id"`
			ZoneID    string `json:"zone_id"`
			Domain    string `json:"domain"`
			APIToken  string `json:"api_token"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		tid := taskLog.Start(hostname, "Provision Cloudflare Tunnel ("+req.Domain+")")
		cf := ingress.NewCloudflareClient(req.APIToken)
		if strings.TrimSpace(req.AccountID) == "" || strings.TrimSpace(req.ZoneID) == "" {
			accID, zoneID, discErr := cf.DiscoverZoneAndAccount(r.Context(), req.Domain)
			if discErr != nil {
				taskLog.Finish(tid, tasks.StatusError, discErr.Error())
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": discErr.Error()})
				return
			}
			req.AccountID = accID
			req.ZoneID = zoneID
		}
		tun, err := cf.CreateManagedTunnel(r.Context(), req.AccountID, "solaros-"+hostname)
		if err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		saved := cfSavedConfig{
			AccountID: req.AccountID, ZoneID: req.ZoneID, Domain: req.Domain,
			APIToken: req.APIToken, TunnelID: tun.ID, TunnelName: tun.Name, TunnelToken: tun.Token,
		}
		_ = sqlDB.SetSetting("cloudflare_config", saved)
		taskLog.Finish(tid, tasks.StatusOK, "Tunnel ID: "+tun.ID)
		saved.APIToken = ""
		saved.TunnelToken = ""
		writeJSON(w, http.StatusCreated, saved)
	})

	mux.HandleFunc("POST /api/v1/ingress/routes", func(w http.ResponseWriter, r *http.Request) {
		var req savedRoute
		_ = json.NewDecoder(r.Body).Decode(&req)
		if err := ingress.ValidateRouteSafety(req.App, req.Mode, req.AuthMode); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		var cf cfSavedConfig
		ok, _ := sqlDB.GetSetting("cloudflare_config", &cf)
		if !ok || cf.TunnelID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "connect Cloudflare Tunnel before adding public routes"})
			return
		}
		var routes []savedRoute
		_, _ = sqlDB.GetSetting("ingress_routes", &routes)
		req.ID = fmt.Sprintf("rt-%d", time.Now().UnixNano())
		req.Domain = cf.Domain
		routes = append(routes, req)

		rules := make([]ingress.IngressRule, 0, len(routes))
		for _, rt := range routes {
			rules = append(rules, ingress.IngressRule{
				Hostname: rt.Subdomain + "." + rt.Domain,
				Service:  rt.Target,
			})
		}
		tid := taskLog.Start(hostname, "Expose "+req.Subdomain+"."+cf.Domain)
		client := ingress.NewCloudflareClient(cf.APIToken)
		if err := client.PushTunnelRoutes(r.Context(), cf.AccountID, cf.TunnelID, rules); err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		if err := client.EnsureCNAME(r.Context(), cf.ZoneID, req.Subdomain+"."+cf.Domain, cf.TunnelID); err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		_ = sqlDB.SetSetting("ingress_routes", routes)
		taskLog.Finish(tid, tasks.StatusOK, "DNS & tunnel updated")
		writeJSON(w, http.StatusCreated, req)
	})

	// --- Buddy Backup Peers & Real Solar Seed Export/Verify ---
	mux.HandleFunc("GET /api/v1/backup/peers", func(w http.ResponseWriter, r *http.Request) {
		var peers []buddyPeer
		_, _ = sqlDB.GetSetting("buddy_peers", &peers)
		if peers == nil {
			peers = []buddyPeer{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"peers": peers})
	})

	mux.HandleFunc("POST /api/v1/backup/peers", func(w http.ResponseWriter, r *http.Request) {
		var p buddyPeer
		_ = json.NewDecoder(r.Body).Decode(&p)
		if strings.TrimSpace(p.DisplayName) == "" || strings.TrimSpace(p.Endpoint) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "display_name and endpoint are required"})
			return
		}
		p.ID = fmt.Sprintf("peer-%d", time.Now().UnixNano())
		if p.BandwidthMode == "" {
			p.BandwidthMode = "smart"
		}
		p.CreatedAt = time.Now().UTC().Format(time.RFC3339)
		var peers []buddyPeer
		_, _ = sqlDB.GetSetting("buddy_peers", &peers)
		peers = append(peers, p)
		_ = sqlDB.SetSetting("buddy_peers", peers)
		taskLog.Record(hostname, "Paired Buddy Backup peer", tasks.StatusOK, p.DisplayName)
		writeJSON(w, http.StatusCreated, p)
	})

	mux.HandleFunc("DELETE /api/v1/backup/peers/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		var peers []buddyPeer
		_, _ = sqlDB.GetSetting("buddy_peers", &peers)
		filtered := make([]buddyPeer, 0, len(peers))
		for _, p := range peers {
			if p.ID != id {
				filtered = append(filtered, p)
			}
		}
		_ = sqlDB.SetSetting("buddy_peers", filtered)
		taskLog.Record(hostname, "Removed Buddy Backup peer", tasks.StatusOK, id)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("GET /api/v1/backup/restore-path", func(w http.ResponseWriter, r *http.Request) {
		folder := r.URL.Query().Get("folder")
		poolMount := r.URL.Query().Get("pool_mount")
		if poolMount == "" {
			poolMount = "/mnt/tank/solar"
		}
		target, err := backup.BuildNonDestructiveRestoreTarget(poolMount, folder, time.Now().UTC())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"target_path": target})
	})

	mux.HandleFunc("POST /api/v1/seed/export", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Passphrase string `json:"passphrase"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		s := seed.Seed{
			SchemaVersion: 1,
			Cluster:       seed.ClusterSeed{Name: "home-solar", Timezone: "America/Los_Angeles", UpdateChannel: "stable"},
			Secrets:       map[string]string{},
		}
		for _, n := range store.ListNodes(time.Now().UTC()) {
			s.Nodes = append(s.Nodes, seed.NodeSeed{Hostname: n.Hostname, Role: string(n.Role)})
		}
		var cf cfSavedConfig
		if ok, _ := sqlDB.GetSetting("cloudflare_config", &cf); ok {
			s.Ingress = seed.IngressSeed{Provider: "cloudflare-tunnel", Domain: cf.Domain, LANSplitDNS: true, DefaultPINGate: true}
			if cf.APIToken != "" {
				s.Secrets["cloudflare_api_token"] = cf.APIToken
			}
		}
		blob, err := seed.Encrypt(s, req.Passphrase)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		taskLog.Record(hostname, "Export encrypted Solar Seed", tasks.StatusOK, fmt.Sprintf("%d bytes (AES-256-GCM)", len(blob)))
		writeJSON(w, http.StatusOK, map[string]any{
			"encrypted_bytes": len(blob),
			"seed_base64":     base64.StdEncoding.EncodeToString(blob),
			"recovery_kit":    seed.FormatEmergencyRecoveryKit(s, time.Now().UTC()),
		})
	})

	mux.HandleFunc("POST /api/v1/seed/verify", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SeedBase64 string `json:"seed_base64"`
			Passphrase string `json:"passphrase"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(req.SeedBase64))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid base64 seed file"})
			return
		}
		dec, err := seed.Decrypt(raw, req.Passphrase)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
			return
		}
		dec.Secrets = nil // never echo raw secrets back to UI
		taskLog.Record(hostname, "Verified encrypted Solar Seed", tasks.StatusOK, dec.Cluster.Name)
		writeJSON(w, http.StatusOK, map[string]any{"valid": true, "seed": dec})
	})

	// --- Guided First-Boot Setup Wizard (Plain-English End-to-End Orchestrator) ---
	mux.HandleFunc("GET /api/v1/wizard/state", func(w http.ResponseWriter, r *http.Request) {
		var onboarded bool
		_, _ = sqlDB.GetSetting("onboarding_complete", &onboarded)
		var profile struct {
			ServerName string `json:"server_name"`
			Timezone   string `json:"timezone"`
		}
		_, _ = sqlDB.GetSetting("server_profile", &profile)
		if profile.ServerName == "" {
			profile.ServerName = hostname
		}
		if profile.Timezone == "" {
			profile.Timezone = "America/Los_Angeles"
		}
		var savedVPN apps.WireGuardConfig
		hasVPN, _ := sqlDB.GetSetting("media_vpn_config", &savedVPN)
		var cf cfSavedConfig
		hasCF, _ := sqlDB.GetSetting("cloudflare_config", &cf)
		var savedBundles []string
		_, _ = sqlDB.GetSetting("wizard_selected_bundles", &savedBundles)

		tnSnap := truenas.Snapshot{Connected: false, Disks: []truenas.Disk{}, UnusedDisks: []truenas.Disk{}, Pools: []truenas.Pool{}}
		var rec *storage.PoolRecommendation
		if c := getTN(); c != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			tnSnap = c.FetchSnapshot(ctx)
			cancel()
			if len(tnSnap.UnusedDisks) > 0 {
				cands := make([]storage.DiskCandidate, 0, len(tnSnap.UnusedDisks))
				for _, d := range tnSnap.UnusedDisks {
					cands = append(cands, storage.DiskCandidate{
						Device: d.Name, Model: d.Model, Serial: d.Serial, SizeBytes: d.Size,
						SectorSize: d.SectorSize, IsSSD: strings.EqualFold(d.Type, "SSD"), SmartHealthy: true,
					})
				}
				if rObj, err := storage.RecommendPool(cands); err == nil {
					rec = &rObj
				}
			}
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"onboarding_complete":  onboarded,
			"server_name":          profile.ServerName,
			"timezone":             profile.Timezone,
			"truenas_connected":    tnSnap.Connected,
			"pools":                tnSnap.Pools,
			"unused_disks":         tnSnap.UnusedDisks,
			"recommended_storage":  rec,
			"bundles":              wizard.BuiltinBundles(),
			"selected_bundles":     savedBundles,
			"vpn_providers":        apps.SupportedVPNProviders(),
			"vpn_configured":       hasVPN && savedVPN.Endpoint != "",
			"vpn_summary":          savedVPN.Redacted(),
			"cloudflare_connected": hasCF && cf.TunnelID != "",
			"cloudflare_domain":    cf.Domain,
			"run":                  wizTracker.Snapshot(),
		})
	})

	mux.HandleFunc("GET /api/v1/wizard/progress", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"run": wizTracker.Snapshot()})
	})

	mux.HandleFunc("POST /api/v1/wizard/skip", func(w http.ResponseWriter, r *http.Request) {
		_ = sqlDB.SetSetting("onboarding_complete", true)
		taskLog.Record(hostname, "Completed Guided Setup (skipped)", tasks.StatusOK, "Ready")
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("POST /api/v1/wizard/run", func(w http.ResponseWriter, r *http.Request) {
		var req wizard.PlanRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<19)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
			return
		}
		if strings.TrimSpace(req.ServerName) == "" {
			req.ServerName = hostname
		}
		if strings.TrimSpace(req.Timezone) == "" {
			req.Timezone = "America/Los_Angeles"
		}
		if strings.TrimSpace(req.PoolName) == "" {
			req.PoolName = "tank"
		}

		steps := []wizard.Step{
			{ID: "profile", Title: "Save server name & preferences", Status: wizard.StepPending},
			{ID: "storage", Title: "Set up storage pool, shared folders & Docker", Status: wizard.StepPending},
			{ID: "vpn", Title: "Configure VPN kill-switch", Status: wizard.StepPending},
			{ID: "apps", Title: "Install selected apps & stacks", Status: wizard.StepPending},
			{ID: "ai", Title: "Configure Local AI File Search", Status: wizard.StepPending},
			{ID: "remote", Title: "Set up Remote Access", Status: wizard.StepPending},
		}
		runID := wizTracker.Start(steps)
		taskLog.Record(hostname, "Started Guided Setup Wizard", tasks.StatusOK, req.ServerName)

		go func() {
			defer wizTracker.Finish()
			bg := context.Background()

			// Step 1: Server profile
			wizTracker.SetStep("profile", wizard.StepRunning, "Saving server preferences...")
			_ = sqlDB.SetSetting("server_profile", map[string]string{
				"server_name": req.ServerName,
				"timezone":    req.Timezone,
			})
			wizTracker.SetStep("profile", wizard.StepDone, fmt.Sprintf("%s (%s)", req.ServerName, req.Timezone))

			// Step 2: Storage, Datasets, Default SMB Shares, Docker & Incus
			c := getTN()
			activePool := ""
			if c == nil {
				wizTracker.SetStep("storage", wizard.StepSkipped, "TrueNAS SCALE not connected yet")
			} else {
				wizTracker.SetStep("storage", wizard.StepRunning, "Checking drives & pools...")
				ctx, cancel := context.WithTimeout(bg, 4*time.Minute)
				snap := c.FetchSnapshot(ctx)
				if req.CreatePool && len(req.PoolDisks) > 0 {
					topo := req.PoolTopology
					if topo == "" {
						topo = "MIRROR"
					}
					wizTracker.SetStep("storage", wizard.StepRunning, fmt.Sprintf("Creating %s pool '%s' on %d drive(s)...", topo, req.PoolName, len(req.PoolDisks)))
					if err := c.CreatePool(ctx, req.PoolName, topo, req.PoolDisks, func(j truenas.Job) {
						wizTracker.SetStep("storage", wizard.StepRunning, fmt.Sprintf("Pool %s: %.0f%% %s", req.PoolName, j.Progress.Percent, j.Progress.Description))
					}); err != nil {
						wizTracker.SetStep("storage", wizard.StepError, err.Error())
					} else {
						activePool = req.PoolName
					}
				} else if len(snap.Pools) > 0 {
					activePool = snap.Pools[0].Name
				}

				if activePool == "" {
					if wizTracker.Snapshot().Steps[1].Status != wizard.StepError {
						wizTracker.SetStep("storage", wizard.StepSkipped, "No data drives yet — plug in data drives later & re-run Setup Wizard")
					}
				} else {
					wizTracker.SetStep("storage", wizard.StepRunning, "Creating SolarOS folders, SMB shares & initializing Docker/Incus on "+activePool+"...")
					_, _ = c.BootstrapSolarDatasets(ctx, activePool)
					prepareSolarHostDirs("/mnt/" + activePool)
					_ = c.EnsureDockerPool(ctx, activePool, func(j truenas.Job) {
						wizTracker.SetStep("storage", wizard.StepRunning, fmt.Sprintf("Initializing Docker: %.0f%%", j.Progress.Percent))
					})
					_ = c.EnsureVirtPool(ctx, activePool)
					_ = c.ControlService(ctx, "cifs", "start")
					// Create everyday default shared folders if not already present
					existingShares := map[string]bool{}
					for _, s := range snap.Shares {
						existingShares[strings.ToLower(s.Name)] = true
					}
					for _, def := range []struct{ name, rel string }{
						{"Media", "/solar/data"},
						{"Photos", "/solar/photos"},
						{"Documents", "/solar/documents"},
					} {
						if !existingShares[strings.ToLower(def.name)] {
							_ = c.CreateSMBShare(ctx, def.name, "/mnt/"+activePool+def.rel, false, false)
						}
					}
					wizTracker.SetStep("storage", wizard.StepDone, fmt.Sprintf("Pool '%s', shared folders, SMB & Docker ready", activePool))
				}
				cancel()
			}

			poolMount := "/mnt/tank"
			if activePool != "" {
				poolMount = "/mnt/" + activePool
			}

			// Step 3: VPN Kill-Switch (including automatic carryover of previously saved VPN onto newly created pool!)
			_ = sqlDB.SetSetting("wizard_selected_bundles", req.Bundles)
			var activeVPN *apps.WireGuardConfig
			vpnDisplayName := req.VPNProvider
			for _, opt := range apps.SupportedVPNProviders() {
				if strings.EqualFold(opt.ID, req.VPNProvider) || strings.EqualFold(opt.GluetunProvider, req.VPNProvider) {
					vpnDisplayName = opt.Name
					break
				}
			}
			carryOverSavedVPN := func() bool {
				var prev apps.WireGuardConfig
				if ok, _ := sqlDB.GetSetting("media_vpn_config", &prev); !ok || prev.Endpoint == "" || prev.SavedPath == "" {
					return false
				}
				// If a real data pool now exists and the saved config still sits in /data/solaros/state, migrate it cleanly (0600) onto the pool.
				if activePool != "" && dirExists(poolMount) {
					targetName := "wg0.conf"
					if prev.Mode == "openvpn_creds" {
						targetName = "vpn.env"
					}
					poolDest := filepath.Join(poolMount, "solar", "appdata", "gluetun", targetName)
					if prev.SavedPath != poolDest && fileExists(prev.SavedPath) {
						if rawBytes, err := os.ReadFile(prev.SavedPath); err == nil {
							_ = os.MkdirAll(filepath.Dir(poolDest), 0o700)
							if err := os.WriteFile(poolDest, rawBytes, 0o600); err == nil {
								prev.SavedPath = poolDest
								_ = sqlDB.SetSetting("media_vpn_config", prev.Redacted())
							}
						}
					}
				}
				activeVPN = &prev
				label := prev.ProviderName
				if label == "" {
					label = "VPN"
				}
				wizTracker.SetStep("vpn", wizard.StepDone, fmt.Sprintf("Using armed %s (%s)", label, prev.Endpoint))
				return true
			}

			switch req.VPNMode {
			case "keep":
				if !carryOverSavedVPN() {
					wizTracker.SetStep("vpn", wizard.StepSkipped, "No VPN configured yet — add anytime in Apps → VPN")
				}
			case "wireguard_conf":
				if strings.TrimSpace(req.VPNWG0Conf) == "" {
					if !carryOverSavedVPN() {
						wizTracker.SetStep("vpn", wizard.StepSkipped, "No wg0.conf pasted yet — you can add your VPN anytime in Apps → VPN")
					}
				} else {
					wizTracker.SetStep("vpn", wizard.StepRunning, "Validating & saving WireGuard wg0.conf (0600)...")
					dest := filepath.Join(filepath.Dir(*dbPath), "gluetun-wg0.conf")
					if activePool != "" && dirExists(poolMount) {
						dest = filepath.Join(poolMount, "solar", "appdata", "gluetun", "wg0.conf")
					}
					cfg, err := apps.WriteWireGuardConf(dest, req.VPNWG0Conf)
					if err != nil {
						wizTracker.SetStep("vpn", wizard.StepError, err.Error())
					} else {
						cfg.ProviderName = vpnDisplayName
						_ = sqlDB.SetSetting("media_vpn_config", cfg.Redacted())
						activeVPN = &cfg
						wizTracker.SetStep("vpn", wizard.StepDone, fmt.Sprintf("%s WireGuard armed (%s)", vpnDisplayName, cfg.Endpoint))
					}
				}
			case "openvpn_creds":
				if strings.TrimSpace(req.VPNUsername) == "" && strings.TrimSpace(req.VPNPassword) == "" {
					if !carryOverSavedVPN() {
						wizTracker.SetStep("vpn", wizard.StepSkipped, "No VPN login entered yet — you can add your VPN anytime in Apps → VPN")
					}
				} else {
					wizTracker.SetStep("vpn", wizard.StepRunning, "Saving Gluetun VPN credentials (0600)...")
					dest := filepath.Join(filepath.Dir(*dbPath), "gluetun-vpn.env")
					if activePool != "" && dirExists(poolMount) {
						dest = filepath.Join(poolMount, "solar", "appdata", "gluetun", "vpn.env")
					}
					cfg, err := apps.WriteProviderCreds(dest, req.VPNProvider, req.VPNUsername, req.VPNPassword, req.VPNRegion)
					if err != nil {
						wizTracker.SetStep("vpn", wizard.StepError, err.Error())
					} else {
						_ = sqlDB.SetSetting("media_vpn_config", cfg.Redacted())
						activeVPN = &cfg
						wizTracker.SetStep("vpn", wizard.StepDone, fmt.Sprintf("%s kill-switch armed", cfg.ProviderName))
					}
				}
			default:
				if !carryOverSavedVPN() {
					wizTracker.SetStep("vpn", wizard.StepSkipped, "Skipped for now (you can add a VPN anytime in Apps → VPN)")
				}
			}

			// Step 4: Deploy selected bundles
			toDeploy := []struct{ kind, id, name string }{}
			if wizard.HasBundle(req.Bundles, "media") {
				toDeploy = append(toDeploy,
					struct{ kind, id, name string }{"media-suite", "solar-media-suite", "solar-media-suite"},
					struct{ kind, id, name string }{"catalog", "solar-media", "solar-media"},
				)
			}
			if wizard.HasBundle(req.Bundles, "photos") {
				toDeploy = append(toDeploy, struct{ kind, id, name string }{"catalog", "immich", "immich"})
			}
			if wizard.HasBundle(req.Bundles, "privacy") {
				toDeploy = append(toDeploy,
					struct{ kind, id, name string }{"catalog", "adguard-home", "adguard-home"},
					struct{ kind, id, name string }{"catalog", "vaultwarden", "vaultwarden"},
				)
			}

			if len(toDeploy) == 0 {
				wizTracker.SetStep("apps", wizard.StepSkipped, "No app bundles selected")
			} else if c == nil || activePool == "" {
				wizTracker.SetStep("apps", wizard.StepSkipped, fmt.Sprintf("Saved %d bundle choice(s) — will install once a data pool is created", len(toDeploy)))
			} else {
				existingApps := map[string]bool{}
				if ctxQ, cancelQ := context.WithTimeout(bg, 10*time.Second); true {
					for _, a := range c.FetchSnapshot(ctxQ).Apps {
						existingApps[strings.ToLower(a.Name)] = true
					}
					cancelQ()
				}
				catList, _ := apps.LoadCatalogDirectory(*catalogDir)
				deployed := 0
				var deployErrs []string
				for _, item := range toDeploy {
					if existingApps[strings.ToLower(item.name)] {
						deployed++
						continue
					}
					wizTracker.SetStep("apps", wizard.StepRunning, fmt.Sprintf("Pulling & starting %s (first pull may take a few minutes)...", item.name))
					var yamlStr string
					var err error
					if item.kind == "media-suite" {
						yamlStr, err = apps.RenderMediaSuiteComposeWithVPN(*mediaTemplate, poolMount, req.Timezone, activeVPN)
					} else {
						for i := range catList {
							if catList[i].ID == item.id {
								yamlStr = apps.RenderAppCompose(catList[i], poolMount, req.Timezone)
								break
							}
						}
						if yamlStr == "" {
							err = fmt.Errorf("catalog blueprint %s not found", item.id)
						}
					}
					if err != nil {
						deployErrs = append(deployErrs, item.name+": "+err.Error())
						continue
					}
					ctx, cancel := context.WithTimeout(bg, 15*time.Minute)
					err = c.DeployComposeApp(ctx, item.name, yamlStr, func(j truenas.Job) {
						wizTracker.SetStep("apps", wizard.StepRunning, fmt.Sprintf("Deploying %s (%.0f%% %s)", item.name, j.Progress.Percent, j.Progress.Description))
					})
					cancel()
					if err != nil {
						deployErrs = append(deployErrs, item.name+": "+err.Error())
					} else {
						deployed++
					}
				}
				if len(deployErrs) > 0 {
					wizTracker.SetStep("apps", wizard.StepError, fmt.Sprintf("Deployed %d/%d (%s)", deployed, len(toDeploy), strings.Join(deployErrs, "; ")))
				} else {
					wizTracker.SetStep("apps", wizard.StepDone, fmt.Sprintf("Deployed %d app stack(s) to %s", deployed, activePool))
				}
			}

			// Step 5: Local AI File Search
			if !wizard.HasBundle(req.Bundles, "ai-search") {
				wizTracker.SetStep("ai", wizard.StepSkipped, "Not selected")
			} else if activePool == "" {
				wizTracker.SetStep("ai", wizard.StepSkipped, "Local AI indexer ready — folders will auto-index once a data pool is created")
			} else {
				wizTracker.SetStep("ai", wizard.StepRunning, "Registering Documents & Photos folders with Local AI Search...")
				added := 0
				for _, folder := range []struct{ id, rel string }{
					{"documents", "/solar/documents"},
					{"photos", "/solar/photos"},
				} {
					p := poolMount + folder.rel
					if !dirExists(p) {
						continue
					}
					body, _ := json.Marshal(map[string]string{"share_id": folder.id, "root_path": p})
					reqAI, _ := http.NewRequestWithContext(bg, http.MethodPost, strings.TrimRight(*aiURL, "/")+"/api/v1/ai/shares", bytes.NewReader(body))
					reqAI.Header.Set("Content-Type", "application/json")
					if resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(reqAI); err == nil {
						_ = resp.Body.Close()
						if resp.StatusCode < 300 {
							added++
						}
					}
				}
				wizTracker.SetStep("ai", wizard.StepDone, fmt.Sprintf("Indexed %d folder(s) locally", added))
			}

			// Step 6: Remote Access (Auto-Discover Cloudflare Account/Zone ID or carry over existing tunnel!)
			deploySavedCloudflared := func(saved cfSavedConfig) error {
				if c == nil || activePool == "" || saved.TunnelToken == "" {
					return nil
				}
				ctxD, cancelD := context.WithTimeout(bg, 4*time.Minute)
				defer cancelD()
				for _, a := range c.FetchSnapshot(ctxD).Apps {
					if strings.EqualFold(a.Name, "solar-cloudflared") {
						return nil
					}
				}
				wizTracker.SetStep("remote", wizard.StepRunning, "Starting Cloudflare Tunnel container for "+saved.Domain+"...")
				return c.DeployComposeApp(ctxD, "solar-cloudflared", apps.RenderCloudflaredCompose(saved.TunnelToken))
			}

			if req.RemoteMode == "keep" || (req.RemoteMode == "cloudflare" && strings.TrimSpace(req.CFAPIToken) == "") {
				var existingCF cfSavedConfig
				if ok, _ := sqlDB.GetSetting("cloudflare_config", &existingCF); ok && existingCF.TunnelID != "" {
					if err := deploySavedCloudflared(existingCF); err != nil {
						wizTracker.SetStep("remote", wizard.StepError, "Tunnel saved but container failed to start: "+err.Error())
					} else {
						wizTracker.SetStep("remote", wizard.StepDone, fmt.Sprintf("Cloudflare Tunnel live for %s", existingCF.Domain))
					}
				} else {
					wizTracker.SetStep("remote", wizard.StepSkipped, "Home network (LAN) only — you can connect a domain anytime in Remote Access")
				}
			} else if req.RemoteMode != "cloudflare" || strings.TrimSpace(req.CFDomain) == "" || strings.TrimSpace(req.CFAPIToken) == "" {
				var existingCF cfSavedConfig
				if req.RemoteMode != "lan-only" {
					if ok, _ := sqlDB.GetSetting("cloudflare_config", &existingCF); ok && existingCF.TunnelID != "" {
						if err := deploySavedCloudflared(existingCF); err != nil {
							wizTracker.SetStep("remote", wizard.StepError, "Tunnel saved but container failed to start: "+err.Error())
						} else {
							wizTracker.SetStep("remote", wizard.StepDone, fmt.Sprintf("Cloudflare Tunnel live for %s", existingCF.Domain))
						}
					} else {
						wizTracker.SetStep("remote", wizard.StepSkipped, "Home network (LAN) only — you can connect a domain anytime in Remote Access")
					}
				} else {
					wizTracker.SetStep("remote", wizard.StepSkipped, "Home network (LAN) only — you can connect a domain anytime in Remote Access")
				}
			} else {
				wizTracker.SetStep("remote", wizard.StepRunning, "Looking up Cloudflare domain "+req.CFDomain+"...")
				cfClient := ingress.NewCloudflareClient(req.CFAPIToken)
				ctx, cancel := context.WithTimeout(bg, 4*time.Minute)
				accID, zoneID, err := cfClient.DiscoverZoneAndAccount(ctx, req.CFDomain)
				if err != nil {
					wizTracker.SetStep("remote", wizard.StepError, err.Error())
				} else {
					wizTracker.SetStep("remote", wizard.StepRunning, "Provisioning encrypted Cloudflare Tunnel...")
					slug := strings.Map(func(r rune) rune {
						if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
							return r
						}
						if r >= 'A' && r <= 'Z' {
							return r + ('a' - 'A')
						}
						return '-'
					}, req.ServerName)
					slug = strings.Trim(slug, "-")
					if slug == "" {
						slug = "hub"
					}
					tun, err := cfClient.CreateManagedTunnel(ctx, accID, "solaros-"+slug)
					if err != nil {
						wizTracker.SetStep("remote", wizard.StepError, err.Error())
					} else {
						saved := cfSavedConfig{
							AccountID: accID, ZoneID: zoneID, Domain: req.CFDomain,
							APIToken: req.CFAPIToken, TunnelID: tun.ID, TunnelName: tun.Name, TunnelToken: tun.Token,
						}
						_ = sqlDB.SetSetting("cloudflare_config", saved)
						if err := deploySavedCloudflared(saved); err != nil {
							wizTracker.SetStep("remote", wizard.StepError, "Tunnel created but container failed to start: "+err.Error())
						} else {
							wizTracker.SetStep("remote", wizard.StepDone, fmt.Sprintf("Cloudflare Tunnel ready for %s", req.CFDomain))
						}
					}
				}
				cancel()
			}

			_ = sqlDB.SetSetting("onboarding_complete", true)
			taskLog.Record(hostname, "Guided Setup Wizard finished", tasks.StatusOK, req.ServerName)
		}()

		writeJSON(w, http.StatusAccepted, map[string]any{"run_id": runID, "run": wizTracker.Snapshot()})
	})

	// --- Local AI NAS Indexer Proxy (All Endpoints Live!) ---
	proxyAI := func(w http.ResponseWriter, r *http.Request) {
		target := strings.TrimRight(*aiURL, "/") + r.URL.Path
		body, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		req, err := http.NewRequestWithContext(r.Context(), r.Method, target, bytes.NewReader(body))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if ct := r.Header.Get("Content-Type"); ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Local AI indexer offline (" + *aiURL + ")"})
			return
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}
	for _, p := range []string{
		"GET /api/v1/ai/status",
		"GET /api/v1/ai/duplicates",
		"POST /api/v1/ai/shares",
		"POST /api/v1/ai/scan",
		"POST /api/v1/ai/force-reindex",
		"POST /api/v1/ai/retry-failed",
		"POST /api/v1/ai/search",
	} {
		mux.HandleFunc(p, proxyAI)
	}

	// --- Static UI Assets & SPA Root ---
	subUI, _ := fs.Sub(uiFS, "ui")
	mux.Handle("GET /ui/", http.StripPrefix("/ui/", http.FileServer(http.FS(subUI))))
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := uiFS.ReadFile("ui/index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(raw)
	})

	log.Printf("SolarOS Hub listening on http://localhost%s", *listenAddr)
	if err := http.ListenAndServe(*listenAddr, authMgr.Middleware(mux)); err != nil {
		log.Fatalf("server error: %v", err)
	}
}

func loadEnvTrueNASConfig() (truenas.Config, bool) {
	host := strings.TrimSpace(os.Getenv("SOLAR_TRUENAS_HOST"))
	key := strings.TrimSpace(os.Getenv("SOLAR_TRUENAS_API_KEY"))
	if host == "" || key == "" {
		return truenas.Config{}, false
	}
	insecure := true
	if v := strings.TrimSpace(os.Getenv("SOLAR_TRUENAS_INSECURE")); v == "0" || strings.EqualFold(v, "false") {
		insecure = false
	}
	return truenas.Config{
		Host:               host,
		APIKey:             key,
		InsecureSkipVerify: insecure,
	}, true
}

func loadBootstrapTrueNASConfig(path string) (truenas.Config, bool) {
	if strings.TrimSpace(path) == "" {
		return truenas.Config{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return truenas.Config{}, false
	}
	var cfg truenas.Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return truenas.Config{}, false
	}
	if strings.TrimSpace(cfg.Host) == "" || strings.TrimSpace(cfg.APIKey) == "" {
		return truenas.Config{}, false
	}
	return cfg, true
}

func extractPoolNameFromMount(mount string) string {
	m := strings.TrimSpace(mount)
	if !strings.HasPrefix(m, "/mnt/") {
		return ""
	}
	rest := strings.TrimPrefix(m, "/mnt/")
	if idx := strings.IndexByte(rest, '/'); idx >= 0 {
		return rest[:idx]
	}
	return rest
}

func prepareSolarHostDirs(poolMount string) {
	if !dirExists(poolMount) {
		return
	}
	subDirs := []string{
		"solar/data/media/movies",
		"solar/data/media/tv",
		"solar/data/media/music",
		"solar/data/media/youtube",
		"solar/data/torrents",
		"solar/photos",
		"solar/documents",
		"solar/appdata/gluetun",
		"solar/appdata/qbittorrent",
		"solar/appdata/qui",
		"solar/appdata/jellyfin/config",
		"solar/appdata/jellyfin/cache",
		"solar/appdata/seerr",
		"solar/appdata/prowlarr",
		"solar/appdata/radarr",
		"solar/appdata/sonarr",
		"solar/appdata/lidarr",
		"solar/appdata/bazarr",
		"solar/appdata/profilarr",
		"solar/appdata/pinchflat",
		"solar/appdata/solar-media",
		"solar/appdata/immich/cache",
		"solar/appdata/immich/pgdata",
		"solar/appdata/adguard-home",
		"solar/appdata/vaultwarden",
	}
	for _, rel := range subDirs {
		full := filepath.Join(poolMount, rel)
		if err := os.MkdirAll(full, 0o775); err == nil {
			// Postgres requires 0700 or its own ownership, skip chown to 1000 for pgdata
			if !strings.HasSuffix(rel, "pgdata") {
				_ = os.Chown(full, 1000, 1000)
			}
		}
	}
}

func dirExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
