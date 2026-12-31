package cluster

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidToken = errors.New("invalid or expired join token")
	ErrUnauthorized = errors.New("invalid node credentials")
	ErrNodeNotFound = errors.New("node not found")
)

type persistedNode struct {
	ID       string        `json:"id"`
	Hostname string        `json:"hostname"`
	Role     NodeRole      `json:"role"`
	Address  string        `json:"address,omitempty"`
	AuthKey  string        `json:"auth_key"`
	JoinedAt time.Time     `json:"joined_at"`
	LastSeen time.Time     `json:"last_seen"`
	Hardware HardwareStats `json:"hardware"`
}

type persistedState struct {
	Nodes map[string]persistedNode `json:"nodes"`
}

// Store maintains the SolarOS cluster registry and pairing tokens.
type Store struct {
	mu        sync.RWMutex
	statePath string
	nodes     map[string]*Node
	tokens    map[string]*JoinToken
}

// NewStore creates a cluster store and reloads persisted nodes if statePath exists.
func NewStore(statePath string) (*Store, error) {
	s := &Store{
		statePath: statePath,
		nodes:     make(map[string]*Node),
		tokens:    make(map[string]*JoinToken),
	}
	if statePath != "" {
		if err := s.load(); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return s, nil
}

// CreateToken mints a single-use human-readable pairing token (e.g. SOLAR-A1B2-C3D4).
func (s *Store) CreateToken(ttl time.Duration) (JoinToken, error) {
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	raw, err := randomHex(4)
	if err != nil {
		return JoinToken{}, err
	}
	upper := strings.ToUpper(raw)
	tok := JoinToken{
		Token:     fmt.Sprintf("SOLAR-%s-%s", upper[:4], upper[4:8]),
		ExpiresAt: time.Now().UTC().Add(ttl),
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens[tok.Token] = &tok
	return tok, nil
}

// UpsertLocalHub ensures the primary Hub node is always visible in the cluster dashboard.
func (s *Store) UpsertLocalHub(hostname, address string, stats HardwareStats) {
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()

	const hubID = "hub-local"
	existing, ok := s.nodes[hubID]
	if !ok {
		s.nodes[hubID] = &Node{
			ID:       hubID,
			Hostname: hostname,
			Role:     RoleStorageHub,
			Address:  address,
			JoinedAt: now,
			LastSeen: now,
			Hardware: stats,
		}
	} else {
		existing.Hostname = hostname
		if address != "" {
			existing.Address = address
		}
		existing.LastSeen = now
		existing.Hardware = stats
	}
	_ = s.saveLocked()
}

// Join validates a single-use pairing token and registers a new worker node.
func (s *Store) Join(req JoinRequest) (JoinResponse, error) {
	tokenKey := strings.ToUpper(strings.TrimSpace(req.Token))
	hostname := strings.TrimSpace(req.Hostname)
	if hostname == "" {
		hostname = "solar-node"
	}
	role := req.Role
	if role == "" {
		role = RoleCompute
	}

	now := time.Now().UTC()

	s.mu.Lock()
	defer s.mu.Unlock()

	tok, ok := s.tokens[tokenKey]
	if !ok || tok.Used || now.After(tok.ExpiresAt) {
		return JoinResponse{}, ErrInvalidToken
	}

	nodeID, err := randomHex(6)
	if err != nil {
		return JoinResponse{}, err
	}
	authKey, err := randomHex(24)
	if err != nil {
		return JoinResponse{}, err
	}

	tok.Used = true
	id := "node-" + nodeID
	s.nodes[id] = &Node{
		ID:       id,
		Hostname: hostname,
		Role:     role,
		Address:  req.Address,
		AuthKey:  authKey,
		JoinedAt: now,
		LastSeen: now,
		Hardware: req.Hardware,
	}

	if err := s.saveLocked(); err != nil {
		return JoinResponse{}, err
	}

	return JoinResponse{
		NodeID:  id,
		AuthKey: authKey,
	}, nil
}

// Heartbeat updates a node's hardware telemetry and liveness timestamp.
func (s *Store) Heartbeat(req HeartbeatRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	n, ok := s.nodes[req.NodeID]
	if !ok {
		return ErrNodeNotFound
	}
	if subtle.ConstantTimeCompare([]byte(n.AuthKey), []byte(req.AuthKey)) != 1 {
		return ErrUnauthorized
	}

	n.LastSeen = time.Now().UTC()
	if req.Address != "" {
		n.Address = req.Address
	}
	n.Hardware = req.Hardware
	return s.saveLocked()
}

// ListNodes returns all known nodes sorted with the Hub first, computing live status.
func (s *Store) ListNodes(now time.Time) []Node {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]Node, 0, len(s.nodes))
	for _, n := range s.nodes {
		cp := *n
		cp.AuthKey = ""
		cp.Status = deriveStatus(now.Sub(n.LastSeen))
		out = append(out, cp)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].ID == "hub-local" {
			return true
		}
		if out[j].ID == "hub-local" {
			return false
		}
		return out[i].Hostname < out[j].Hostname
	})
	return out
}

func deriveStatus(age time.Duration) NodeStatus {
	switch {
	case age <= 30*time.Second:
		return StatusOnline
	case age <= 5*time.Minute:
		return StatusSleeping
	default:
		return StatusOffline
	}
}

func randomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (s *Store) load() error {
	data, err := os.ReadFile(s.statePath)
	if err != nil {
		return err
	}
	var ps persistedState
	if err := json.Unmarshal(data, &ps); err != nil {
		return err
	}
	for id, pn := range ps.Nodes {
		s.nodes[id] = &Node{
			ID:       pn.ID,
			Hostname: pn.Hostname,
			Role:     pn.Role,
			Address:  pn.Address,
			AuthKey:  pn.AuthKey,
			JoinedAt: pn.JoinedAt,
			LastSeen: pn.LastSeen,
			Hardware: pn.Hardware,
		}
	}
	return nil
}

func (s *Store) saveLocked() error {
	if s.statePath == "" {
		return nil
	}
	ps := persistedState{Nodes: make(map[string]persistedNode, len(s.nodes))}
	for id, n := range s.nodes {
		ps.Nodes[id] = persistedNode{
			ID:       n.ID,
			Hostname: n.Hostname,
			Role:     n.Role,
			Address:  n.Address,
			AuthKey:  n.AuthKey,
			JoinedAt: n.JoinedAt,
			LastSeen: n.LastSeen,
			Hardware: n.Hardware,
		}
	}
	data, err := json.MarshalIndent(ps, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.statePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.statePath)
}
