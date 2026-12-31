//go:build linux

package telemetry

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"time"
)

var (
	prevTotalCPU uint64
	prevIdleCPU  uint64
	hasPrevCPU   bool

	prevNetRx  uint64
	prevNetTx  uint64
	prevNetTS  time.Time
	hasPrevNet bool
)

func collectOSSample() Sample {
	var s Sample

	// 1. Real Linux CPU % from /proc/stat
	if raw, err := os.ReadFile("/proc/stat"); err == nil {
		if firstLine, _, ok := strings.Cut(string(raw), "\n"); ok && strings.HasPrefix(firstLine, "cpu ") {
			fields := strings.Fields(firstLine)[1:]
			var total, idle uint64
			for i, f := range fields {
				v, _ := strconv.ParseUint(f, 10, 64)
				total += v
				if i == 3 || i == 4 { // idle + iowait
					idle += v
				}
			}
			if hasPrevCPU && total > prevTotalCPU {
				dt := float64(total - prevTotalCPU)
				di := float64(idle - prevIdleCPU)
				pct := ((dt - di) / dt) * 100.0
				if pct < 0 {
					pct = 0
				}
				if pct > 100 {
					pct = 100
				}
				s.CPUPercent = pct
			}
			prevTotalCPU, prevIdleCPU, hasPrevCPU = total, idle, true
		}
	}

	// 2. Real Linux Memory from /proc/meminfo
	if f, err := os.Open("/proc/meminfo"); err == nil {
		var totalKB, availKB uint64
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) < 2 {
				continue
			}
			v, _ := strconv.ParseUint(fields[1], 10, 64)
			switch fields[0] {
			case "MemTotal:":
				totalKB = v
			case "MemAvailable:":
				availKB = v
			}
		}
		_ = f.Close()
		s.MemTotalMB = totalKB / 1024
		if totalKB >= availKB {
			s.MemUsedMB = (totalKB - availKB) / 1024
		}
	}

	// 3. Real Linux Network RX/TX KB/s from /proc/net/dev (excluding loopback)
	if f, err := os.Open("/proc/net/dev"); err == nil {
		var rx, tx uint64
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			iface, rest, ok := strings.Cut(line, ":")
			if !ok || strings.TrimSpace(iface) == "lo" {
				continue
			}
			cols := strings.Fields(rest)
			if len(cols) >= 9 {
				r, _ := strconv.ParseUint(cols[0], 10, 64)
				t, _ := strconv.ParseUint(cols[8], 10, 64)
				rx += r
				tx += t
			}
		}
		_ = f.Close()
		now := time.Now()
		if hasPrevNet {
			secs := now.Sub(prevNetTS).Seconds()
			if secs > 0 && rx >= prevNetRx && tx >= prevNetTx {
				s.NetRxKBps = float64(rx-prevNetRx) / 1024.0 / secs
				s.NetTxKBps = float64(tx-prevNetTx) / 1024.0 / secs
			}
		}
		prevNetRx, prevNetTx, prevNetTS, hasPrevNet = rx, tx, now, true
	}

	return s
}

func readHostUptimeSeconds() uint64 {
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return 0
	}
	f, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || f < 0 {
		return 0
	}
	return uint64(f)
}
