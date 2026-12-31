package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/solarr-hub/solar-os/internal/cluster"
)

func main() {
	hubURL := flag.String("hub", "http://127.0.0.1:7070", "SolarOS Hub URL")
	token := flag.String("token", "", "One-time pairing token from SolarOS Hub")
	role := flag.String("role", string(cluster.RoleCompute), "Node role: storage-hub | ai-compute | compute | edge")
	hostFlag := flag.String("hostname", "", "Override reported hostname")
	interval := flag.Duration("interval", 10*time.Second, "Heartbeat interval")
	flag.Parse()

	if strings.TrimSpace(*token) == "" {
		log.Fatal("missing required --token (generate one in SolarOS Hub)")
	}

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

	creds, err := joinCluster(client, baseURL, cluster.JoinRequest{
		Token:    *token,
		Hostname: hostname,
		Role:     cluster.NodeRole(*role),
		Hardware: probeHardware(),
	})
	if err != nil {
		log.Fatalf("failed to join SolarOS cluster: %v", err)
	}
	log.Printf("paired with %s as %s (%s)", baseURL, creds.NodeID, hostname)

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
				Hardware: probeHardware(),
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

func probeHardware() cluster.HardwareStats {
	totalMB, availMB := readLinuxMemInfo()
	return cluster.HardwareStats{
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		CPUCores:      runtime.NumCPU(),
		MemoryTotalMB: totalMB,
		MemoryAvailMB: availMB,
		GPUs:          probeLinuxGPUs(),
		Disks:         probeLinuxDisks(),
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
