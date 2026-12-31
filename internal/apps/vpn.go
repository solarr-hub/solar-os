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

// VPNProviderOption describes a guided VPN provider choice for the SolarOS Setup Wizard.
type VPNProviderOption struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	GluetunProvider string `json:"gluetun_provider"`
	Recommended     bool   `json:"recommended,omitempty"`
	Badge           string `json:"badge,omitempty"`
	SupportsWGConf  bool   `json:"supports_wg_conf"`
	SupportsCreds   bool   `json:"supports_creds"`
	HelpURL         string `json:"help_url"`
	SetupHint       string `json:"setup_hint"`
}

// SupportedVPNProviders returns the curated, everyday-friendly VPN roster for Gluetun kill-switch setup.
func SupportedVPNProviders() []VPNProviderOption {
	return []VPNProviderOption{
		{
			ID: "mullvad", Name: "Mullvad VPN", GluetunProvider: "mullvad", Recommended: true, Badge: "Recommended",
			SupportsWGConf: true, SupportsCreds: false,
			HelpURL:   "https://mullvad.net/account/wireguard-config",
			SetupHint: "Sign in to Mullvad → WireGuard Configuration → Linux → Download file, then drop wg0.conf below.",
		},
		{
			ID: "protonvpn", Name: "Proton VPN", GluetunProvider: "protonvpn", Badge: "Port Forwarding",
			SupportsWGConf: true, SupportsCreds: false,
			HelpURL:   "https://account.proton.me/u/0/vpn/WireGuard",
			SetupHint: "Proton Account → Downloads → WireGuard configuration → select Router/Linux & enable NAT-PMP, then upload the .conf file.",
		},
		{
			ID: "airvpn", Name: "AirVPN", GluetunProvider: "airvpn", Badge: "Port Forwarding",
			SupportsWGConf: true, SupportsCreds: false,
			HelpURL:   "https://airvpn.org/generator/",
			SetupHint: "AirVPN Config Generator → Linux → WireGuard → Generate & drop the .conf file below.",
		},
		{
			ID: "pia", Name: "Private Internet Access (PIA)", GluetunProvider: "private internet access", Badge: "Easy Login",
			SupportsWGConf: false, SupportsCreds: true,
			HelpURL:   "https://www.privateinternetaccess.com/pages/client-control-panel",
			SetupHint: "Enter your PIA username (pXXXXXXX), password, and preferred server region — SolarOS wires Gluetun automatically.",
		},
		{
			ID: "surfshark", Name: "Surfshark", GluetunProvider: "surfshark",
			SupportsWGConf: true, SupportsCreds: true,
			HelpURL:   "https://my.surfshark.com/vpn/manual-setup/main/wireguard",
			SetupHint: "Surfshark → Manual Setup → WireGuard → download a .conf file, or enter manual OpenVPN credentials.",
		},
		{
			ID: "windscribe", Name: "Windscribe", GluetunProvider: "windscribe",
			SupportsWGConf: true, SupportsCreds: true,
			HelpURL:   "https://windscribe.com/getconfig/wireguard",
			SetupHint: "Windscribe → Config Generator → WireGuard → Download .conf and drop it below.",
		},
		{
			ID: "nordvpn", Name: "NordVPN", GluetunProvider: "nordvpn",
			SupportsWGConf: false, SupportsCreds: true,
			HelpURL:   "https://my.nordaccount.com/dashboard/nordvpn/manual-configuration/",
			SetupHint: "Nord Account → Manual Setup → copy your Service Credentials username & password.",
		},
		{
			ID: "custom", Name: "Other / Custom WireGuard", GluetunProvider: "custom",
			SupportsWGConf: true, SupportsCreds: false,
			HelpURL:   "",
			SetupHint: "Paste or drop any standard WireGuard wg0.conf file from your VPN provider.",
		},
	}
}

// WireGuardConfig represents a validated user-provided VPN configuration (WireGuard or Gluetun provider credentials).
type WireGuardConfig struct {
	Mode            string `json:"mode,omitempty"` // wireguard_conf | openvpn_creds
	GluetunProvider string `json:"gluetun_provider,omitempty"`
	PrivateKey      string `json:"private_key,omitempty"`
	Address         string `json:"address"`
	DNS             string `json:"dns,omitempty"`
	PublicKey       string `json:"public_key"`
	PresharedKey    string `json:"preshared_key,omitempty"`
	Endpoint        string `json:"endpoint"`
	EndpointIP      string `json:"endpoint_ip"`
	EndpointPort    string `json:"endpoint_port"`
	AllowedIPs      string `json:"allowed_ips,omitempty"`
	Username        string `json:"username,omitempty"`
	Password        string `json:"password,omitempty"`
	ServerRegion    string `json:"server_region,omitempty"`
	ProviderName    string `json:"provider_name,omitempty"`
	SavedPath       string `json:"saved_path,omitempty"`
	UpdatedAt       string `json:"updated_at,omitempty"`
}

// Redacted returns a safe summary of the VPN config without exposing private keys or passwords.
func (w WireGuardConfig) Redacted() WireGuardConfig {
	cp := w
	cp.PrivateKey = ""
	cp.PresharedKey = ""
	cp.Password = ""
	return cp
}

// WriteProviderCreds saves OpenVPN provider credentials (e.g. PIA / NordVPN) securely as a 0600 env file for Gluetun.
func WriteProviderCreds(destPath, providerID, username, password, region string) (WireGuardConfig, error) {
	u := strings.TrimSpace(username)
	p := strings.TrimSpace(password)
	if u == "" || p == "" {
		return WireGuardConfig{}, errors.New("VPN username and password are required")
	}
	gluetunName := strings.TrimSpace(providerID)
	displayName := gluetunName
	for _, opt := range SupportedVPNProviders() {
		if strings.EqualFold(opt.ID, providerID) || strings.EqualFold(opt.GluetunProvider, providerID) {
			gluetunName = opt.GluetunProvider
			displayName = opt.Name
			break
		}
	}
	if gluetunName == "" {
		return WireGuardConfig{}, errors.New("VPN provider is required")
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o700); err != nil {
		return WireGuardConfig{}, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "VPN_SERVICE_PROVIDER=%s\n", gluetunName)
	b.WriteString("VPN_TYPE=openvpn\n")
	fmt.Fprintf(&b, "OPENVPN_USER=%s\n", u)
	fmt.Fprintf(&b, "OPENVPN_PASSWORD=%s\n", p)
	if r := strings.TrimSpace(region); r != "" {
		fmt.Fprintf(&b, "SERVER_COUNTRIES=%s\n", r)
	}
	tmp := destPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return WireGuardConfig{}, err
	}
	if err := os.Rename(tmp, destPath); err != nil {
		_ = os.Remove(tmp)
		return WireGuardConfig{}, err
	}
	return WireGuardConfig{
		Mode:            "openvpn_creds",
		GluetunProvider: gluetunName,
		ProviderName:    displayName,
		Username:        u,
		Password:        p,
		ServerRegion:    strings.TrimSpace(region),
		Endpoint:        displayName + " (OpenVPN)",
		SavedPath:       destPath,
		UpdatedAt:       time.Now().UTC().Format(time.RFC3339),
	}, nil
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
