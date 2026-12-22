// Command orca-host-helper serves private 6PN endpoints for Orca Relay status and Orca Pairing.
package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

const defaultAddr = "[::]:7070"

type commandRunner func(ctx context.Context, name string, args ...string) (string, error)

func execRunner(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	return string(out), err
}

func main() {
	token := strings.TrimSpace(os.Getenv("ORCA_HOST_HELPER_TOKEN"))
	if token == "" {
		log.Fatal("ORCA_HOST_HELPER_TOKEN is required")
	}
	addr := strings.TrimSpace(os.Getenv("ORCA_HOST_HELPER_ADDR"))
	if addr == "" {
		addr = defaultAddr
	}
	orcaBin := strings.TrimSpace(os.Getenv("ORCA_BIN"))
	if orcaBin == "" {
		orcaBin = "orca-ide"
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if idlePeriod, enabled := parseAutoSleepMinutes(os.Getenv("ORCA_AUTO_SLEEP_MINUTES")); enabled {
		ppid := os.Getppid()
		mon := newIdleMonitor(idleConfig{
			idlePeriod: idlePeriod,
			orcaBin:    orcaBin,
			run:        execRunner,
			shutdown: func(context.Context) error {
				return defaultShutdown(ppid)
			},
		})
		go mon.runLoop(ctx)
	} else {
		log.Printf("auto-sleep: disabled (ORCA_AUTO_SLEEP_MINUTES=0)")
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           newHandler(token, orcaBin, execRunner),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	log.Printf("orca-host-helper listening on %s", addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("orca-host-helper stopped: %v", err)
	}
}

func newHandler(token, orcaBin string, run commandRunner) http.Handler {
	expectedSum := sha256.Sum256([]byte(token))

	mux := http.NewServeMux()
	mux.HandleFunc("/relay/status", withBearer(expectedSum, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()

		_, err := run(ctx, orcaBin, "auth", "status", "--json")
		writeJSON(w, http.StatusOK, map[string]bool{"signed_in": err == nil})
	}))

	mux.HandleFunc("/pair/mobile", withBearer(expectedSum, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()

		out, err := run(ctx, orcaBin, "pair", "--mobile", "--relay", "--json")
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to create orca pairing offer"})
			return
		}
		pairingURL := extractPairingURL(out)
		if pairingURL == "" {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "missing pairing url in orca output"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"pairing_url": pairingURL})
	}))

	return mux
}

func withBearer(expectedSum [32]byte, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scheme, tok, ok := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(tok) == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		gotSum := sha256.Sum256([]byte(strings.TrimSpace(tok)))
		if subtle.ConstantTimeCompare(gotSum[:], expectedSum[:]) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next(w, r)
	}
}

func extractPairingURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		start := strings.IndexByte(trimmed, '{')
		end := strings.LastIndexByte(trimmed, '}')
		if start >= 0 && end > start {
			if subErr := json.Unmarshal([]byte(trimmed[start:end+1]), &parsed); subErr != nil {
				return ""
			}
		} else {
			return ""
		}
	}
	return findPairingURL(parsed)
}

func findPairingURL(m map[string]any) string {
	for _, key := range []string{"pairingUrl", "pairing_url", "url", "deepLink", "link"} {
		if val, ok := m[key].(string); ok && strings.TrimSpace(val) != "" {
			return strings.TrimSpace(val)
		}
	}
	for _, nestedKey := range []string{"result", "data"} {
		if nested, ok := m[nestedKey].(map[string]any); ok {
			if found := findPairingURL(nested); found != "" {
				return found
			}
		}
	}
	return ""
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}
