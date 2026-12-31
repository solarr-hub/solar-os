package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/solarr-hub/solar-os/internal/cluster"
	"github.com/solarr-hub/solar-os/internal/telemetry"
)

type savedAgentCreds struct {
	Hub      string           `json:"hub"`
	NodeID   string           `json:"node_id"`
	AuthKey  string           `json:"auth_key"`
	Hostname string           `json:"hostname"`
	Role     cluster.NodeRole `json:"role"`
}

func main() {
	hubURL := flag.String("hub", "http://127.0.0.1:7070", "SolarOS Hub URL")
	token := flag.String("token", "", "One-time pairing token from SolarOS Hub (only required on first join)")
	role := flag.String("role", string(cluster.RoleAICompute), "Node role: storage-hub | ai-compute | compute | edge")
	hostFlag := flag.String("hostname", "", "Override reported hostname")
	credsPath := flag.String("credentials", defaultCredsPath(), "Path to persist node pairing credentials (0600)")
	interval := flag.Duration("interval", 10*time.Second, "Heartbeat interval")
	once := flag.Bool("once", false, "Pair/heartbeat once and exit (useful for smoke tests)")
	flag.Parse()

	hostname := *hostFlag
	if hostname == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			hostname = h
		} else {
			hostname = "solar-worker"
		}
	}

	baseURL := strings.TrimRight(*hubURL, "/")
	client := &http.Client{Timeout: 10 * time.Second}
	collector := telemetry.NewCollector(5)
	collector.Start(2 * time.Second)
	time.Sleep(250 * time.Millisecond)

	var creds savedAgentCreds
	loaded := loadCreds(*credsPath, &creds)
	if !loaded || (strings.TrimSpace(*token) != "" && creds.Hub != baseURL) {
		if strings.TrimSpace(*token) == "" {
			log.Fatalf("no saved credentials at %s; provide --token (generate one in SolarOS Hub -> + Add Node)", *credsPath)
		}
		joined, err := joinCluster(client, baseURL, cluster.JoinRequest{
			Token:    *token,
			Hostname: hostname,
			Role:     cluster.NodeRole(*role),
			Hardware: probeHardware(collector),
		})
		if err != nil {
			log.Fatalf("failed to join SolarOS cluster: %v", err)
		}
		creds = savedAgentCreds{
			Hub:      baseURL,
			NodeID:   joined.NodeID,
			AuthKey:  joined.AuthKey,
			Hostname: hostname,
			Role:     cluster.NodeRole(*role),
		}
		if err := saveCreds(*credsPath, creds); err != nil {
			log.Printf("warning: could not persist credentials to %s: %v", *credsPath, err)
		}
		log.Printf("paired with %s as %s (%s) -> saved %s", baseURL, creds.NodeID, hostname, *credsPath)
	} else {
		if baseURL == "http://127.0.0.1:7070" && creds.Hub != "" {
			baseURL = creds.Hub
		}
		log.Printf("resumed SolarOS cluster identity %s (%s) -> %s", creds.NodeID, creds.Hostname, baseURL)
	}

	if err := sendHeartbeat(client, baseURL, cluster.HeartbeatRequest{
		NodeID:   creds.NodeID,
		AuthKey:  creds.AuthKey,
		Hardware: probeHardware(collector),
	}); err != nil {
		log.Printf("initial heartbeat warning: %v", err)
	} else {
		log.Printf("heartbeat OK -> %s (%s)", baseURL, creds.NodeID)
	}

	if *once {
		return
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	ticker := time.NewTicker(*interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			err := sendHeartbeat(client, baseURL, cluster.HeartbeatRequest{
				NodeID:   creds.NodeID,
				AuthKey:  creds.AuthKey,
				Hardware: probeHardware(collector),
			})
			if err != nil {
				log.Printf("heartbeat warning: %v", err)
			}
		case sig := <-sigCh:
			log.Printf("shutting down solar-agent cleanly (%v)", sig)
			return
		}
	}
}

func defaultCredsPath() string {
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "solaros", "agent-creds.json")
	}
	return "solar-agent-creds.json"
}

func loadCreds(path string, out *savedAgentCreds) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return false
	}
	return out.NodeID != "" && out.AuthKey != ""
}

func saveCreds(path string, c savedAgentCreds) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

