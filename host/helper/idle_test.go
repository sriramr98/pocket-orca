package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseAutoSleepMinutes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		raw     string
		wantDur time.Duration
		wantOn  bool
	}{
		{"", 15 * time.Minute, true},
		{"  ", 15 * time.Minute, true},
		{"15", 15 * time.Minute, true},
		{"30", 30 * time.Minute, true},
		{"0", 0, false},
		{"-1", 15 * time.Minute, true},
		{"not-a-number", 15 * time.Minute, true},
	}

	for _, tc := range tests {
		gotDur, gotOn := parseAutoSleepMinutes(tc.raw)
		if gotDur != tc.wantDur || gotOn != tc.wantOn {
			t.Errorf("parseAutoSleepMinutes(%q) = (%v, %v), want (%v, %v)", tc.raw, gotDur, gotOn, tc.wantDur, tc.wantOn)
		}
	}
}

func TestIdleMonitorRespectsGracePeriodAndSleepsWhenIdle(t *testing.T) {
	t.Parallel()

	now := time.Unix(1_700_000_000, 0)
	shutdownCalls := 0
	mon := newIdleMonitor(idleConfig{
		idlePeriod:  15 * time.Minute,
		gracePeriod: 5 * time.Minute,
		orcaBin:     "orca-ide",
		now:         func() time.Time { return now },
		hasSSH:      func(context.Context) bool { return false },
		run: func(_ context.Context, _ string, args ...string) (string, error) {
			if len(args) > 0 && args[0] == "agent" {
				return `{"ok":true,"result":{"agents":[]}}`, nil
			}
			return `{"ok":true,"result":{"terminals":[]}}`, nil
		},
		shutdown: func(context.Context) error {
			shutdownCalls++
			return nil
		},
	})

	// Inside grace period.
	now = now.Add(4 * time.Minute)
	if mon.pollOnce(context.Background()) {
		t.Fatal("expected no shutdown during grace period")
	}

	// Past grace period, before idle threshold.
	now = now.Add(10 * time.Minute) // 14m total
	if mon.pollOnce(context.Background()) {
		t.Fatal("expected no shutdown before 15m idle period")
	}

	// At 15m idle threshold.
	now = now.Add(1 * time.Minute) // 15m total
	if !mon.pollOnce(context.Background()) {
		t.Fatal("expected shutdown at 15m idle threshold")
	}
	if shutdownCalls != 1 {
		t.Fatalf("shutdownCalls = %d, want 1", shutdownCalls)
	}
}

func TestIdleMonitorAgentStates(t *testing.T) {
	t.Parallel()

	base := time.Unix(1_700_000_000, 0)
	now := base
	agentState := "working"
	agentUpdatedAt := base.UnixMilli()
	shutdownCalls := 0

	mon := newIdleMonitor(idleConfig{
		idlePeriod:  15 * time.Minute,
		gracePeriod: 5 * time.Minute,
		orcaBin:     "orca-ide",
		now:         func() time.Time { return now },
		hasSSH:      func(context.Context) bool { return false },
		run: func(_ context.Context, _ string, args ...string) (string, error) {
			if len(args) > 0 && args[0] == "agent" {
				return fmt.Sprintf(`{"ok":true,"result":{"agents":[{"state":%q,"updatedAt":%d}]}}`, agentState, agentUpdatedAt), nil
			}
			return `{"ok":true,"result":{"terminals":[]}}`, nil
		},
		shutdown: func(context.Context) error {
			shutdownCalls++
			return nil
		},
	})

	// Working agent keeps host awake past 15m.
	now = base.Add(20 * time.Minute)
	if mon.pollOnce(context.Background()) {
		t.Fatal("working agent must keep host awake")
	}

	// Agent transitions to waiting for user input at +20m; host stays awake for 15m after +20m.
	agentState = "waiting"
	agentUpdatedAt = now.UnixMilli()
	now = base.Add(34 * time.Minute)
	if mon.pollOnce(context.Background()) {
		t.Fatal("expected host to stay awake within 15m of waiting transition")
	}

	// At +35m (15m after waiting transition), host sleeps.
	now = base.Add(35 * time.Minute)
	if !mon.pollOnce(context.Background()) {
		t.Fatal("expected host to sleep 15m after agent became waiting")
	}
	if shutdownCalls != 1 {
		t.Fatalf("shutdownCalls = %d, want 1", shutdownCalls)
	}
}

