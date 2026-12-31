package truenas

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestTrueNASWebSocketClientLiveRPC(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "done")

		for {
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var req struct {
				ID     uint64 `json:"id"`
				Method string `json:"method"`
				Params []any  `json:"params"`
			}
			_ = json.Unmarshal(raw, &req)

			var result any
			switch req.Method {
			case "auth.login_with_api_key":
				result = len(req.Params) == 1 && req.Params[0] == "valid-key"
			case "system.info":
				result = SystemInfo{Hostname: "poweredge-nas", Version: "TrueNAS-SCALE-25.04", Cores: 16, PhysMemBytes: 64 << 30}
			case "disk.query":
				result = []Disk{{Name: "sdb", Model: "Seagate Exos", Size: 4_000_000_000_000, Type: "HDD", SectorSize: 512}}
			case "pool.query":
				result = []Pool{{ID: 1, Name: "tank", Status: "ONLINE", Healthy: true, Size: 8_000_000_000_000, Alloc: 2_000_000_000_000, Free: 6_000_000_000_000}}
			case "sharing.smb.query":
				result = []SMBShare{{ID: 1, Name: "media", Path: "/mnt/tank/media", Enabled: true}}
			case "app.query":
				result = []App{{Name: "jellyfin", State: "RUNNING", Version: "10.10.6"}}
			case "virt.instance.query":
				result = []VirtInstance{{ID: "bazzite", Name: "bazzite", Type: "VM", Status: "STOPPED", CPU: "6", Memory: 16 << 30}}
			case "alert.list":
				result = []Alert{}
			default:
				result = true
			}

			resp, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
			_ = conn.Write(r.Context(), websocket.MessageText, resp)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Invalid API key must be rejected
	bad := NewClient(Config{Host: srv.URL, APIKey: "bad-key"})
	if err := bad.Connect(ctx); err == nil {
		t.Fatalf("expected invalid API key to fail auth")
	}

	// Valid API key connects and retrieves real system/pool/disk/app/VM snapshot
	c := NewClient(Config{Host: srv.URL, APIKey: "valid-key"})
	if err := c.Connect(ctx); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer c.Close()

	snap := c.FetchSnapshot(ctx)
	if !snap.Connected || snap.System == nil || snap.System.Hostname != "poweredge-nas" {
		t.Fatalf("unexpected system info: %+v", snap)
	}
	if len(snap.Pools) != 1 || snap.Pools[0].Name != "tank" || len(snap.Apps) != 1 || len(snap.Instances) != 1 {
		t.Fatalf("unexpected TrueNAS snapshot: %+v", snap)
	}
	if err := c.AppAction(ctx, "jellyfin", "start"); err != nil {
		t.Fatalf("AppAction failed: %v", err)
	}
}
