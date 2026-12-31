package cluster

import "time"

// NodeRole describes the primary responsibility of a machine in the SolarOS cluster.
type NodeRole string

const (
	RoleStorageHub NodeRole = "storage-hub"
	RoleAICompute  NodeRole = "ai-compute"
	RoleCompute    NodeRole = "compute"
	RoleEdge       NodeRole = "edge"
)

// NodeStatus represents the derived liveness of a cluster node.
// Unlike rigid enterprise clusters, worker nodes (AI PCs, laptops) may sleep freely.
type NodeStatus string

const (
	StatusOnline   NodeStatus = "online"
	StatusSleeping NodeStatus = "sleeping"
	StatusOffline  NodeStatus = "offline"
)

type GPUInfo struct {
	Name   string `json:"name"`
	Vendor string `json:"vendor"`
	VRAMMB uint64 `json:"vram_mb,omitempty"`
}

type DiskInfo struct {
	Name      string `json:"name"`
	Model     string `json:"model,omitempty"`
	SizeBytes uint64 `json:"size_bytes"`
	Transport string `json:"transport,omitempty"`
	IsSSD     bool   `json:"is_ssd"`
}

type HardwareStats struct {
	OS            string     `json:"os"`
	Arch          string     `json:"arch"`
	CPUCores      int        `json:"cpu_cores"`
	MemoryTotalMB uint64     `json:"memory_total_mb"`
	MemoryAvailMB uint64     `json:"memory_avail_mb"`
	GPUs          []GPUInfo  `json:"gpus,omitempty"`
	Disks         []DiskInfo `json:"disks,omitempty"`
}

type Node struct {
	ID       string        `json:"id"`
	Hostname string        `json:"hostname"`
	Role     NodeRole      `json:"role"`
	Address  string        `json:"address,omitempty"`
	Status   NodeStatus    `json:"status"`
	AuthKey  string        `json:"-"`
	JoinedAt time.Time     `json:"joined_at"`
	LastSeen time.Time     `json:"last_seen"`
	Hardware HardwareStats `json:"hardware"`
}

type JoinToken struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	Used      bool      `json:"used"`
}

type JoinRequest struct {
	Token    string        `json:"token"`
	Hostname string        `json:"hostname"`
	Role     NodeRole      `json:"role"`
	Address  string        `json:"address,omitempty"`
	Hardware HardwareStats `json:"hardware"`
}

type JoinResponse struct {
	NodeID  string `json:"node_id"`
	AuthKey string `json:"auth_key"`
}

type HeartbeatRequest struct {
	NodeID   string        `json:"node_id"`
	AuthKey  string        `json:"auth_key"`
	Address  string        `json:"address,omitempty"`
	Hardware HardwareStats `json:"hardware"`
}
