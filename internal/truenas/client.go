package truenas

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// Config holds connection settings for a live TrueNAS SCALE node (24.10+ / 25.04+ JSON-RPC 2.0 WebSocket API).
type Config struct {
	Host               string `json:"host"` // e.g. https://192.168.1.50 or 127.0.0.1
	APIKey             string `json:"api_key"`
	InsecureSkipVerify bool   `json:"insecure_skip_verify"`
}

type SystemInfo struct {
	Version       string  `json:"version"`
	Hostname      string  `json:"hostname"`
	PhysMemBytes  uint64  `json:"physmem"`
	Model         string  `json:"model"`
	Cores         int     `json:"cores"`
	UptimeSeconds float64 `json:"uptime_seconds"`
}

type Disk struct {
	Name         string `json:"name"`
	Identifier   string `json:"identifier"`
	Model        string `json:"model"`
	Serial       string `json:"serial"`
	Size         uint64 `json:"size"`
	Type         string `json:"type"` // HDD | SSD
	Pool         string `json:"pool"`
	Subsystem    string `json:"subsystem"`
	Bus          string `json:"bus,omitempty"`
	RotationRate *int   `json:"rotationrate,omitempty"`
	SectorSize   int    `json:"sectorsize"`
	Temperature  *int   `json:"temperature,omitempty"`
}

type DockerConfig struct {
	Pool    string `json:"pool"`
	Dataset string `json:"dataset"`
	Nvidia  bool   `json:"nvidia"`
}

type VirtGlobalConfig struct {
	Pool    string `json:"pool"`
	Dataset string `json:"dataset"`
	State   string `json:"state"` // INITIALIZED | NO_POOL | ...
}

type ServiceInfo struct {
	ID      int    `json:"id"`
	Service string `json:"service"` // cifs | nfs | ssh | smartd
	Enable  bool   `json:"enable"`
	State   string `json:"state"` // RUNNING | STOPPED
}

type SnapshotEntry struct {
	ID           string `json:"id"`
	Dataset      string `json:"dataset"`
	SnapshotName string `json:"snapshot_name"`
}

type FileEntry struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Type string `json:"type"` // DIRECTORY | FILE | SYMLINK
	Size int64  `json:"size"`
}

type AppContainer struct {
	ID          string `json:"id"`
	ServiceName string `json:"service_name"`
	State       string `json:"state"`
}

type Pool struct {
	ID       int             `json:"id"`
	Name     string          `json:"name"`
	GUID     string          `json:"guid"`
	Status   string          `json:"status"`
	Healthy  bool            `json:"healthy"`
	Size     uint64          `json:"size"`
	Alloc    uint64          `json:"allocated"`
	Free     uint64          `json:"free"`
	Topology json.RawMessage `json:"topology,omitempty"`
}

type ZFSPropValue struct {
	Parsed uint64 `json:"parsed"`
	Value  string `json:"value,omitempty"`
}

type Dataset struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Pool       string        `json:"pool"`
	Mountpoint string        `json:"mountpoint"`
	Used       *ZFSPropValue `json:"used,omitempty"`
	Available  *ZFSPropValue `json:"available,omitempty"`
}

type SMBShare struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	Comment     string `json:"comment"`
	Enabled     bool   `json:"enabled"`
	GuestOK     bool   `json:"guestok"`
	TimeMachine bool   `json:"timemachine"`
}

type App struct {
	Name    string `json:"name"`
	State   string `json:"state"` // RUNNING | STOPPED | DEPLOYING
	Version string `json:"human_version"`
	Upgrade bool   `json:"upgrade_available"`
}

type VirtInstance struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Type   string `json:"type"`   // VM | CONTAINER
	Status string `json:"status"` // RUNNING | STOPPED
	CPU    string `json:"cpu"`
	Memory uint64 `json:"memory"`
}

type Alert struct {
	UUID      string `json:"uuid"`
	Level     string `json:"level"` // INFO | WARNING | CRITICAL
	Formatted string `json:"formatted"`
	Dismissed bool   `json:"dismissed"`
}

type UpdateInfo struct {
	Status  string `json:"status"` // AVAILABLE | UNAVAILABLE
	Version string `json:"version,omitempty"`
}

