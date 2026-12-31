package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/solarr-hub/solar-os/internal/cluster"
)

func main() {
	listenAddr := flag.String("listen", ":7070", "HTTP address to bind solar-hub")
	statePath := flag.String("state", "cluster-state.json", "Path to persist cluster state JSON")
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

	store, err := cluster.NewStore(*statePath)
	if err != nil {
		log.Fatalf("failed to initialize cluster store: %v", err)
	}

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
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "ok",
			"service": "solar-hub",
			"version": "0.1.0-phase0",
		})
	})

	mux.HandleFunc("GET /api/v1/cluster/nodes", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"nodes": store.ListNodes(time.Now().UTC()),
		})
	})

	mux.HandleFunc("POST /api/v1/cluster/tokens", func(w http.ResponseWriter, r *http.Request) {
		tok, err := store.CreateToken(15 * time.Minute)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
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
			status := http.StatusInternalServerError
			if errors.Is(err, cluster.ErrInvalidToken) {
				status = http.StatusUnauthorized
			}
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		log.Printf("node joined cluster: %s (%s) role=%s", req.Hostname, resp.NodeID, req.Role)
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
			status := http.StatusInternalServerError
			if errors.Is(err, cluster.ErrUnauthorized) {
				status = http.StatusUnauthorized
			} else if errors.Is(err, cluster.ErrNodeNotFound) {
				status = http.StatusNotFound
			}
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(phase0DashboardHTML))
	})

	log.Printf("SolarOS Hub (Phase 0) listening on %s", *listenAddr)
	if err := http.ListenAndServe(*listenAddr, mux); err != nil {
		log.Fatalf("server error: %v", err)
	}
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

const phase0DashboardHTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width,initial-scale=1" />
  <title>SolarOS — Cluster Command Deck (Phase 0)</title>
  <style>
    :root { color-scheme: dark; --bg:#0b0f17; --card:#131a26; --border:#243044; --text:#e8eef8; --muted:#91a1b8; --accent:#f59e0b; --ok:#22c55e; --sleep:#eab308; --off:#ef4444; }
    body { margin:0; font-family:system-ui,-apple-system,sans-serif; background:var(--bg); color:var(--text); padding:2rem; }
    .wrap { max-width:1040px; margin:0 auto; }
    header { display:flex; justify-content:space-between; align-items:center; gap:1rem; margin-bottom:1.5rem; flex-wrap:wrap; }
    h1 { margin:0; font-size:1.6rem; letter-spacing:-0.02em; }
    h1 span { color:var(--accent); }
    button { background:var(--accent); color:#111; border:0; border-radius:8px; padding:0.65rem 1rem; font-weight:700; cursor:pointer; }
    button:hover { opacity:0.9; }
    .token-box { display:none; background:var(--card); border:1px solid var(--accent); border-radius:10px; padding:1rem; margin-bottom:1.5rem; font-family:ui-monospace,monospace; }
    .grid { display:grid; grid-template-columns:repeat(auto-fill,minmax(300px,1fr)); gap:1rem; }
    .card { background:var(--card); border:1px solid var(--border); border-radius:12px; padding:1.15rem; }
    .row { display:flex; justify-content:space-between; align-items:center; gap:0.5rem; }
    .badge { font-size:0.75rem; font-weight:700; padding:0.2rem 0.55rem; border-radius:999px; text-transform:uppercase; }
    .online { background:rgba(34,197,94,.18); color:var(--ok); }
    .sleeping { background:rgba(234,179,8,.18); color:var(--sleep); }
    .offline { background:rgba(239,68,68,.18); color:var(--off); }
    .meta { color:var(--muted); font-size:0.88rem; margin-top:0.55rem; line-height:1.55; }
  </style>
</head>
<body>
  <div class="wrap">
    <header>
      <div>
        <h1><span>Solar</span>OS Command Deck</h1>
        <div class="meta">Phase 0 Live Multi-Device Cluster Registry</div>
      </div>
      <button id="mintBtn">+ Add Device to Cluster</button>
    </header>
    <div id="tokenBox" class="token-box"></div>
    <div id="nodes" class="grid"></div>
  </div>
  <script>
    async function loadNodes() {
      const res = await fetch('/api/v1/cluster/nodes');
      const data = await res.json();
      const root = document.getElementById('nodes');
      root.innerHTML = (data.nodes || []).map(n => {
        const gpus = (n.hardware.gpus || []).map(g => g.name).join(', ') || 'None detected';
        const mem = n.hardware.memory_total_mb ? (n.hardware.memory_total_mb / 1024).toFixed(1) + ' GB RAM' : 'N/A';
        const disks = (n.hardware.disks || []).length;
        return '<div class="card">' +
          '<div class="row"><strong>' + n.hostname + '</strong><span class="badge ' + n.status + '">' + n.status + '</span></div>' +
          '<div class="meta">Role: <b>' + n.role + '</b> · ' + n.hardware.os + '/' + n.hardware.arch + '<br/>' +
          'CPU: ' + n.hardware.cpu_cores + ' cores · ' + mem + '<br/>' +
          'GPUs: ' + gpus + '<br/>' +
          'Disks: ' + disks + ' · IP: ' + (n.address || 'local') + '</div></div>';
      }).join('');
    }
    document.getElementById('mintBtn').addEventListener('click', async () => {
      const res = await fetch('/api/v1/cluster/tokens', { method: 'POST' });
      const tok = await res.json();
      const box = document.getElementById('tokenBox');
      box.style.display = 'block';
      box.textContent = 'Run on another device: solar-agent --hub ' + location.origin + ' --token ' + tok.token + ' --role ai-compute';
    });
    loadNodes();
    setInterval(loadNodes, 3000);
  </script>
</body>
</html>`
