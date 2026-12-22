package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	defaultAutoSleepMinutes = 15
	defaultPollInterval     = 30 * time.Second
	maxStartupGracePeriod   = 5 * time.Minute
)

type idleConfig struct {
	idlePeriod   time.Duration
	gracePeriod  time.Duration
	pollInterval time.Duration
	orcaBin      string
	now          func() time.Time
	run          commandRunner
	hasSSH       func(context.Context) bool
	shutdown     func(context.Context) error
}

type idleMonitor struct {
	cfg          idleConfig
	startedAt    time.Time
	lastActiveAt time.Time
}

type agentListResponse struct {
	OK     bool `json:"ok"`
	Result struct {
		Agents []struct {
			State     string `json:"state"`
			UpdatedAt int64  `json:"updatedAt"`
		} `json:"agents"`
	} `json:"result"`
}

type terminalListResponse struct {
	OK     bool `json:"ok"`
	Result struct {
		Terminals []struct {
			LastOutputAt *int64 `json:"lastOutputAt"`
		} `json:"terminals"`
	} `json:"result"`
}

func parseAutoSleepMinutes(raw string) (time.Duration, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultAutoSleepMinutes * time.Minute, true
	}
	mins, err := strconv.Atoi(trimmed)
	if err != nil || mins < 0 {
		log.Printf("auto-sleep: invalid ORCA_AUTO_SLEEP_MINUTES=%q, using default %dm", raw, defaultAutoSleepMinutes)
		return defaultAutoSleepMinutes * time.Minute, true
	}
	if mins == 0 {
		return 0, false
	}
	return time.Duration(mins) * time.Minute, true
}

func defaultGracePeriod(idlePeriod time.Duration) time.Duration {
	if idlePeriod < maxStartupGracePeriod {
		return idlePeriod
	}
	return maxStartupGracePeriod
}

func newIdleMonitor(cfg idleConfig) *idleMonitor {
	if cfg.now == nil {
		cfg.now = time.Now
	}
	if cfg.pollInterval <= 0 {
		cfg.pollInterval = defaultPollInterval
	}
	if cfg.gracePeriod <= 0 {
		cfg.gracePeriod = defaultGracePeriod(cfg.idlePeriod)
	}
	if cfg.hasSSH == nil {
		cfg.hasSSH = defaultHasActiveSSH
	}
	started := cfg.now()
	return &idleMonitor{
		cfg:          cfg,
		startedAt:    started,
		lastActiveAt: started,
	}
}

func (m *idleMonitor) runLoop(ctx context.Context) {
	log.Printf("auto-sleep: enabled (idle=%s, grace=%s, poll=%s)", m.cfg.idlePeriod, m.cfg.gracePeriod, m.cfg.pollInterval)
	ticker := time.NewTicker(m.cfg.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if m.pollOnce(ctx) {
				return
			}
		}
	}
}

// pollOnce evaluates host activity and returns true if shutdown was triggered.
func (m *idleMonitor) pollOnce(ctx context.Context) bool {
	now := m.cfg.now()

	if m.cfg.hasSSH(ctx) {
		m.lastActiveAt = now
	}

	pollCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	agentOut, err := m.cfg.run(pollCtx, m.cfg.orcaBin, "agent", "list", "--json")
	if err != nil {
		log.Printf("auto-sleep: agent list failed: %v", err)
		return false
	}
	var agents agentListResponse
	if err := decodeCLIJSON(agentOut, &agents); err != nil || !agents.OK {
		log.Printf("auto-sleep: invalid agent list response (ok=%v, err=%v)", agents.OK, err)
		return false
	}
	for _, a := range agents.Result.Agents {
		if a.State == "working" {
			m.lastActiveAt = now
			break
		}
		if a.UpdatedAt > 0 {
			m.recordActivity(time.UnixMilli(a.UpdatedAt), now)
		}
	}

	termOut, err := m.cfg.run(pollCtx, m.cfg.orcaBin, "terminal", "list", "--json")
	if err != nil {
		log.Printf("auto-sleep: terminal list failed: %v", err)
		return false
	}
	var terms terminalListResponse
	if err := decodeCLIJSON(termOut, &terms); err != nil || !terms.OK {
		log.Printf("auto-sleep: invalid terminal list response (ok=%v, err=%v)", terms.OK, err)
		return false
	}
	for _, t := range terms.Result.Terminals {
		if t.LastOutputAt != nil && *t.LastOutputAt > 0 {
			m.recordActivity(time.UnixMilli(*t.LastOutputAt), now)
		}
	}

	if now.Sub(m.startedAt) < m.cfg.gracePeriod {
		return false
	}
	if now.Sub(m.lastActiveAt) >= m.cfg.idlePeriod {
		log.Printf("auto-sleep: idle for %s (threshold %s); stopping orca-ide", now.Sub(m.lastActiveAt).Round(time.Second), m.cfg.idlePeriod)
		if err := m.cfg.shutdown(ctx); err != nil {
			log.Printf("auto-sleep: shutdown failed: %v", err)
			return false
		}
		return true
	}
	return false
}

