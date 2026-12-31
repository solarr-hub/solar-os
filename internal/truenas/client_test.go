package truenas

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestTrueNASWebSocketFullLifecycle(t *testing.T) {
	var mu sync.Mutex
	methods := map[string]int{}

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

			mu.Lock()
			methods[req.Method]++
			mu.Unlock()

			var result any
			switch req.Method {
			case "auth.login_with_api_key":
				result = len(req.Params) == 1 && req.Params[0] == "valid-key"
			case "system.info":
				result = SystemInfo{Hostname: "poweredge-nas", Version: "TrueNAS-SCALE-25.04", Cores: 16, PhysMemBytes: 64 << 30}
			case "disk.query":
				result = []Disk{{Name: "sdb", Model: "Seagate Exos", Size: 4_000_000_000_000, Type: "HDD", SectorSize: 512}}
			case "disk.get_unused":
				result = []Disk{{Name: "sdc", Model: "Seagate Exos", Size: 4_000_000_000_000, Type: "HDD", SectorSize: 512}, {Name: "sdd", Model: "Seagate Exos", Size: 4_000_000_000_000, Type: "HDD", SectorSize: 512}}
			case "pool.query":
				result = []Pool{{ID: 1, Name: "tank", Status: "ONLINE", Healthy: true, Size: 8_000_000_000_000, Alloc: 2_000_000_000_000, Free: 6_000_000_000_000}}
			case "pool.dataset.query":
				result = []Dataset{{ID: "tank/solar", Name: "tank/solar", Pool: "tank", Mountpoint: "/mnt/tank/solar"}}
			case "sharing.smb.query":
				result = []SMBShare{{ID: 1, Name: "media", Path: "/mnt/tank/media", Enabled: true}}
			case "app.query":
				result = []App{{Name: "jellyfin", State: "RUNNING", Version: "10.10.6"}}
			case "virt.instance.query":
				result = []VirtInstance{{ID: "bazzite", Name: "bazzite", Type: "VM", Status: "STOPPED", CPU: "6", Memory: 16 << 30}}
			case "alert.list":
				result = []Alert{{UUID: "a1", Level: "WARNING", Formatted: "Pool scrub overdue"}}
			case "update.check_available":
				result = UpdateInfo{Status: "AVAILABLE", Version: "TrueNAS-SCALE-25.04.2"}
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

	// Invalid API key rejected
	bad := NewClient(Config{Host: srv.URL, APIKey: "bad-key"})
	if err := bad.Connect(ctx); err == nil {
		t.Fatalf("expected invalid API key to fail auth")
	}

	c := NewClient(Config{Host: srv.URL, APIKey: "valid-key"})
	if err := c.Connect(ctx); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer c.Close()

	snap := c.FetchSnapshot(ctx)
	if !snap.Connected || len(snap.UnusedDisks) != 2 || len(snap.Pools) != 1 {
		t.Fatalf("unexpected TrueNAS snapshot: %+v", snap)
	}

	if err := c.CreatePool(ctx, "tank2", "MIRROR", []string{"sdc", "sdd"}); err != nil {
		t.Fatalf("CreatePool failed: %v", err)
	}
	if err := c.ScrubPool(ctx, 1); err != nil {
		t.Fatalf("ScrubPool failed: %v", err)
	}
	if created, err := c.BootstrapSolarDatasets(ctx, "tank"); err != nil || len(created) != 7 {
		t.Fatalf("BootstrapSolarDatasets failed: %v (%d)", err, len(created))
	}
	if err := c.DeployComposeApp(ctx, "immich", "services:\n  immich:\n    image: ghcr.io/immich-app/immich-server:release\n"); err != nil {
		t.Fatalf("DeployComposeApp failed: %v", err)
	}
	if err := c.AppAction(ctx, "jellyfin", "start"); err != nil {
		t.Fatalf("AppAction failed: %v", err)
	}
	if err := c.CreateInstance(ctx, "cachyos-dev", "VM", "cachyos", 4, 8<<30); err != nil {
		t.Fatalf("CreateInstance failed: %v", err)
	}
	if err := c.DismissAlert(ctx, "a1"); err != nil {
		t.Fatalf("DismissAlert failed: %v", err)
	}
	upd, err := c.CheckUpdates(ctx)
	if err != nil || upd.Status != "AVAILABLE" {
		t.Fatalf("CheckUpdates failed: %v (%+v)", err, upd)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, want := range []string{"pool.create", "pool.scrub", "pool.dataset.create", "app.create", "virt.instance.create", "alert.dismiss", "update.check_available"} {
		if methods[want] == 0 {
			t.Errorf("expected TrueNAS RPC method %q to be called", want)
		}
	}
}
