package main

import (
	"bufio"
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/solarr-hub/solar-os/internal/apps"
	"github.com/solarr-hub/solar-os/internal/arcade"
	"github.com/solarr-hub/solar-os/internal/backup"
	"github.com/solarr-hub/solar-os/internal/cluster"
	"github.com/solarr-hub/solar-os/internal/db"
	"github.com/solarr-hub/solar-os/internal/health"
	"github.com/solarr-hub/solar-os/internal/ingress"
	"github.com/solarr-hub/solar-os/internal/ripcleaner"
	"github.com/solarr-hub/solar-os/internal/seed"
	"github.com/solarr-hub/solar-os/internal/storage"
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

	pinGate := ingress.NewPINGate()
	modrinth := arcade.NewModrinthClient()
	var trackedDevices []ingress.DeviceRequest

	refreshHub := func() {
		store.UpsertLocalHub(hostname, *listenAddr, collectLocalStats())
	}
	refreshHub()
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			refreshHub()
		}
	}()

	mux := http.NewServeMux()

	// Health
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "ok",
			"service": "solar-hub",
			"version": "1.0.0-rc1",
		})
	})

	// Cluster API
	mux.HandleFunc("GET /api/v1/cluster/nodes", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"nodes": store.ListNodes(time.Now().UTC())})
	})
	mux.HandleFunc("POST /api/v1/cluster/tokens", func(w http.ResponseWriter, r *http.Request) {
		tok, err := store.CreateToken(15 * time.Minute)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		_ = sqlDB.RecordAudit("admin", "mint_join_token", tok.Token, "{}")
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
		_ = sqlDB.RecordAudit("agent", "cluster_join", req.Hostname, "{}")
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

	// Storage Engine Recommendation API
	mux.HandleFunc("GET /api/v1/storage/recommendation", func(w http.ResponseWriter, r *http.Request) {
		sampleDisks := []storage.DiskCandidate{
			storage.InspectCandidate(storage.DiskCandidate{Device: "/dev/nvme0n1", Model: "SolarOS Boot NVMe", SizeBytes: 256_000_000_000, SectorSize: 512, IsSSD: true, IsBoot: true, SmartHealthy: true, TemperatureC: 38}),
			storage.InspectCandidate(storage.DiskCandidate{Device: "/dev/sdb", Model: "Seagate Exos X16", SizeBytes: 4_000_000_000_000, SectorSize: 512, SmartHealthy: true, TemperatureC: 34}),
			storage.InspectCandidate(storage.DiskCandidate{Device: "/dev/sdc", Model: "Seagate Exos X16", SizeBytes: 4_000_000_000_000, SectorSize: 512, SmartHealthy: true, TemperatureC: 35}),
			storage.InspectCandidate(storage.DiskCandidate{Device: "/dev/sdd", Model: "HGST Enterprise SAS", SizeBytes: 4_000_000_000_000, SectorSize: 520, SmartHealthy: true, TemperatureC: 36}),
		}
		rec, _ := storage.RecommendPool(sampleDisks)
		writeJSON(w, http.StatusOK, map[string]any{"disks": sampleDisks, "recommendation": rec})
	})

	// 3-Tier App + Game Server Catalog
	mux.HandleFunc("GET /api/v1/catalog", func(w http.ResponseWriter, r *http.Request) {
		appList, _ := apps.LoadCatalogDirectory(*catalogDir)
		writeJSON(w, http.StatusOK, map[string]any{
			"apps":  appList,
			"games": arcade.BuiltinGameBlueprints(),
		})
	})

	// Live Modrinth Mod Search Proxy
	mux.HandleFunc("GET /api/v1/arcade/mods/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		loader := r.URL.Query().Get("loader")
		ver := r.URL.Query().Get("version")
		hits, err := modrinth.SearchMods(r.Context(), q, loader, ver, 6)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"hits": hits})
	})

	// Rip Cleaner Preview
	mux.HandleFunc("POST /api/v1/ripcleaner/preview", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Filename string `json:"filename"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		writeJSON(w, http.StatusOK, ripcleaner.CleanFilename(req.Filename, ""))
	})

	// VMs & 1-Click GPU Passthrough Safety Evaluation
	mux.HandleFunc("GET /api/v1/vms/catalog", func(w http.ResponseWriter, r *http.Request) {
		gpus, _ := vms.EvaluateGPUCards(true, false, []vms.PCIDevice{
			{Address: "0000:00:02.0", ClassCode: "0x030000", Name: "Intel QuickSync iGPU (Host/Jellyfin)", IOMMUGroup: 1, Driver: "i915"},
			{Address: "0000:01:00.0", ClassCode: "0x030000", Name: "Discrete AI / Gaming GPU", IOMMUGroup: 12, Driver: "nvidia"},
			{Address: "0000:01:00.1", ClassCode: "0x040300", Name: "GPU HDMI Audio", IOMMUGroup: 12, Driver: "snd_hda_intel"},
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"templates": vms.CuratedVMTemplates(),
			"gpus":      gpus,
		})
	})
	mux.HandleFunc("POST /api/v1/vms/detect-iso", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ISO string `json:"iso"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		writeJSON(w, http.StatusOK, vms.DetectCustomISOProfile(req.ISO))
	})

	// Solar Anywhere Route Safety & Smart TV Device Approval Queue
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
		writeJSON(w, http.StatusOK, map[string]any{"safe": true, "message": "Route passes SolarOS Zero-Trust security invariants."})
	})
	mux.HandleFunc("GET /api/v1/ingress/devices", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"devices": trackedDevices})
	})
	mux.HandleFunc("POST /api/v1/ingress/devices/request", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Label       string `json:"label"`
			Fingerprint string `json:"fingerprint"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		d := pinGate.RequestDeviceApproval("dev-"+req.Fingerprint, "route-watch", req.Fingerprint, req.Label, r.RemoteAddr)
		found := false
		for i := range trackedDevices {
			if trackedDevices[i].Fingerprint == d.Fingerprint {
				trackedDevices[i] = d
				found = true
			}
		}
		if !found {
			trackedDevices = append(trackedDevices, d)
		}
		writeJSON(w, http.StatusCreated, d)
	})
	mux.HandleFunc("POST /api/v1/ingress/devices/status", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Fingerprint string `json:"fingerprint"`
			Status      string `json:"status"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		pinGate.SetDeviceStatus(req.Fingerprint, req.Status)
		for i := range trackedDevices {
			if trackedDevices[i].Fingerprint == req.Fingerprint {
				trackedDevices[i].Status = req.Status
			}
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	// 20-Point Hardware Diagnostics
	mux.HandleFunc("POST /api/v1/diagnostics/run", func(w http.ResponseWriter, r *http.Request) {
		rep := health.EvaluateDiagnostics(health.NodeTelemetrySnapshot{
			NodeID:              "hub-local",
			ZFSHealth:           "ONLINE",
			ZFSCapacityPct:      42,
			BootFreePct:         68,
			SmartAllPassed:      true,
			MaxHDDTempC:         35,
			MaxNVMeTempC:        41,
			MaxCPUTempC:         49,
			MaxGPUTempC:         45,
			UPSPresent:          true,
			UPSChargePct:        100,
			SplitDNSHealthy:     true,
			NTPSynced:           true,
			DockerHealthy:       true,
			IncusHealthy:        true,
			VPNKillSwitchOK:     true,
			HardwareIdentifiers: []string{hostname},
		})
		writeJSON(w, http.StatusOK, rep)
	})

	// Solar Seed Encryption & Buddy Backup Non-Destructive Restore Preview
	mux.HandleFunc("POST /api/v1/seed/preview", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Passphrase string `json:"passphrase"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		s := seed.Seed{
			SchemaVersion: 1,
			Cluster:       seed.ClusterSeed{Name: "home-solar", Timezone: "America/Los_Angeles", UpdateChannel: "stable"},
			Ingress:       seed.IngressSeed{Provider: "cloudflare-tunnel", Domain: "yourdomain.com", LANSplitDNS: true, DefaultPINGate: true},
		}
		for _, n := range store.ListNodes(time.Now().UTC()) {
			s.Nodes = append(s.Nodes, seed.NodeSeed{Hostname: n.Hostname, Role: string(n.Role)})
		}
		blob, err := seed.Encrypt(s, req.Passphrase)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"encrypted_bytes": len(blob),
			"recovery_kit":    seed.FormatEmergencyRecoveryKit(s, time.Now().UTC()),
		})
	})
	mux.HandleFunc("GET /api/v1/backup/restore-preview", func(w http.ResponseWriter, r *http.Request) {
		folder := r.URL.Query().Get("folder")
		target, err := backup.BuildNonDestructiveRestoreTarget("/mnt/solar", folder, time.Now().UTC())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"target_path": target})
	})

	// Proxy Local AI Search to solar-ai-indexer (:7075)
	mux.HandleFunc("POST /api/v1/ai/search", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		resp, err := (&http.Client{Timeout: 5 * time.Second}).Post(strings.TrimRight(*aiURL, "/")+"/api/v1/ai/search", "application/json", bytes.NewReader(body))
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "solar-ai-indexer is not running on " + *aiURL + " yet"})
			return
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	})

	// Embedded UIs: Command Deck (/) and Custom Media UI (/watch)
	mux.HandleFunc("GET /watch", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := uiFS.ReadFile("ui/media.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(raw)
	})
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := uiFS.ReadFile("ui/index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(raw)
	})

	// Support running from repo root or installed /opt/solaros path cleanly
	if _, err := os.Stat(*catalogDir); err != nil {
		if alt := filepath.Join("/opt/solaros", "catalog", "apps"); dirExists(alt) {
			*catalogDir = alt
		}
	}

	log.Printf("SolarOS Command Deck listening on http://localhost%s (Media UI: /watch)", *listenAddr)
	if err := http.ListenAndServe(*listenAddr, mux); err != nil {
		log.Fatalf("server error: %v", err)
	}
}

func dirExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func collectLocalStats() cluster.HardwareStats {
	totalMB, availMB := readLinuxMemInfo()
	return cluster.HardwareStats{
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		CPUCores:      runtime.NumCPU(),
		MemoryTotalMB: totalMB,
		MemoryAvailMB: availMB,
	}
}

func readLinuxMemInfo() (uint64, uint64) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	defer f.Close()

	var totalKB, availKB uint64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		v, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			totalKB = v
		case "MemAvailable:":
			availKB = v
		}
	}
	return totalKB / 1024, availKB / 1024
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