func joinCluster(client *http.Client, baseURL string, req cluster.JoinRequest) (cluster.JoinResponse, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return cluster.JoinResponse{}, err
	}
	resp, err := client.Post(baseURL+"/api/v1/cluster/join", "application/json", bytes.NewReader(body))
	if err != nil {
		return cluster.JoinResponse{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		return cluster.JoinResponse{}, fmt.Errorf("hub returned HTTP %d", resp.StatusCode)
	}
	var out cluster.JoinResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return cluster.JoinResponse{}, err
	}
	return out, nil
}

func sendHeartbeat(client *http.Client, baseURL string, req cluster.HeartbeatRequest) error {
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	resp, err := client.Post(baseURL+"/api/v1/cluster/heartbeat", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("hub returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func probeHardware(col *telemetry.Collector) cluster.HardwareStats {
	snap := col.Snapshot()
	var availMB uint64
	if snap.Current.MemTotalMB >= snap.Current.MemUsedMB {
		availMB = snap.Current.MemTotalMB - snap.Current.MemUsedMB
	}
	gpus := probeNvidiaGPUs()
	if len(gpus) == 0 && runtime.GOOS == "linux" {
		gpus = probeLinuxGPUs()
	}
	var disks []cluster.DiskInfo
	if runtime.GOOS == "linux" {
		disks = probeLinuxDisks()
	}
	return cluster.HardwareStats{
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		CPUCores:      runtime.NumCPU(),
		MemoryTotalMB: snap.Current.MemTotalMB,
		MemoryAvailMB: availMB,
		GPUs:          gpus,
		Disks:         disks,
	}
}

func probeNvidiaGPUs() []cluster.GPUInfo {
	out, err := exec.Command("nvidia-smi", "--query-gpu=name,memory.total", "--format=csv,noheader,nounits").Output()
	if err != nil {
		return nil
	}
	var gpus []cluster.GPUInfo
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Split(line, ",")
		name := strings.TrimSpace(parts[0])
		var vram uint64
		if len(parts) > 1 {
			vram, _ = strconv.ParseUint(strings.TrimSpace(parts[1]), 10, 64)
		}
		gpus = append(gpus, cluster.GPUInfo{
			Name:   name,
			Vendor: "NVIDIA",
			VRAMMB: vram,
		})
	}
	return gpus
}

func probeLinuxGPUs() []cluster.GPUInfo {
	out, err := exec.Command("lspci").Output()
	if err != nil {
		return nil
	}
	var gpus []cluster.GPUInfo
	for _, line := range strings.Split(string(out), "\n") {
		if !strings.Contains(line, "VGA compatible controller:") && !strings.Contains(line, "3D controller:") {
			continue
		}
		parts := strings.SplitN(line, ": ", 2)
		if len(parts) < 2 {
			continue
		}
		name := strings.TrimSpace(parts[1])
		vendor := "Unknown"
		lower := strings.ToLower(name)
		switch {
		case strings.Contains(lower, "nvidia"):
			vendor = "NVIDIA"
		case strings.Contains(lower, "amd") || strings.Contains(lower, "radeon"):
			vendor = "AMD"
		case strings.Contains(lower, "intel"):
			vendor = "Intel"
		}
		gpus = append(gpus, cluster.GPUInfo{Name: name, Vendor: vendor})
	}
	return gpus
}

func probeLinuxDisks() []cluster.DiskInfo {
	out, err := exec.Command("lsblk", "-J", "-b", "-d", "-o", "NAME,SIZE,MODEL,ROTA,TRAN").Output()
	if err != nil {
		return nil
	}
	var parsed struct {
		BlockDevices []struct {
			Name  string `json:"name"`
			Size  uint64 `json:"size"`
			Model string `json:"model"`
			Rota  bool   `json:"rota"`
			Tran  string `json:"tran"`
		} `json:"blockdevices"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil
	}
	disks := make([]cluster.DiskInfo, 0, len(parsed.BlockDevices))
	for _, d := range parsed.BlockDevices {
		if strings.HasPrefix(d.Name, "loop") || strings.HasPrefix(d.Name, "sr") {
			continue
		}
		disks = append(disks, cluster.DiskInfo{
			Name:      "/dev/" + d.Name,
			Model:     strings.TrimSpace(d.Model),
			SizeBytes: d.Size,
			Transport: d.Tran,
			IsSSD:     !d.Rota,
		})
	}
	return disks
}