func TestIdleMonitorBlockedAndDoneDoNotKeepAwake(t *testing.T) {
	t.Parallel()

	base := time.Unix(1_700_000_000, 0)
	now := base.Add(20 * time.Minute)
	oldUpdatedAt := base.UnixMilli()

	for _, state := range []string{"blocked", "waiting", "done"} {
		shutdownCalls := 0
		mon := newIdleMonitor(idleConfig{
			idlePeriod:  15 * time.Minute,
			gracePeriod: 5 * time.Minute,
			orcaBin:     "orca-ide",
			now:         func() time.Time { return now },
			hasSSH:      func(context.Context) bool { return false },
			run: func(_ context.Context, _ string, args ...string) (string, error) {
				if len(args) > 0 && args[0] == "agent" {
					return fmt.Sprintf(`{"ok":true,"result":{"agents":[{"state":%q,"updatedAt":%d}]}}`, state, oldUpdatedAt), nil
				}
				return `{"ok":true,"result":{"terminals":[]}}`, nil
			},
			shutdown: func(context.Context) error {
				shutdownCalls++
				return nil
			},
		})
		mon.startedAt = base
		mon.lastActiveAt = base

		if !mon.pollOnce(context.Background()) || shutdownCalls != 1 {
			t.Fatalf("state %q with stale updatedAt should allow sleep", state)
		}
	}
}

func TestIdleMonitorTerminalOutputAndSSH(t *testing.T) {
	t.Parallel()

	base := time.Unix(1_700_000_000, 0)
	now := base.Add(20 * time.Minute)
	recentOutput := now.Add(-2 * time.Minute).UnixMilli()
	sshActive := false

	mon := newIdleMonitor(idleConfig{
		idlePeriod:  15 * time.Minute,
		gracePeriod: 5 * time.Minute,
		orcaBin:     "orca-ide",
		now:         func() time.Time { return now },
		hasSSH:      func(context.Context) bool { return sshActive },
		run: func(_ context.Context, _ string, args ...string) (string, error) {
			if len(args) > 0 && args[0] == "agent" {
				return `{"ok":true,"result":{"agents":[]}}`, nil
			}
			return fmt.Sprintf(`{"ok":true,"result":{"terminals":[{"lastOutputAt":null},{"lastOutputAt":%d}]}}`, recentOutput), nil
		},
		shutdown: func(context.Context) error {
			t.Fatal("shutdown should not be called while terminal has recent output")
			return nil
		},
	})
	mon.startedAt = base
	mon.lastActiveAt = base

	if mon.pollOnce(context.Background()) {
		t.Fatal("recent terminal output must keep host awake")
	}

	// Now terminal output is old, but SSH is active.
	recentOutput = base.UnixMilli()
	sshActive = true
	now = base.Add(40 * time.Minute)
	if mon.pollOnce(context.Background()) {
		t.Fatal("active SSH session must keep host awake")
	}
}

func TestIdleMonitorFailSafeOnCLIError(t *testing.T) {
	t.Parallel()

	base := time.Unix(1_700_000_000, 0)
	now := base.Add(30 * time.Minute)
	mon := newIdleMonitor(idleConfig{
		idlePeriod:  15 * time.Minute,
		gracePeriod: 5 * time.Minute,
		orcaBin:     "orca-ide",
		now:         func() time.Time { return now },
		hasSSH:      func(context.Context) bool { return false },
		run: func(_ context.Context, _ string, _ ...string) (string, error) {
			return "", errors.New("socket unavailable")
		},
		shutdown: func(context.Context) error {
			t.Fatal("shutdown must not run when CLI fails")
			return nil
		},
	})
	mon.startedAt = base
	mon.lastActiveAt = base

	if mon.pollOnce(context.Background()) {
		t.Fatal("expected pollOnce to return false on CLI error")
	}
}

func TestHasNonOrcaTTYShell(t *testing.T) {
	t.Parallel()

	procRoot := t.TempDir()
	writeStat := func(pid int, comm string, ppid int, ttyNr int) {
		dir := filepath.Join(procRoot, fmt.Sprintf("%d", pid))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		stat := fmt.Sprintf("%d (%s) S %d 1 1 %d 0 0 0 0 0 0 0 0 0 20 0 1 0 100 0 0\n", pid, comm, ppid, ttyNr)
		if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Orca-owned terminal: tini(1) -> orca-ide(10) -> node(20) -> bash(30, tty=34816).
	writeStat(1, "tini", 0, 0)
	writeStat(10, "orca-ide", 1, 0)
	writeStat(20, "node", 10, 0)
	writeStat(30, "bash", 20, 34816)

	if hasNonOrcaTTYShell(procRoot) {
		t.Fatal("orca-owned PTY must not be treated as an SSH session")
	}

	// External SSH shell: hallpass(50) -> bash(60, tty=34817).
	writeStat(50, "hallpass", 0, 0)
	writeStat(60, "bash", 50, 34817)

	if !hasNonOrcaTTYShell(procRoot) {
		t.Fatal("non-Orca TTY shell must be detected as an active SSH session")
	}
}
