package cluster

import (
	"path/filepath"
	"testing"
	"time"
)

func TestTokenCreateAndJoin(t *testing.T) {
	store, err := NewStore("")
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	tok, err := store.CreateToken(5 * time.Minute)
	if err != nil {
		t.Fatalf("CreateToken failed: %v", err)
	}

	resp, err := store.Join(JoinRequest{
		Token:    tok.Token,
		Hostname: "solar-ai-pc",
		Role:     RoleAICompute,
		Hardware: HardwareStats{
			OS:       "linux",
			Arch:     "amd64",
			CPUCores: 16,
			GPUs:     []GPUInfo{{Name: "RTX 4080", Vendor: "NVIDIA"}},
		},
	})
	if err != nil {
		t.Fatalf("Join failed: %v", err)
	}
	if resp.NodeID == "" || resp.AuthKey == "" {
		t.Fatalf("expected non-empty node credentials")
	}

	// Single-use token must fail on reuse.
	if _, err := store.Join(JoinRequest{Token: tok.Token, Hostname: "rogue"}); err != ErrInvalidToken {
		t.Fatalf("expected ErrInvalidToken on token reuse, got %v", err)
	}

	nodes := store.ListNodes(time.Now().UTC())
	if len(nodes) != 1 || nodes[0].Hostname != "solar-ai-pc" || nodes[0].Status != StatusOnline {
		t.Fatalf("unexpected node list: %+v", nodes)
	}
}

func TestHeartbeatStatusAndPersistence(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "cluster-state.json")
	store, err := NewStore(stateFile)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	tok, err := store.CreateToken(5 * time.Minute)
	if err != nil {
		t.Fatalf("CreateToken failed: %v", err)
	}
	joined, err := store.Join(JoinRequest{
		Token:    tok.Token,
		Hostname: "laptop-edge",
		Role:     RoleEdge,
	})
	if err != nil {
		t.Fatalf("Join failed: %v", err)
	}

	if err := store.Heartbeat(HeartbeatRequest{
		NodeID:  joined.NodeID,
		AuthKey: "wrong-key",
	}); err != ErrUnauthorized {
		t.Fatalf("expected ErrUnauthorized, got %v", err)
	}

	if err := store.Heartbeat(HeartbeatRequest{
		NodeID:  joined.NodeID,
		AuthKey: joined.AuthKey,
		Hardware: HardwareStats{
			CPUCores:      8,
			MemoryTotalMB: 16384,
		},
	}); err != nil {
		t.Fatalf("valid Heartbeat failed: %v", err)
	}

	// Verify graceful status transitions as time elapses.
	futureSleep := store.ListNodes(time.Now().UTC().Add(2 * time.Minute))
	if futureSleep[0].Status != StatusSleeping {
		t.Fatalf("expected StatusSleeping, got %s", futureSleep[0].Status)
	}
	futureOffline := store.ListNodes(time.Now().UTC().Add(10 * time.Minute))
	if futureOffline[0].Status != StatusOffline {
		t.Fatalf("expected StatusOffline, got %s", futureOffline[0].Status)
	}

	// Verify reload from disk keeps paired node and credentials intact.
	reloaded, err := NewStore(stateFile)
	if err != nil {
		t.Fatalf("reload NewStore failed: %v", err)
	}
	if err := reloaded.Heartbeat(HeartbeatRequest{
		NodeID:  joined.NodeID,
		AuthKey: joined.AuthKey,
	}); err != nil {
		t.Fatalf("heartbeat after reload failed: %v", err)
	}
}
