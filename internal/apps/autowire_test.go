package apps

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestAutoWireMediaStackEndToEnd(t *testing.T) {
	appData := t.TempDir()
	for svc, key := range map[string]string{
		"prowlarr": "prowlarr-key-111",
		"radarr":   "radarr-key-222",
		"sonarr":   "sonarr-key-333",
		"lidarr":   "lidarr-key-444",
	} {
		dir := filepath.Join(appData, svc)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		xmlContent := "<Config><ApiKey>" + key + "</ApiKey></Config>"
		if err := os.WriteFile(filepath.Join(dir, "config.xml"), []byte(xmlContent), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	seenPaths := map[string]int{}
	seenKeys := map[string]string{}

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seenPaths[r.Method+" "+r.URL.Path]++
		if k := r.Header.Get("X-Api-Key"); k != "" {
			seenKeys[r.URL.Path] = k
		}
		mu.Unlock()

		if r.URL.Path == "/v1/publicip/ip" {
			_ = json.NewEncoder(w).Encode(map[string]string{"public_ip": "185.107.56.42"})
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer mockSrv.Close()

	res, err := AutoWireMediaStack(context.Background(), AutoWireConfig{
		AppDataRoot:   appData,
		AdminUser:     "solarr",
		AdminPassword: "test-password",
		HostPublicIP:  "73.15.200.10",
		Endpoints: MediaStackEndpoints{
			GluetunControl: mockSrv.URL,
			QBittorrent:    mockSrv.URL,
			Jellyfin:       mockSrv.URL,
			Seerr:          mockSrv.URL,
			Prowlarr:       mockSrv.URL,
			Radarr:         mockSrv.URL,
			Sonarr:         mockSrv.URL,
			Lidarr:         mockSrv.URL,
			ByparrInternal: "http://byparr:8191",
		},
		HTTPClient: mockSrv.Client(),
	})
	if err != nil {
		t.Fatalf("AutoWireMediaStack failed: %v (steps: %+v)", err, res.Steps)
	}
	if res.VPNPublicIP != "185.107.56.42" {
		t.Fatalf("unexpected VPN IP: %s", res.VPNPublicIP)
	}

	requiredCalls := []string{
		"GET /v1/publicip/ip",
		"POST /api/v2/app/setPreferences",
		"POST /api/v3/rootfolder",
		"PUT /api/v3/config/mediamanagement",
		"POST /api/v3/downloadclient",
		"POST /api/v1/applications",
		"POST /api/v1/indexerProxy",
		"POST /Startup/Complete",
		"POST /Library/VirtualFolders",
		"POST /api/v1/settings/jellyfin",
		"POST /api/v1/settings/radarr",
		"POST /api/v1/settings/sonarr",
	}
	for _, call := range requiredCalls {
		if seenPaths[call] == 0 {
			t.Errorf("expected API call %q was never made", call)
		}
	}
	if seenPaths["POST /api/v1/applications"] != 3 {
		t.Errorf("expected 3 Prowlarr apps wired (Radarr/Sonarr/Lidarr), got %d", seenPaths["POST /api/v1/applications"])
	}
	if seenPaths["POST /Library/VirtualFolders"] != 4 {
		t.Errorf("expected 4 Jellyfin libraries (Movies/TV/Music/YouTube), got %d", seenPaths["POST /Library/VirtualFolders"])
	}
}

func TestVPNLeakDetectionFailsClosed(t *testing.T) {
	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"public_ip": "73.15.200.10"})
	}))
	defer mockSrv.Close()

	_, err := AutoWireMediaStack(context.Background(), AutoWireConfig{
		AppDataRoot:  t.TempDir(),
		HostPublicIP: "73.15.200.10",
		Endpoints: MediaStackEndpoints{
			GluetunControl: mockSrv.URL,
			QBittorrent:    mockSrv.URL,
		},
		HTTPClient: mockSrv.Client(),
	})
	if !errors.Is(err, ErrVPNLeakDetected) {
		t.Fatalf("expected ErrVPNLeakDetected when tunnel IP equals host WAN IP, got %v", err)
	}
}
