package truenas

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestTrueNASWebSocketFullLifecycleAndAsyncJobs(t *testing.T) {
	var mu sync.Mutex
	methods := map[string]int{}
	jobPolls := map[int]int{}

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
				result = SystemInfo{Hostname: "poweredge-nas", Version: "TrueNAS-SCALE-25.04.2.6", Cores: 16, PhysMemBytes: 64 << 30}
			case "disk.query":
				result = []Disk{{Name: "sdb", Model: "Seagate Exos", Size: 4_000_000_000_000, Type: "HDD", SectorSize: 512}}
			case "disk.get_unused":
				result = []Disk{
					{Name: "sdc", Model: "Seagate Exos", Size: 4_000_000_000_000, Type: "HDD", SectorSize: 512},
					{Name: "sdd", Model: "Seagate Exos", Size: 4_000_000_000_000, Type: "HDD", SectorSize: 512},
				}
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
			case "disk.temperatures":
				result = map[string]int{"sdb": 34}
			case "service.query":
				result = []ServiceInfo{{ID: 4, Service: "cifs", Enable: true, State: "RUNNING"}}
			case "zfs.snapshot.query":
				result = []SnapshotEntry{{ID: "tank/solar@daily-1", Dataset: "tank/solar", SnapshotName: "daily-1"}}
			case "zfs.snapshot.create":
				result = SnapshotEntry{ID: "tank/solar@pre-mod", Dataset: "tank/solar", SnapshotName: "pre-mod"}
			case "zfs.snapshot.rollback", "zfs.snapshot.delete", "service.start", "service.stop", "service.restart", "service.update":
				result = true
			case "filesystem.listdir":
				result = []FileEntry{{Path: "/mnt/tank", Name: "tank", Type: "DIRECTORY", Size: 0}}
			case "app.container_ids":
				result = map[string]any{"abc123456789": map[string]any{"service_name": "jellyfin", "state": "running"}}
			case "update.check_available":
				result = UpdateInfo{Status: "AVAILABLE", Version: "TrueNAS-SCALE-25.10.10"}

			// Real TrueNAS SCALE @job methods return integer Job IDs!
			case "pool.create":
				result = 101
			case "pool.scrub.scrub":
				result = 102
			case "docker.config":
				result = DockerConfig{Pool: ""}
			case "docker.update":
				result = 106
			case "virt.global.config":
				result = VirtGlobalConfig{Pool: "", State: "NO_POOL"}
			case "virt.global.update":
				result = 107
			case "app.create":
				// Simulate failing job if app_name == "broken-app"
				if len(req.Params) > 0 {
					if m, ok := req.Params[0].(map[string]any); ok && m["app_name"] == "broken-app" {
						result = 999
						break
					}
				}
				result = 103
			case "app.start":
				result = 104
			case "virt.instance.create":
				result = 105
			case "core.get_jobs":
				// Inspect filter for job ID: params = [[["id", "=", jobID]]]
				jobID := 0
				if len(req.Params) > 0 {
					if filters, ok := req.Params[0].([]any); ok && len(filters) > 0 {
						if clause, ok := filters[0].([]any); ok && len(clause) == 3 {
							if f, ok := clause[2].(float64); ok {
								jobID = int(f)
							}
						}
					}
				}
				if jobID == 0 {
					result = []Job{
						{ID: 105, Method: "virt.instance.create", State: "SUCCESS", Progress: JobProgress{Percent: 100, Description: "Done"}},
					}
					break
				}
				mu.Lock()
				jobPolls[jobID]++
				pollCount := jobPolls[jobID]
				mu.Unlock()

				if jobID == 999 {
					if pollCount == 1 {
						result = []Job{{ID: 999, Method: "app.create", State: "RUNNING", Progress: JobProgress{Percent: 30, Description: "Pulling image"}}}
					} else {
						result = []Job{{ID: 999, Method: "app.create", State: "FAILED", Progress: JobProgress{Percent: 30, Description: "Pull failed"}, Error: "manifest unknown for image"}}
					}
					break
				}

				if pollCount == 1 {
					result = []Job{{ID: jobID, Method: "async.op", State: "RUNNING", Progress: JobProgress{Percent: 45, Description: "Working"}}}
				} else {
					result = []Job{{ID: jobID, Method: "async.op", State: "SUCCESS", Progress: JobProgress{Percent: 100, Description: "Complete"}}}
				}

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
	c.PollInterval = 10 * time.Millisecond
	if err := c.Connect(ctx); err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer c.Close()

	snap := c.FetchSnapshot(ctx)
	if !snap.Connected || len(snap.UnusedDisks) != 2 || len(snap.Pools) != 1 {
		t.Fatalf("unexpected TrueNAS snapshot: %+v", snap)
	}

	var seenProgress []float64
	if err := c.CreatePool(ctx, "tank2", "MIRROR", []string{"sdc", "sdd"}, func(j Job) {
		seenProgress = append(seenProgress, j.Progress.Percent)
	}); err != nil {
		t.Fatalf("CreatePool failed: %v", err)
	}
	if len(seenProgress) < 2 || seenProgress[0] != 45 || seenProgress[len(seenProgress)-1] != 100 {
		t.Fatalf("expected async job progress callbacks [45, 100], got %v", seenProgress)
	}

	scrubJobID, err := c.ScrubPoolByName(ctx, "tank")
	if err != nil || scrubJobID != 102 {
		t.Fatalf("ScrubPoolByName failed: id=%d err=%v", scrubJobID, err)
	}

	if created, err := c.BootstrapSolarDatasets(ctx, "tank"); err != nil || len(created) != 7 {
		t.Fatalf("BootstrapSolarDatasets failed: %v (%d)", err, len(created))
	}
	if err := c.EnsureDockerPool(ctx, "tank"); err != nil {
		t.Fatalf("EnsureDockerPool failed: %v", err)
	}
	if err := c.EnsureVirtPool(ctx, "tank"); err != nil {
		t.Fatalf("EnsureVirtPool failed: %v", err)
	}
	if sn, err := c.CreateSnapshot(ctx, "tank/solar", "pre-mod"); err != nil || sn.ID != "tank/solar@pre-mod" {
		t.Fatalf("CreateSnapshot failed: %+v %v", sn, err)
	}
	if err := c.RollbackSnapshot(ctx, "tank/solar@pre-mod"); err != nil {
		t.Fatalf("RollbackSnapshot failed: %v", err)
	}
	if err := c.ControlService(ctx, "cifs", "start"); err != nil {
		t.Fatalf("ControlService failed: %v", err)
	}
	if entries, err := c.ListDir(ctx, "/mnt"); err != nil || len(entries) != 1 {
		t.Fatalf("ListDir failed: %+v %v", entries, err)
	}
	if ctrs, err := c.AppContainers(ctx, "jellyfin"); err != nil || len(ctrs) != 1 {
		t.Fatalf("AppContainers failed: %+v %v", ctrs, err)
	}
	if err := c.DeployComposeApp(ctx, "immich", "services:\n  immich:\n    image: ghcr.io/immich-app/immich-server:release\n"); err != nil {
		t.Fatalf("DeployComposeApp failed: %v", err)
	}

	// Verify FAILED TrueNAS async jobs actually surface an error instead of returning false success!
	err = c.DeployComposeApp(ctx, "broken-app", "services:\n  broken:\n    image: nope:latest\n")
	if err == nil || !strings.Contains(err.Error(), "manifest unknown") {
		t.Fatalf("expected FAILED async job error containing 'manifest unknown', got: %v", err)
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
	jobs, err := c.ListJobs(ctx, 10)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("ListJobs failed: %v (%+v)", err, jobs)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, want := range []string{"pool.create", "pool.scrub.scrub", "pool.dataset.create", "app.create", "virt.instance.create", "core.get_jobs", "alert.dismiss", "update.check_available"} {
		if methods[want] == 0 {
			t.Errorf("expected TrueNAS RPC method %q to be called", want)
		}
	}
}
