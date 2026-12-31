package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/solarr-hub/solar-os/internal/apps"
	"github.com/solarr-hub/solar-os/internal/arcade"
	"github.com/solarr-hub/solar-os/internal/cluster"
	"github.com/solarr-hub/solar-os/internal/db"
	"github.com/solarr-hub/solar-os/internal/ingress"
	"github.com/solarr-hub/solar-os/internal/seed"
	"github.com/solarr-hub/solar-os/internal/tasks"
	"github.com/solarr-hub/solar-os/internal/telemetry"
	"github.com/solarr-hub/solar-os/internal/truenas"
	"github.com/solarr-hub/solar-os/internal/vms"
)

//go:embed ui/*
var uiFS embed.FS

func main() {
	listenAddr := flag.String("listen", ":7070", "HTTP address to bind solar-hub")
	statePath := flag.String("state", "cluster-state.json", "Path to persist cluster node registry")
	dbPath := flag.String("db", "solar.db", "Path to SQLite WAL database")
	catalogDir := flag.String("catalog", "catalog/apps", "Directory containing Tier 2 YAML app blueprints")
	aiURL := flag.String("ai-url", "http://127.0.0.1:7075", "Internal SolarOS AI Indexer URL")
	hostFlag := flag.String("hostname", "", "Override local Hub hostname")
	flag.Parse()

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

	store, err := cluster.NewStore(*statePath)
	if err != nil {
		log.Fatalf("failed to initialize cluster store: %v", err)
	}

	taskLog := tasks.NewLog(100)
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
	modrinth := arcade.NewModrinthClient()

	if _, err := os.Stat(*catalogDir); err != nil {
		if alt := filepath.Join("/opt/solaros", "catalog", "apps"); dirExists(alt) {
			*catalogDir = alt
		}
	}

	mux := http.NewServeMux()

	// Health & Real-Time OS Telemetry
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "service": "solar-hub"})
	})
	mux.HandleFunc("GET /api/v1/system/metrics", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, metrics.Snapshot())
	})
	mux.HandleFunc("GET /api/v1/tasks", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"tasks": taskLog.List()})
	})

	// Cluster Nodes & Pairing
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

	// Real TrueNAS SCALE WebSocket API Bridge (zero fake sample data!)
	mux.HandleFunc("POST /api/v1/truenas/connect", func(w http.ResponseWriter, r *http.Request) {
		var cfg truenas.Config
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&cfg); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json payload"})
			return
		}
		tid := taskLog.Start(hostname, "Connect TrueNAS SCALE ("+cfg.Host+")")
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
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

		taskLog.Finish(tid, tasks.StatusOK, "Connected to TrueNAS SCALE")
		writeJSON(w, http.StatusOK, snap)
	})

	mux.HandleFunc("GET /api/v1/truenas/snapshot", func(w http.ResponseWriter, r *http.Request) {
		tnMu.RLock()
		c := tnClient
		tnMu.RUnlock()
		if c == nil {
			writeJSON(w, http.StatusOK, truenas.Snapshot{
				Connected: false,
				Disks:     []truenas.Disk{},
				Pools:     []truenas.Pool{},
				Shares:    []truenas.SMBShare{},
				Apps:      []truenas.App{},
				Instances: []truenas.VirtInstance{},
				Alerts:    []truenas.Alert{},
			})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		writeJSON(w, http.StatusOK, c.FetchSnapshot(ctx))
	})

	mux.HandleFunc("POST /api/v1/truenas/shares", func(w http.ResponseWriter, r *http.Request) {
		tnMu.RLock()
		c := tnClient
		tnMu.RUnlock()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		var req struct {
			Name        string `json:"name"`
			Path        string `json:"path"`
			GuestOK     bool   `json:"guest_ok"`
			TimeMachine bool   `json:"time_machine"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		tid := taskLog.Start("truenas", "Create SMB share "+req.Name)
		if err := c.CreateSMBShare(r.Context(), req.Name, req.Path, req.GuestOK, req.TimeMachine); err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		taskLog.Finish(tid, tasks.StatusOK, req.Path)
		writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
	})

	mux.HandleFunc("POST /api/v1/truenas/apps/{name}/{action}", func(w http.ResponseWriter, r *http.Request) {
		tnMu.RLock()
		c := tnClient
		tnMu.RUnlock()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		name, action := r.PathValue("name"), r.PathValue("action")
		tid := taskLog.Start("truenas", "App "+action+": "+name)
		if err := c.AppAction(r.Context(), name, action); err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		taskLog.Finish(tid, tasks.StatusOK, "Completed")
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("POST /api/v1/truenas/vms/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
		tnMu.RLock()
		c := tnClient
		tnMu.RUnlock()
		if c == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "TrueNAS SCALE is not connected"})
			return
		}
		id, action := r.PathValue("id"), r.PathValue("action")
		tid := taskLog.Start("truenas", "Instance "+action+": "+id)
		if err := c.InstanceAction(r.Context(), id, action); err != nil {
			taskLog.Finish(tid, tasks.StatusError, err.Error())
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		taskLog.Finish(tid, tasks.StatusOK, "Completed")
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	// Real App, Game, and VM Catalogs
	mux.HandleFunc("GET /api/v1/catalog", func(w http.ResponseWriter, r *http.Request) {
		appList, _ := apps.LoadCatalogDirectory(*catalogDir)
		writeJSON(w, http.StatusOK, map[string]any{
			"apps":  appList,
			"games": arcade.BuiltinGameBlueprints(),
			"vms":   vms.CuratedVMTemplates(),
		})
	})
	mux.HandleFunc("POST /api/v1/catalog/wrap-compose", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			StackID string `json:"stack_id"`
			YAML    string `json:"yaml"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		norm, err := apps.WrapCustomCompose(req.StackID, "/mnt/solar/appdata", []byte(req.YAML))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"normalized_yaml": string(norm)})
	})
	mux.HandleFunc("GET /api/v1/arcade/mods/search", func(w http.ResponseWriter, r *http.Request) {
		hits, err := modrinth.SearchMods(r.Context(), r.URL.Query().Get("q"), r.URL.Query().Get("loader"), r.URL.Query().Get("version"), 8)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"hits": hits})
	})
	mux.HandleFunc("POST /api/v1/vms/detect-iso", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ISO string `json:"iso"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		writeJSON(w, http.StatusOK, vms.DetectCustomISOProfile(req.ISO))
	})
	mux.HandleFunc("POST /api/v1/ingress/validate", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			App      string `json:"app"`
			Mode     string `json:"mode"`
			AuthMode string `json:"auth_mode"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if err := ingress.ValidateRouteSafety(req.App, req.Mode, req.AuthMode); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"safe": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"safe": true})
	})

	// Encrypted Solar Seed Export
	mux.HandleFunc("POST /api/v1/seed/export", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Passphrase string `json:"passphrase"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		s := seed.Seed{
			SchemaVersion: 1,
			Cluster:       seed.ClusterSeed{Name: "home-solar", Timezone: "America/Los_Angeles", UpdateChannel: "stable"},
		}
		for _, n := range store.ListNodes(time.Now().UTC()) {
			s.Nodes = append(s.Nodes, seed.NodeSeed{Hostname: n.Hostname, Role: string(n.Role)})
		}
		blob, err := seed.Encrypt(s, req.Passphrase)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		taskLog.Record(hostname, "Export encrypted Solar Seed", tasks.StatusOK, "AES-256-GCM")
		writeJSON(w, http.StatusOK, map[string]any{
			"encrypted_bytes": len(blob),
			"recovery_kit":    seed.FormatEmergencyRecoveryKit(s, time.Now().UTC()),
		})
	})

	// Proxy Local AI Indexer
	mux.HandleFunc("POST /api/v1/ai/search", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		resp, err := (&http.Client{Timeout: 5 * time.Second}).Post(strings.TrimRight(*aiURL, "/")+"/api/v1/ai/search", "application/json", bytes.NewReader(body))
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "AI indexer offline"})
			return
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	})

	// Static UI assets (/ui/styles.css, /ui/app.js) and root SPA (/)
	subUI, _ := fs.Sub(uiFS, "ui")
	mux.Handle("GET /ui/", http.StripPrefix("/ui/", http.FileServer(http.FS(subUI))))
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := uiFS.ReadFile("ui/index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(raw)
	})

	log.Printf("SolarOS listening on http://localhost%s", *listenAddr)
	if err := http.ListenAndServe(*listenAddr, mux); err != nil {
		log.Fatalf("server error: %v", err)
	}
}

func dirExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
