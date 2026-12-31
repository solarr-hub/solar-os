package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// WireGuardConfig represents a validated user-provided WireGuard wg0.conf for Gluetun VPN kill-switch.
type WireGuardConfig struct {
	PrivateKey   string `json:"private_key,omitempty"`
	Address      string `json:"address"`
	DNS          string `json:"dns,omitempty"`
	PublicKey    string `json:"public_key"`
	PresharedKey string `json:"preshared_key,omitempty"`
	Endpoint     string `json:"endpoint"`
	EndpointIP   string `json:"endpoint_ip"`
	EndpointPort string `json:"endpoint_port"`
	AllowedIPs   string `json:"allowed_ips,omitempty"`
	ProviderName string `json:"provider_name,omitempty"`
	SavedPath    string `json:"saved_path,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
}

// Redacted returns a safe summary of the WireGuard config without exposing private or preshared keys.
func (w WireGuardConfig) Redacted() WireGuardConfig {
	cp := w
	cp.PrivateKey = ""
	cp.PresharedKey = ""
	return cp
}

// ParseWireGuardConf parses and strictly validates a standard WireGuard wg0.conf file.
func ParseWireGuardConf(raw string) (WireGuardConfig, error) {
	var cfg WireGuardConfig
	section := ""
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(line[:eq]))
		v := strings.TrimSpace(line[eq+1:])
		switch section {
		case "interface":
			switch k {
			case "privatekey":
				cfg.PrivateKey = v
			case "address":
				cfg.Address = v
			case "dns":
				cfg.DNS = v
			}
		case "peer":
			switch k {
			case "publickey":
				cfg.PublicKey = v
			case "presharedkey":
				cfg.PresharedKey = v
			case "endpoint":
				cfg.Endpoint = v
			case "allowedips":
				cfg.AllowedIPs = v
			}
		}
	}

	if cfg.PrivateKey == "" {
		return WireGuardConfig{}, errors.New("WireGuard [Interface] PrivateKey is missing")
	}
	if cfg.Address == "" {
		return WireGuardConfig{}, errors.New("WireGuard [Interface] Address is missing")
	}
	if cfg.PublicKey == "" {
		return WireGuardConfig{}, errors.New("WireGuard [Peer] PublicKey is missing")
	}
	if cfg.Endpoint == "" {
		return WireGuardConfig{}, errors.New("WireGuard [Peer] Endpoint is missing")
	}
	host, port, err := net.SplitHostPort(cfg.Endpoint)
	if err != nil || host == "" || port == "" {
		return WireGuardConfig{}, fmt.Errorf("invalid WireGuard Endpoint %q (expected host:port)", cfg.Endpoint)
	}
	cfg.EndpointIP = host
	cfg.EndpointPort = port
	return cfg, nil
}

// WriteWireGuardConf validates raw wg0.conf and writes it cleanly with 0600 permissions.
func WriteWireGuardConf(destPath, raw string) (WireGuardConfig, error) {
	cfg, err := ParseWireGuardConf(raw)
	if err != nil {
		return WireGuardConfig{}, err
	}
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return WireGuardConfig{}, fmt.Errorf("create vpn config dir: %w", err)
	}
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasSuffix(normalized, "\n") {
		normalized += "\n"
	}
	tmp := destPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(normalized), 0o600); err != nil {
		return WireGuardConfig{}, err
	}
	if err := os.Rename(tmp, destPath); err != nil {
		_ = os.Remove(tmp)
		return WireGuardConfig{}, err
	}
	cfg.SavedPath = destPath
	cfg.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return cfg, nil
}

// VPNStatus reflects live public egress status from a running Gluetun control server.
type VPNStatus struct {
	Reachable bool   `json:"reachable"`
	PublicIP  string `json:"public_ip,omitempty"`
	Country   string `json:"country,omitempty"`
	Region    string `json:"region,omitempty"`
	City      string `json:"city,omitempty"`
	Org       string `json:"organization,omitempty"`
	Error     string `json:"error,omitempty"`
}

// CheckGluetunVPN queries Gluetun's local HTTP control server (/v1/publicip/ip) to verify kill-switch egress.
func CheckGluetunVPN(ctx context.Context, controlURL string) VPNStatus {
	base := strings.TrimRight(strings.TrimSpace(controlURL), "/")
	if base == "" {
		base = "http://127.0.0.1:8000"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/publicip/ip", nil)
	if err != nil {
		return VPNStatus{Reachable: false, Error: err.Error()}
	}
	resp, err := (&http.Client{Timeout: 4 * time.Second}).Do(req)
	if err != nil {
		return VPNStatus{Reachable: false, Error: err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return VPNStatus{Reachable: false, Error: fmt.Sprintf("gluetun HTTP %d", resp.StatusCode)}
	}
	var payload struct {
		PublicIP     string `json:"public_ip"`
		Country      string `json:"country"`
		Region       string `json:"region"`
		City         string `json:"city"`
		Organization string `json:"organization"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return VPNStatus{Reachable: false, Error: err.Error()}
	}
	return VPNStatus{
		Reachable: payload.PublicIP != "",
		PublicIP:  payload.PublicIP,
		Country:   payload.Country,
		Region:    payload.Region,
		City:      payload.City,
		Org:       payload.Organization,
	}
}
