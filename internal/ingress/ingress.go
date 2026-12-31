package ingress

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// CloudflareClient automates 1-Click Cloudflare Tunnel + DNS CNAME + WAF Country filtering.
type CloudflareClient struct {
	BaseURL    string
	APIToken   string
	HTTPClient *http.Client
}

type TunnelInfo struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Token string `json:"token"`
}

type IngressRule struct {
	Hostname string `json:"hostname,omitempty"`
	Service  string `json:"service"`
}

// PrivateByDefaultApps lists sensitive admin & *arr apps that SolarOS refuses to expose without an explicit auth gate.
var PrivateByDefaultApps = map[string]bool{
	"solar-hub":   true,
	"qbittorrent": true,
	"qui":         true,
	"prowlarr":    true,
	"radarr":      true,
	"sonarr":      true,
	"lidarr":      true,
	"bazarr":      true,
	"profilarr":   true,
}

var ErrUnsafePublicExposure = errors.New("admin/*arr apps require explicit PIN, Passkey, or Cloudflare Access auth when exposed publicly")

// ValidateRouteSafety enforces the SolarOS security invariant: sensitive apps cannot be exposed with auth_mode="none".
func ValidateRouteSafety(appName, mode, authMode string) error {
	if mode == "lan-only" || mode == "tailscale" {
		return nil
	}
	if PrivateByDefaultApps[strings.ToLower(appName)] && (authMode == "" || authMode == "none") {
		return fmt.Errorf("%w (%s)", ErrUnsafePublicExposure, appName)
	}
	return nil
}

func NewCloudflareClient(apiToken string) *CloudflareClient {
	return &CloudflareClient{
		BaseURL:    "https://api.cloudflare.com/client/v4",
		APIToken:   apiToken,
		HTTPClient: &http.Client{Timeout: 15 * time.Second},
	}
}

// DiscoverZoneAndAccount looks up a domain's Cloudflare Zone ID and Account ID automatically from a single API token,
// so everyday users only ever enter their domain name + API token.
func (c *CloudflareClient) DiscoverZoneAndAccount(ctx context.Context, domain string) (accountID, zoneID string, err error) {
	d := strings.TrimSpace(strings.ToLower(domain))
	if d == "" {
		return "", "", errors.New("domain is required")
	}
	var resp struct {
		Success bool `json:"success"`
		Result  []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Account struct {
				ID string `json:"id"`
			} `json:"account"`
		} `json:"result"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/zones?name="+d, nil, &resp); err != nil {
		return "", "", err
	}
	if len(resp.Result) == 0 {
		return "", "", fmt.Errorf("domain %q was not found in this Cloudflare account", d)
	}
	z := resp.Result[0]
	if z.ID == "" || z.Account.ID == "" {
		return "", "", fmt.Errorf("cloudflare returned incomplete zone/account metadata for %q", d)
	}
	return z.Account.ID, z.ID, nil
}

// CreateManagedTunnel provisions a remotely-managed Cloudflare Tunnel and returns its connector token.
func (c *CloudflareClient) CreateManagedTunnel(ctx context.Context, accountID, tunnelName string) (TunnelInfo, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return TunnelInfo{}, err
	}
	var createResp struct {
		Success bool `json:"success"`
		Result  struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"result"`
	}
	err := c.doJSON(ctx, http.MethodPost, fmt.Sprintf("/accounts/%s/cfd_tunnel", accountID), map[string]any{
		"name":          tunnelName,
		"tunnel_secret": base64.StdEncoding.EncodeToString(secret),
		"config_src":    "cloudflare",
	}, &createResp)
	if err != nil {
		return TunnelInfo{}, err
	}

	var tokenResp struct {
		Success bool   `json:"success"`
		Result  string `json:"result"`
	}
	err = c.doJSON(ctx, http.MethodGet, fmt.Sprintf("/accounts/%s/cfd_tunnel/%s/token", accountID, createResp.Result.ID), nil, &tokenResp)
	if err != nil {
		return TunnelInfo{}, err
	}
	return TunnelInfo{
		ID:    createResp.Result.ID,
		Name:  createResp.Result.Name,
		Token: tokenResp.Result,
	}, nil
}

// PushTunnelRoutes atomically updates all remote Cloudflare Tunnel ingress rules (always appending 404 catch-all).
func (c *CloudflareClient) PushTunnelRoutes(ctx context.Context, accountID, tunnelID string, rules []IngressRule) error {
	withCatchAll := append([]IngressRule(nil), rules...)
	withCatchAll = append(withCatchAll, IngressRule{Service: "http_status:404"})
	var resp struct {
		Success bool `json:"success"`
	}
	return c.doJSON(ctx, http.MethodPut, fmt.Sprintf("/accounts/%s/cfd_tunnel/%s/configurations", accountID, tunnelID), map[string]any{
		"config": map[string]any{
			"ingress": withCatchAll,
		},
	}, &resp)
}