func (m *idleMonitor) recordActivity(t, now time.Time) {
	if t.After(now.Add(time.Minute)) {
		return
	}
	if t.After(m.lastActiveAt) {
		m.lastActiveAt = t
	}
}

func decodeCLIJSON(raw string, dst any) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return errors.New("empty output")
	}
	if err := json.Unmarshal([]byte(trimmed), dst); err == nil {
		return nil
	}
	start := strings.IndexByte(trimmed, '{')
	end := strings.LastIndexByte(trimmed, '}')
	if start >= 0 && end > start {
		return json.Unmarshal([]byte(trimmed[start:end+1]), dst)
	}
	return errors.New("no JSON object found")
}

func defaultShutdown(ppid int) error {
	if ppid <= 1 {
		return fmt.Errorf("refusing to signal PID %d", ppid)
	}
	proc, err := os.FindProcess(ppid)
	if err != nil {
		return err
	}
	return proc.Signal(syscall.SIGTERM)
}

func defaultHasActiveSSH(ctx context.Context) bool {
	whoCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(whoCtx, "who").Output(); err == nil && len(bytes.TrimSpace(out)) > 0 {
		return true
	}
	return hasNonOrcaTTYShell("/proc")
}

type procStat struct {
	comm  string
	ppid  int
	ttyNr int
}

func hasNonOrcaTTYShell(procRoot string) bool {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return false
	}
	procs := make(map[int]procStat)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		data, err := os.ReadFile(filepath.Join(procRoot, entry.Name(), "stat"))
		if err != nil {
			continue
		}
		if st, ok := parseProcStat(string(data)); ok {
			procs[pid] = st
		}
	}

	for pid, st := range procs {
		if st.comm == "sshd" && st.ppid > 1 {
			return true
		}
		if st.ttyNr == 0 || !isInteractiveShellComm(st.comm) {
			continue
		}
		if !hasOrcaAncestor(pid, procs) {
			return true
		}
	}
	return false
}

func parseProcStat(raw string) (procStat, bool) {
	openParen := strings.IndexByte(raw, '(')
	closeParen := strings.LastIndexByte(raw, ')')
	if openParen < 0 || closeParen <= openParen+1 || closeParen+2 >= len(raw) {
		return procStat{}, false
	}
	comm := raw[openParen+1 : closeParen]
	fields := strings.Fields(raw[closeParen+2:])
	// fields[0]=state, fields[1]=ppid, fields[2]=pgrp, fields[3]=session, fields[4]=tty_nr
	if len(fields) < 5 {
		return procStat{}, false
	}
	ppid, err1 := strconv.Atoi(fields[1])
	ttyNr, err2 := strconv.Atoi(fields[4])
	if err1 != nil || err2 != nil {
		return procStat{}, false
	}
	return procStat{comm: comm, ppid: ppid, ttyNr: ttyNr}, true
}

func isInteractiveShellComm(comm string) bool {
	switch comm {
	case "sh", "bash", "zsh", "fish", "ash", "dash":
		return true
	default:
		return false
	}
}

func hasOrcaAncestor(pid int, procs map[int]procStat) bool {
	seen := make(map[int]bool)
	cur := pid
	for cur > 1 && !seen[cur] {
		seen[cur] = true
		st, ok := procs[cur]
		if !ok {
			break
		}
		if st.comm == "orca-ide" || st.comm == "node" || strings.HasPrefix(st.comm, "orcad") {
			return true
		}
		cur = st.ppid
	}
	return false
}
