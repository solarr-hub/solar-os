package telemetry

import (
	"runtime"
	"sync"
	"time"
)

// Sample holds one real-time point-in-time snapshot of host CPU, RAM, and I/O telemetry.
type Sample struct {
	TimestampUnix int64   `json:"ts"`
	CPUPercent    float64 `json:"cpu_pct"`
	MemUsedMB     uint64  `json:"mem_used_mb"`
	MemTotalMB    uint64  `json:"mem_total_mb"`
	MemPercent    float64 `json:"mem_pct"`
	NetRxKBps     float64 `json:"net_rx_kbps"`
	NetTxKBps     float64 `json:"net_tx_kbps"`
}

// HostSnapshot returns current real host stats plus a rolling 60-sample history for live charts.
type HostSnapshot struct {
	OS            string   `json:"os"`
	Arch          string   `json:"arch"`
	CPUCores      int      `json:"cpu_cores"`
	UptimeSeconds uint64   `json:"uptime_seconds"`
	Current       Sample   `json:"current"`
	History       []Sample `json:"history"`
}

type Collector struct {
	mu      sync.RWMutex
	maxPts  int
	history []Sample
	started time.Time
}

func NewCollector(maxPoints int) *Collector {
	if maxPoints <= 0 {
		maxPoints = 60
	}
	c := &Collector{
		maxPts:  maxPoints,
		history: make([]Sample, 0, maxPoints),
		started: time.Now(),
	}
	c.recordOnce()
	return c
}

func (c *Collector) Start(interval time.Duration) {
	if interval <= 0 {
		interval = 2 * time.Second
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for range ticker.C {
			c.recordOnce()
		}
	}()
}

func (c *Collector) recordOnce() {
	s := collectOSSample()
	s.TimestampUnix = time.Now().Unix()
	if s.MemTotalMB > 0 {
		s.MemPercent = (float64(s.MemUsedMB) / float64(s.MemTotalMB)) * 100.0
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.history) >= c.maxPts {
		copy(c.history, c.history[1:])
		c.history[len(c.history)-1] = s
	} else {
		c.history = append(c.history, s)
	}
}

func (c *Collector) Snapshot() HostSnapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()

	hist := make([]Sample, len(c.history))
	copy(hist, c.history)
	var cur Sample
	if len(hist) > 0 {
		cur = hist[len(hist)-1]
	}
	up := readHostUptimeSeconds()
	if up == 0 {
		up = uint64(time.Since(c.started).Seconds())
	}
	return HostSnapshot{
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		CPUCores:      runtime.NumCPU(),
		UptimeSeconds: up,
		Current:       cur,
		History:       hist,
	}
}