// JobProgress represents the progress sub-object of a TrueNAS SCALE middleware job.
type JobProgress struct {
	Percent     float64 `json:"percent"`
	Description string  `json:"description"`
}

// Job represents an asynchronous TrueNAS SCALE job returned by core.get_jobs.
type Job struct {
	ID          int             `json:"id"`
	Method      string          `json:"method"`
	State       string          `json:"state"` // WAITING | RUNNING | SUCCESS | FAILED | ABORTED
	Progress    JobProgress     `json:"progress"`
	Result      json.RawMessage `json:"result,omitempty"`
	Error       string          `json:"error,omitempty"`
	LogsExcerpt string          `json:"logs_excerpt,omitempty"`
}

// ProgressFunc receives live progress updates while polling an asynchronous TrueNAS job.
type ProgressFunc func(Job)

// Snapshot aggregates live state fetched directly from a connected TrueNAS SCALE instance.
type Snapshot struct {
	Connected   bool            `json:"connected"`
	Host        string          `json:"host,omitempty"`
	Error       string          `json:"error,omitempty"`
	System      *SystemInfo     `json:"system,omitempty"`
	Disks       []Disk          `json:"disks"`
	UnusedDisks []Disk          `json:"unused_disks"`
	Pools       []Pool          `json:"pools"`
	Datasets    []Dataset       `json:"datasets"`
	Shares      []SMBShare      `json:"shares"`
	Apps        []App           `json:"apps"`
	Instances   []VirtInstance  `json:"instances"`
	Alerts      []Alert         `json:"alerts"`
	Services    []ServiceInfo   `json:"services"`
	Snapshots   []SnapshotEntry `json:"snapshots"`
	DockerPool  string          `json:"docker_pool,omitempty"`
	VirtPool    string          `json:"virt_pool,omitempty"`
	RefreshedAt time.Time       `json:"refreshed_at"`
}

// Client speaks TrueNAS SCALE's official JSON-RPC 2.0 WebSocket protocol (/api/current).
type Client struct {
	cfg          Config
	mu           sync.Mutex
	conn         *websocket.Conn
	reqID        atomic.Uint64
	authed       bool
	PollInterval time.Duration
}

func NewClient(cfg Config) *Client {
	return &Client{
		cfg:          cfg,
		PollInterval: 500 * time.Millisecond,
	}
}

func (c *Client) Config() Config {
	return c.cfg
}

// WebSocketURL converts a user-entered host ("192.168.1.50", "https://nas.local") into the TrueNAS /api/current WS URL.
func WebSocketURL(host string) (string, error) {
	h := strings.TrimSpace(host)
	if h == "" {
		return "", errors.New("TrueNAS host is required")
	}
	if strings.HasPrefix(h, "ws://") || strings.HasPrefix(h, "wss://") {
		if strings.HasSuffix(h, "/api/current") {
			return h, nil
		}
		return strings.TrimRight(h, "/") + "/api/current", nil
	}
	scheme := "wss"
	if strings.HasPrefix(h, "http://") {
		scheme = "ws"
		h = strings.TrimPrefix(h, "http://")
	} else {
		h = strings.TrimPrefix(h, "https://")
	}
	h = strings.TrimRight(h, "/")
	return fmt.Sprintf("%s://%s/api/current", scheme, h), nil
}

// Connect dials TrueNAS SCALE and authenticates via auth.login_with_api_key.
func (c *Client) Connect(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connectLocked(ctx)
}

func (c *Client) connectLocked(ctx context.Context) error {
	wsURL, err := WebSocketURL(c.cfg.Host)
	if err != nil {
		return err
	}
	if strings.TrimSpace(c.cfg.APIKey) == "" {
		return errors.New("TrueNAS API key is required")
	}

	if c.conn != nil {
		_ = c.conn.Close(websocket.StatusNormalClosure, "reconnecting")
		c.conn = nil
		c.authed = false
	}

	dialOpts := &websocket.DialOptions{
		HTTPClient: &http.Client{
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: c.cfg.InsecureSkipVerify},
			},
		},
	}
	conn, _, err := websocket.Dial(ctx, wsURL, dialOpts)
	if err != nil {
		return fmt.Errorf("dial TrueNAS %s: %w", wsURL, err)
	}
	conn.SetReadLimit(16 << 20)
	c.conn = conn

	var ok bool
	if err := c.callLocked(ctx, "auth.login_with_api_key", []any{c.cfg.APIKey}, &ok); err != nil {
		_ = conn.Close(websocket.StatusNormalClosure, "auth error")
		c.conn = nil
		return fmt.Errorf("TrueNAS auth failed: %w", err)
	}
	if !ok {
		_ = conn.Close(websocket.StatusNormalClosure, "auth rejected")
		c.conn = nil
		return errors.New("TrueNAS rejected API key")
	}
	c.authed = true
	return nil
}