// EnsureCNAME creates a proxied DNS CNAME pointing subdomain.domain -> <tunnelID>.cfargotunnel.com.
func (c *CloudflareClient) EnsureCNAME(ctx context.Context, zoneID, fqdn, tunnelID string) error {
	var resp struct {
		Success bool `json:"success"`
	}
	return c.doJSON(ctx, http.MethodPost, fmt.Sprintf("/zones/%s/dns_records", zoneID), map[string]any{
		"type":    "CNAME",
		"name":    fqdn,
		"content": fmt.Sprintf("%s.cfargotunnel.com", tunnelID),
		"proxied": true,
		"ttl":     1,
	}, &resp)
}

func (c *CloudflareClient) doJSON(ctx context.Context, method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	base := strings.TrimRight(c.BaseURL, "/")
	req, err := http.NewRequestWithContext(ctx, method, base+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIToken)
	req.Header.Set("Content-Type", "application/json")
	client := c.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		bodyStr := strings.TrimSpace(string(raw))
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || strings.Contains(bodyStr, "9109") || strings.Contains(bodyStr, "10000") {
			return fmt.Errorf("Cloudflare rejected this API token (HTTP %d). Make sure it is a Custom API Token with Account: Cloudflare Tunnel (Edit) + Zone: Zone (Read) + Zone: DNS (Edit)", resp.StatusCode)
		}
		return fmt.Errorf("Cloudflare returned HTTP %d for %s: %s", resp.StatusCode, path, bodyStr)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// DeviceApprovalQueue handles Smart TVs / consoles / headless clients connecting through Solar Anywhere.
type DeviceRequest struct {
	ID          string    `json:"id"`
	RouteID     string    `json:"route_id"`
	Fingerprint string    `json:"fingerprint"`
	Label       string    `json:"label"`
	ClientIP    string    `json:"client_ip"`
	Status      string    `json:"status"` // pending | approved | blocked
	CreatedAt   time.Time `json:"created_at"`
}

type PINGate struct {
	mu           sync.Mutex
	failedByIP   map[string][]time.Time
	devices      map[string]*DeviceRequest
	maxAttempts  int
	banWindow    time.Duration
}

func NewPINGate() *PINGate {
	return &PINGate{
		failedByIP:  make(map[string][]time.Time),
		devices:     make(map[string]*DeviceRequest),
		maxAttempts: 5,
		banWindow:   15 * time.Minute,
	}
}

func HashPIN(pin, salt string) string {
	sum := sha256.Sum256([]byte(salt + ":" + pin))
	return hex.EncodeToString(sum[:])
}

// VerifyPIN validates a 6-digit PIN with automatic brute-force lockout protection.
func (g *PINGate) VerifyPIN(clientIP, candidatePIN, salt, expectedHash string, now time.Time) (ok bool, locked bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	cutoff := now.Add(-g.banWindow)
	recent := g.failedByIP[clientIP][:0]
	for _, ts := range g.failedByIP[clientIP] {
		if ts.After(cutoff) {
			recent = append(recent, ts)
		}
	}
	g.failedByIP[clientIP] = recent
	if len(recent) >= g.maxAttempts {
		return false, true
	}

	got := HashPIN(candidatePIN, salt)
	if subtle.ConstantTimeCompare([]byte(got), []byte(expectedHash)) == 1 {
		delete(g.failedByIP, clientIP)
		return true, false
	}
	g.failedByIP[clientIP] = append(g.failedByIP[clientIP], now)
	return false, len(g.failedByIP[clientIP]) >= g.maxAttempts
}

// RequestDeviceApproval queues a Smart TV / console waiting for admin 1-tap approval.
func (g *PINGate) RequestDeviceApproval(id, routeID, fingerprint, label, clientIP string) DeviceRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	if existing, ok := g.devices[fingerprint]; ok {
		return *existing
	}
	req := &DeviceRequest{
		ID:          id,
		RouteID:     routeID,
		Fingerprint: fingerprint,
		Label:       label,
		ClientIP:    clientIP,
		Status:      "pending",
		CreatedAt:   time.Now().UTC(),
	}
	g.devices[fingerprint] = req
	return *req
}

func (g *PINGate) SetDeviceStatus(fingerprint, status string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	d, ok := g.devices[fingerprint]
	if !ok {
		return false
	}
	d.Status = status
	return true
}

func (g *PINGate) IsDeviceApproved(fingerprint string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	d, ok := g.devices[fingerprint]
	return ok && d.Status == "approved"
}
