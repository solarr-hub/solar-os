package ingress

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCloudflareOneClickTunnelFlow(t *testing.T) {
	calls := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cf-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		calls[r.Method+" "+r.URL.Path]++
		switch r.URL.Path {
		case "/accounts/acc1/cfd_tunnel":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": map[string]string{"id": "tun-99", "name": "solaros-hub"}})
		case "/accounts/acc1/cfd_tunnel/tun-99/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": "eyJ0dW5uZWwiOiJ0b2tlbiJ9"})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
		}
	}))
	defer srv.Close()

	cf := &CloudflareClient{BaseURL: srv.URL, APIToken: "cf-tok", HTTPClient: srv.Client()}
	tun, err := cf.CreateManagedTunnel(context.Background(), "acc1", "solaros-hub")
	if err != nil || tun.ID != "tun-99" || tun.Token == "" {
		t.Fatalf("CreateManagedTunnel failed: %v (%+v)", err, tun)
	}
	if err := cf.PushTunnelRoutes(context.Background(), "acc1", tun.ID, []IngressRule{
		{Hostname: "photos.example.com", Service: "http://10.88.0.2:2283"},
	}); err != nil {
		t.Fatalf("PushTunnelRoutes failed: %v", err)
	}
	if err := cf.EnsureCNAME(context.Background(), "zone1", "photos.example.com", tun.ID); err != nil {
		t.Fatalf("EnsureCNAME failed: %v", err)
	}
	if calls["PUT /accounts/acc1/cfd_tunnel/tun-99/configurations"] != 1 || calls["POST /zones/zone1/dns_records"] != 1 {
		t.Fatalf("missing expected API calls: %+v", calls)
	}
}

func TestDiscoverZoneAndAccount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cf-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/zones" && r.URL.Query().Get("name") == "myhome.dev" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result": []map[string]any{
					{
						"id":      "zone-abc",
						"name":    "myhome.dev",
						"account": map[string]string{"id": "acc-xyz"},
					},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []any{}})
	}))
	defer srv.Close()

	cf := &CloudflareClient{BaseURL: srv.URL, APIToken: "cf-tok", HTTPClient: srv.Client()}
	accID, zoneID, err := cf.DiscoverZoneAndAccount(context.Background(), "  MyHome.Dev ")
	if err != nil {
		t.Fatalf("DiscoverZoneAndAccount failed: %v", err)
	}
	if accID != "acc-xyz" || zoneID != "zone-abc" {
		t.Fatalf("unexpected ids: acc=%q zone=%q", accID, zoneID)
	}
	if _, _, err := cf.DiscoverZoneAndAccount(context.Background(), "missing.dev"); err == nil {
		t.Fatalf("expected error for unknown domain")
	}
}

func TestRouteSafetyPINGateAndSmartTVApproval(t *testing.T) {
	if err := ValidateRouteSafety("qbittorrent", "cloudflare-tunnel", "none"); !errors.Is(err, ErrUnsafePublicExposure) {
		t.Fatalf("expected ErrUnsafePublicExposure for unauthenticated public qbittorrent, got %v", err)
	}
	if err := ValidateRouteSafety("qbittorrent", "cloudflare-tunnel", "pin"); err != nil {
		t.Fatalf("expected PIN-gated qbittorrent to pass safety check, got %v", err)
	}

	gate := NewPINGate()
	now := time.Now().UTC()
	expected := HashPIN("482910", "salt1")
	for i := 0; i < 4; i++ {
		ok, locked := gate.VerifyPIN("203.0.113.9", "000000", "salt1", expected, now)
		if ok || locked {
			t.Fatalf("attempt %d: expected failed & unlocked, got ok=%v locked=%v", i, ok, locked)
		}
	}
	// 5th bad attempt triggers brute-force lockout
	ok, locked := gate.VerifyPIN("203.0.113.9", "000000", "salt1", expected, now)
	if ok || !locked {
		t.Fatalf("expected lockout on 5th bad PIN attempt")
	}

	// Different IP succeeds with right PIN
	if ok, locked := gate.VerifyPIN("198.51.100.7", "482910", "salt1", expected, now); !ok || locked {
		t.Fatalf("expected valid PIN to succeed")
	}

	// Smart TV device approval queue
	gate.RequestDeviceApproval("dev-1", "route-watch", "apple-tv-fp", "Living Room Apple TV", "198.51.100.7")
	if gate.IsDeviceApproved("apple-tv-fp") {
		t.Fatalf("device must not be approved before admin action")
	}
	gate.SetDeviceStatus("apple-tv-fp", "approved")
	if !gate.IsDeviceApproved("apple-tv-fp") {
		t.Fatalf("expected device to be approved")
	}
}