func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return nil
	}
	err := c.conn.Close(websocket.StatusNormalClosure, "closing")
	c.conn = nil
	c.authed = false
	return err
}

// Call executes any TrueNAS SCALE JSON-RPC 2.0 method with automatic single reconnect on broken socket.
func (c *Client) Call(ctx context.Context, method string, params any, out any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil || !c.authed {
		if err := c.connectLocked(ctx); err != nil {
			return err
		}
	}
	err := c.callLocked(ctx, method, params, out)
	if err != nil && !strings.Contains(err.Error(), "TrueNAS RPC") {
		// Retry once on transient WebSocket drop
		if recErr := c.connectLocked(ctx); recErr == nil {
			return c.callLocked(ctx, method, params, out)
		}
	}
	return err
}

func (c *Client) callLocked(ctx context.Context, method string, params any, out any) error {
	id := c.reqID.Add(1)
	if params == nil {
		params = []any{}
	}
	reqBytes, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	})
	if err != nil {
		return err
	}
	if err := c.conn.Write(ctx, websocket.MessageText, reqBytes); err != nil {
		return err
	}

	for {
		_, msg, err := c.conn.Read(ctx)
		if err != nil {
			return err
		}
		var env struct {
			ID     uint64          `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
				Data    *struct {
					Reason string `json:"reason"`
				} `json:"data,omitempty"`
			} `json:"error"`
		}
		if err := json.Unmarshal(msg, &env); err != nil {
			continue
		}
		if env.ID != id {
			continue
		}
		if env.Error != nil {
			detail := env.Error.Message
			if env.Error.Data != nil && env.Error.Data.Reason != "" && !strings.Contains(detail, env.Error.Data.Reason) {
				detail = detail + ": " + env.Error.Data.Reason
			}
			return fmt.Errorf("TrueNAS RPC %s error %d: %s", method, env.Error.Code, detail)
		}
		if out != nil && len(env.Result) > 0 {
			return json.Unmarshal(env.Result, out)
		}
		return nil
	}
}

// GetJob fetches the live state and progress of a single TrueNAS SCALE middleware job via core.get_jobs.
func (c *Client) GetJob(ctx context.Context, jobID int) (Job, error) {
	var jobs []Job
	filters := []any{[]any{"id", "=", jobID}}
	if err := c.Call(ctx, "core.get_jobs", []any{filters}, &jobs); err != nil {
		return Job{}, err
	}
	if len(jobs) == 0 {
		return Job{}, fmt.Errorf("TrueNAS job #%d not found", jobID)
	}
	return jobs[0], nil
}

// ListJobs fetches recent TrueNAS SCALE background jobs via core.get_jobs.
func (c *Client) ListJobs(ctx context.Context, limit int) ([]Job, error) {
	if limit <= 0 {
		limit = 25
	}
	var jobs []Job
	opts := map[string]any{
		"order_by": []string{"-id"},
		"limit":    limit,
	}
	if err := c.Call(ctx, "core.get_jobs", []any{[]any{}, opts}, &jobs); err != nil {
		return nil, err
	}
	if jobs == nil {
		jobs = []Job{}
	}
	return jobs, nil
}

// WaitJob polls core.get_jobs until jobID finishes with SUCCESS, FAILED, or ABORTED.
func (c *Client) WaitJob(ctx context.Context, jobID int, onProgress ProgressFunc) (Job, error) {
	interval := c.PollInterval
	if interval <= 0 {
		interval = 500 * time.Millisecond
	}
	var lastPct float64 = -1
	var lastDesc string

	for {
		job, err := c.GetJob(ctx, jobID)
		if err != nil {
			return Job{}, err
		}
		if onProgress != nil && (job.Progress.Percent != lastPct || job.Progress.Description != lastDesc) {
			lastPct = job.Progress.Percent
			lastDesc = job.Progress.Description
			onProgress(job)
		}
		switch strings.ToUpper(job.State) {
		case "SUCCESS":
			return job, nil
		case "FAILED", "ABORTED":
			msg := strings.TrimSpace(job.Error)
			if msg == "" {
				msg = strings.TrimSpace(job.LogsExcerpt)
			}
			if msg == "" {
				msg = fmt.Sprintf("job #%d ended in state %s", jobID, job.State)
			}
			return job, fmt.Errorf("TrueNAS job #%d (%s) %s: %s", jobID, job.Method, job.State, msg)
		}

		select {
		case <-ctx.Done():
			return job, fmt.Errorf("timed out waiting for TrueNAS job #%d: %w", jobID, ctx.Err())
		case <-time.After(interval):
		}
	}
}

// CallJob invokes an asynchronous TrueNAS @job RPC method and waits until completion via core.get_jobs.
// If the server returns a synchronous non-integer result, it returns immediately as SUCCESS.
func (c *Client) CallJob(ctx context.Context, method string, params any, onProgress ProgressFunc) (Job, error) {
	var raw json.RawMessage
	if err := c.Call(ctx, method, params, &raw); err != nil {
		return Job{}, err
	}
	var jobID int
	if err := json.Unmarshal(raw, &jobID); err == nil && jobID > 0 {
		return c.WaitJob(ctx, jobID, onProgress)
	}
	return Job{Method: method, State: "SUCCESS", Result: raw}, nil
}

// StartJob invokes a long-running TrueNAS @job RPC method (such as pool scrub) and returns its job ID immediately.
func (c *Client) StartJob(ctx context.Context, method string, params any) (int, error) {
	var raw json.RawMessage
	if err := c.Call(ctx, method, params, &raw); err != nil {
		return 0, err
	}
	var jobID int
	if err := json.Unmarshal(raw, &jobID); err == nil && jobID > 0 {
		return jobID, nil
	}
	return 0, nil
}

// FetchSnapshot queries live system info, disks, unused disks, pools, datasets, shares, apps, VMs, and alerts.
func (c *Client) FetchSnapshot(ctx context.Context) Snapshot {
	snap := Snapshot{
		Connected:   true,
		Host:        c.cfg.Host,
		Disks:       []Disk{},
		UnusedDisks: []Disk{},
		Pools:       []Pool{},
		Datasets:    []Dataset{},
		Shares:      []SMBShare{},
		Apps:        []App{},
		Instances:   []VirtInstance{},
		Alerts:      []Alert{},
		Services:    []ServiceInfo{},
		Snapshots:   []SnapshotEntry{},
		RefreshedAt: time.Now().UTC(),
	}

	var sys SystemInfo
	if err := c.Call(ctx, "system.info", nil, &sys); err == nil {
		snap.System = &sys
	} else {
		snap.Connected = false
		snap.Error = err.Error()
		return snap
	}
	diskOpts := []any{[]any{}, map[string]any{"extra": map[string]any{"pools": true}}}
	if err := c.Call(ctx, "disk.query", diskOpts, &snap.Disks); err != nil {
		_ = c.Call(ctx, "disk.query", nil, &snap.Disks)
	}
	_ = c.Call(ctx, "disk.get_unused", nil, &snap.UnusedDisks)
	_ = c.Call(ctx, "pool.query", nil, &snap.Pools)
	// Fallback: map pool membership from pool topology JSON if TrueNAS omitted disk.pool
	if len(snap.Pools) > 0 && len(snap.Disks) > 0 {
		for i := range snap.Disks {
			if snap.Disks[i].Pool != "" || snap.Disks[i].Name == "" {
				continue
			}
			needle := `"` + snap.Disks[i].Name + `"`
			for _, p := range snap.Pools {
				if len(p.Topology) > 0 && strings.Contains(string(p.Topology), needle) {
					snap.Disks[i].Pool = p.Name
					break
				}
			}
		}
	}
	_ = c.Call(ctx, "pool.dataset.query", nil, &snap.Datasets)
	_ = c.Call(ctx, "sharing.smb.query", nil, &snap.Shares)
	_ = c.Call(ctx, "app.query", nil, &snap.Apps)
	_ = c.Call(ctx, "virt.instance.query", nil, &snap.Instances)
	_ = c.Call(ctx, "alert.list", nil, &snap.Alerts)

	if len(snap.Disks) > 0 {
		names := make([]string, 0, len(snap.Disks))
		for _, d := range snap.Disks {
			names = append(names, d.Name)
		}
		if temps, err := c.DiskTemperatures(ctx, names); err == nil {
			for i := range snap.Disks {
				if t, ok := temps[snap.Disks[i].Name]; ok && t > 0 {
					v := t
					snap.Disks[i].Temperature = &v
				}
			}
		}
	}
	if svcs, err := c.ListServices(ctx); err == nil {
		snap.Services = svcs
	}
	if snaps, err := c.ListSnapshots(ctx, 30); err == nil {
		snap.Snapshots = snaps
	}
	var dCfg DockerConfig
	if err := c.Call(ctx, "docker.config", nil, &dCfg); err == nil {
		snap.DockerPool = dCfg.Pool
	}
	var vCfg VirtGlobalConfig
	if err := c.Call(ctx, "virt.global.config", nil, &vCfg); err == nil {
		snap.VirtPool = vCfg.Pool
	}

	return snap
}

// DiskTemperatures fetches live drive temperatures in Celsius from TrueNAS SCALE.
func (c *Client) DiskTemperatures(ctx context.Context, diskNames []string) (map[string]int, error) {
	if len(diskNames) == 0 {
		return map[string]int{}, nil
	}
	var raw map[string]*int
	if err := c.Call(ctx, "disk.temperatures", []any{diskNames}, &raw); err != nil {
		return nil, err
	}
	out := make(map[string]int, len(raw))
	for k, v := range raw {
		if v != nil {
			out[k] = *v
		}
	}
	return out, nil
}

// ListServices queries key TrueNAS system services (SMB/cifs, NFS, SSH, SMARTD).
func (c *Client) ListServices(ctx context.Context) ([]ServiceInfo, error) {
	var svcs []ServiceInfo
	filters := []any{[]any{"service", "in", []string{"cifs", "nfs", "ssh", "smartd"}}}
	if err := c.Call(ctx, "service.query", []any{filters}, &svcs); err != nil {
		return nil, err
	}
	if svcs == nil {
		svcs = []ServiceInfo{}
	}
	return svcs, nil
}

// ListSnapshots returns recent ZFS snapshots excluding internal boot-pool snapshots.
func (c *Client) ListSnapshots(ctx context.Context, limit int) ([]SnapshotEntry, error) {
	if limit <= 0 {
		limit = 30
	}
	var all []SnapshotEntry
	opts := map[string]any{"select": []string{"id", "dataset", "snapshot_name"}, "limit": limit * 2}
	if err := c.Call(ctx, "zfs.snapshot.query", []any{[]any{}, opts}, &all); err != nil {
		return nil, err
	}
	filtered := make([]SnapshotEntry, 0, len(all))
	for _, s := range all {
		if strings.HasPrefix(s.Dataset, "boot-pool") {
			continue
		}
		filtered = append(filtered, s)
		if len(filtered) >= limit {
			break
		}
	}
	return filtered, nil
}

// CreateSnapshot creates a real atomic ZFS snapshot on TrueNAS SCALE (e.g. tank/solar/gameservers/mc@pre-mod).
func (c *Client) CreateSnapshot(ctx context.Context, dataset, snapName string) (SnapshotEntry, error) {
	ds := strings.TrimSpace(dataset)
	sn := strings.TrimSpace(snapName)
	if ds == "" || sn == "" {
		return SnapshotEntry{}, errors.New("dataset and snapshot name are required")
	}
	var out SnapshotEntry
	err := c.Call(ctx, "zfs.snapshot.create", []any{map[string]any{
		"dataset":   ds,
		"name":      sn,
		"recursive": false,
	}}, &out)
	if err == nil && out.ID == "" {
		out = SnapshotEntry{ID: ds + "@" + sn, Dataset: ds, SnapshotName: sn}
	}
	return out, err
}

// RollbackSnapshot rolls a ZFS dataset back to snapshotID cleanly.
func (c *Client) RollbackSnapshot(ctx context.Context, snapshotID string) error {
	if strings.TrimSpace(snapshotID) == "" {
		return errors.New("snapshot_id is required")
	}
	return c.Call(ctx, "zfs.snapshot.rollback", []any{snapshotID, map[string]any{"force": true}}, nil)
}

// DeleteSnapshot deletes a ZFS snapshot by full ID (dataset@name).
func (c *Client) DeleteSnapshot(ctx context.Context, snapshotID string) error {
	if strings.TrimSpace(snapshotID) == "" {
		return errors.New("snapshot_id is required")
	}
	return c.Call(ctx, "zfs.snapshot.delete", []any{snapshotID}, nil)
}

// CreatePool creates a real OpenZFS pool on TrueNAS SCALE (topology: STRIPE | MIRROR | RAIDZ1 | RAIDZ2) and waits for completion.
func (c *Client) CreatePool(ctx context.Context, name, topology string, diskNames []string, onProgress ...ProgressFunc) error {
	if strings.TrimSpace(name) == "" || len(diskNames) == 0 {
		return errors.New("pool name and at least one disk are required")
	}
	topo := strings.ToUpper(strings.TrimSpace(topology))
	switch topo {
	case "STRIPE", "MIRROR", "RAIDZ1", "RAIDZ2":
	default:
		return fmt.Errorf("unsupported ZFS topology: %s", topology)
	}
	payload := map[string]any{
		"name":                    name,
		"allow_duplicate_serials": true,
		"topology": map[string]any{
			"data": []map[string]any{
				{"type": topo, "disks": diskNames},
			},
		},
	}
	var cb ProgressFunc
	if len(onProgress) > 0 {
		cb = onProgress[0]
	}
	_, err := c.CallJob(ctx, "pool.create", []any{payload}, cb)
	return err
}

// ScrubPool starts an asynchronous ZFS scrub on TrueNAS SCALE and returns the TrueNAS job ID immediately.
func (c *Client) ScrubPool(ctx context.Context, poolID int) (int, error) {
	return c.StartJob(ctx, "pool.scrub", []any{poolID, "START"})
}

// ScrubPoolByName starts a ZFS scrub using TrueNAS 25.04+'s pool.scrub.scrub(name, action) method.
func (c *Client) ScrubPoolByName(ctx context.Context, poolName string) (int, error) {
	if strings.TrimSpace(poolName) == "" {
		return 0, errors.New("pool name is required")
	}
	return c.StartJob(ctx, "pool.scrub.scrub", []any{poolName, "START"})
}

// CreateDataset creates a real ZFS dataset (e.g. "tank/solar/data") with LZ4 compression.
func (c *Client) CreateDataset(ctx context.Context, fullName string) error {
	return c.Call(ctx, "pool.dataset.create", []any{map[string]any{
		"name":        fullName,
		"type":        "FILESYSTEM",
		"compression": "LZ4",
		"atime":       "OFF",
	}}, nil)
}

// BootstrapSolarDatasets initializes the clean unified SolarOS ZFS dataset hierarchy on a TrueNAS pool.
func (c *Client) BootstrapSolarDatasets(ctx context.Context, poolName string) ([]string, error) {
	p := strings.TrimSpace(poolName)
	if p == "" {
		return nil, errors.New("pool name is required")
	}
	paths := []string{
		p + "/solar",
		p + "/solar/data",
		p + "/solar/photos",
		p + "/solar/documents",
		p + "/solar/appdata",
		p + "/solar/gameservers",
		p + "/solar/backups",
	}
	var created []string
	for _, ds := range paths {
		if err := c.CreateDataset(ctx, ds); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "already exists") {
				continue
			}
			return created, fmt.Errorf("create dataset %s: %w", ds, err)
		}
		created = append(created, ds)
	}
	return created, nil
}

func (c *Client) CreateSMBShare(ctx context.Context, name, path string, guestOK, timeMachine bool) error {
	return c.Call(ctx, "sharing.smb.create", []any{map[string]any{
		"name":        name,
		"path":        path,
		"guestok":     guestOK,
		"timemachine": timeMachine,
		"enabled":     true,
	}}, nil)
}

func (c *Client) DeleteSMBShare(ctx context.Context, id int) error {
	return c.Call(ctx, "sharing.smb.delete", []any{id}, nil)
}

// EnsureDockerPool checks docker.config and configures TrueNAS's Docker/Apps pool automatically if unset.
func (c *Client) EnsureDockerPool(ctx context.Context, poolName string, onProgress ...ProgressFunc) error {
	p := strings.TrimSpace(poolName)
	if p == "" {
		return errors.New("pool name is required for Docker initialization")
	}
	var cfg DockerConfig
	if err := c.Call(ctx, "docker.config", nil, &cfg); err == nil && cfg.Pool != "" {
		return nil
	}
	var cb ProgressFunc
	if len(onProgress) > 0 {
		cb = onProgress[0]
	}
	_, err := c.CallJob(ctx, "docker.update", []any{map[string]any{"pool": p}}, cb)
	return err
}

// EnsureVirtPool checks virt.global.config and initializes TrueNAS Incus virtualization storage on poolName if unset.
func (c *Client) EnsureVirtPool(ctx context.Context, poolName string, onProgress ...ProgressFunc) error {
	p := strings.TrimSpace(poolName)
	if p == "" {
		return errors.New("pool name is required for Incus initialization")
	}
	var cfg VirtGlobalConfig
	if err := c.Call(ctx, "virt.global.config", nil, &cfg); err == nil && cfg.Pool != "" {
		return nil
	}
	var cb ProgressFunc
	if len(onProgress) > 0 {
		cb = onProgress[0]
	}
	_, err := c.CallJob(ctx, "virt.global.update", []any{map[string]any{"pool": p}}, cb)
	return err
}

// DeployComposeApp deploys any Docker Compose YAML onto TrueNAS SCALE 24.10+ / 25.04+ as a native Custom App and waits for the job.
func (c *Client) DeployComposeApp(ctx context.Context, appName, composeYAML string, onProgress ...ProgressFunc) error {
	name := strings.ToLower(strings.TrimSpace(appName))
	if name == "" || strings.TrimSpace(composeYAML) == "" {
		return errors.New("app name and compose YAML are required")
	}
	var cb ProgressFunc
	if len(onProgress) > 0 {
		cb = onProgress[0]
	}
	_, err := c.CallJob(ctx, "app.create", []any{map[string]any{
		"app_name":                     name,
		"custom_app":                   true,
		"custom_compose_config_string": composeYAML,
	}}, cb)
	return err
}

func (c *Client) AppAction(ctx context.Context, appName, action string, onProgress ...ProgressFunc) error {
	var cb ProgressFunc
	if len(onProgress) > 0 {
		cb = onProgress[0]
	}
	switch action {
	case "start":
		_, err := c.CallJob(ctx, "app.start", []any{appName}, cb)
		return err
	case "stop":
		_, err := c.CallJob(ctx, "app.stop", []any{appName}, cb)
		return err
	case "upgrade":
		_, err := c.CallJob(ctx, "app.upgrade", []any{appName, map[string]any{}}, cb)
		return err
	case "delete":
		_, err := c.CallJob(ctx, "app.delete", []any{appName, map[string]any{}}, cb)
		return err
	default:
		return fmt.Errorf("unsupported app action: %s", action)
	}
}

// CreateInstance deploys a real Incus VM or system container on TrueNAS SCALE 25.04+ and waits for completion.
func (c *Client) CreateInstance(ctx context.Context, name, instanceType, image string, cpus int, memoryBytes uint64, onProgress ...ProgressFunc) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("instance name is required")
	}
	itype := strings.ToUpper(strings.TrimSpace(instanceType))
	if itype == "" {
		itype = "VM"
	}
	var cb ProgressFunc
	if len(onProgress) > 0 {
		cb = onProgress[0]
	}
	_, err := c.CallJob(ctx, "virt.instance.create", []any{map[string]any{
		"name":      name,
		"type":      itype,
		"image":     image,
		"cpu":       fmt.Sprintf("%d", cpus),
		"memory":    memoryBytes,
		"autostart": false,
	}}, cb)
	return err
}

func (c *Client) InstanceAction(ctx context.Context, instanceID, action string, onProgress ...ProgressFunc) error {
	var cb ProgressFunc
	if len(onProgress) > 0 {
		cb = onProgress[0]
	}
	switch action {
	case "start":
		_, err := c.CallJob(ctx, "virt.instance.start", []any{instanceID}, cb)
		return err
	case "stop":
		_, err := c.CallJob(ctx, "virt.instance.stop", []any{instanceID, map[string]any{"timeout": 30, "force": false}}, cb)
		return err
	case "restart":
		_, err := c.CallJob(ctx, "virt.instance.restart", []any{instanceID, map[string]any{"timeout": 30, "force": false}}, cb)
		return err
	case "delete":
		_, err := c.CallJob(ctx, "virt.instance.delete", []any{instanceID}, cb)
		return err
	default:
		return fmt.Errorf("unsupported VM/container action: %s", action)
	}
}

func (c *Client) DismissAlert(ctx context.Context, uuid string) error {
	return c.Call(ctx, "alert.dismiss", []any{uuid}, nil)
}

func (c *Client) CheckUpdates(ctx context.Context) (UpdateInfo, error) {
	var out UpdateInfo
	err := c.Call(ctx, "update.check_available", nil, &out)
	return out, err
}

// ControlService starts, stops, or restarts a TrueNAS SCALE core service (cifs, nfs, ssh, smartd).
func (c *Client) ControlService(ctx context.Context, serviceName, action string) error {
	svc := strings.ToLower(strings.TrimSpace(serviceName))
	switch svc {
	case "cifs", "nfs", "ssh", "smartd", "ups":
	default:
		return fmt.Errorf("service %q is not managed by SolarOS", serviceName)
	}
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "start":
		return c.Call(ctx, "service.start", []any{svc, map[string]any{"silent": false}}, nil)
	case "stop":
		return c.Call(ctx, "service.stop", []any{svc, map[string]any{"silent": false}}, nil)
	case "restart":
		return c.Call(ctx, "service.restart", []any{svc, map[string]any{"silent": false}}, nil)
	default:
		return fmt.Errorf("unsupported service action: %s", action)
	}
}

// SetServiceAutostart enables or disables boot autostart for a TrueNAS service ID.
func (c *Client) SetServiceAutostart(ctx context.Context, serviceID int, enable bool) error {
	return c.Call(ctx, "service.update", []any{serviceID, map[string]any{"enable": enable}}, nil)
}

// ListDir browses a directory path on TrueNAS SCALE via filesystem.listdir.
func (c *Client) ListDir(ctx context.Context, path string) ([]FileEntry, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		p = "/mnt"
	}
	var entries []FileEntry
	if err := c.Call(ctx, "filesystem.listdir", []any{p}, &entries); err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Type != entries[j].Type {
			return entries[i].Type == "DIRECTORY"
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return entries, nil
}

// AppContainers queries TrueNAS app.container_ids for the containers backing appName.
func (c *Client) AppContainers(ctx context.Context, appName string) ([]AppContainer, error) {
	name := strings.TrimSpace(appName)
	if name == "" {
		return nil, errors.New("app name is required")
	}
	var raw map[string]struct {
		ServiceName string `json:"service_name"`
		State       string `json:"state"`
	}
	if err := c.Call(ctx, "app.container_ids", []any{name}, &raw); err != nil {
		return nil, err
	}
	out := make([]AppContainer, 0, len(raw))
	for id, meta := range raw {
		out = append(out, AppContainer{ID: id, ServiceName: meta.ServiceName, State: meta.State})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ServiceName < out[j].ServiceName })
	return out, nil
}

var reSafeContainerID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{4,127}$`)

// ReadLocalContainerLogs runs `docker logs --tail N --timestamps <id>` safely when running on the TrueNAS host.
func ReadLocalContainerLogs(ctx context.Context, containerID string, tail int) (string, error) {
	cid := strings.TrimSpace(containerID)
	if !reSafeContainerID.MatchString(cid) {
		return "", errors.New("invalid container ID")
	}
	if tail <= 0 || tail > 1000 {
		tail = 200
	}
	cmd := exec.CommandContext(ctx, "docker", "logs", "--tail", fmt.Sprintf("%d", tail), "--timestamps", cid)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("docker logs failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}
