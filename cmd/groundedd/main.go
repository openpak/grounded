// Command groundedd serves Grounded's Shared Worlds (SharedSaveAPI) and
// Community Playgrounds (UserMapSaveAPI) HTTP APIs for OpenPak.
//
// Host-based dispatch behind nx-baas / TLS termination:
//   - as-maine-sharedsave-prod.azurewebsites.net  -> SharedSaveAPI
//   - as-maine-playground-prod.azurewebsites.net  -> UserMapSaveAPI
//
// Authentication validates Grounded's XBL3.0 XSTS Authorization header against
// openpak/xbl's POST /internal/v1/xsts/verify endpoint.
package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	emit "github.com/openpak/rewards-emit"
)

type Config struct {
	Addr            string
	HealthAddr      string
	DatabaseURL     string
	StorageDir      string
	XBLInternalURL  string
	XBLInternalKey  string
	AccountEraseKey string
	HostLockTTL     time.Duration
}

func configFromEnv() Config {
	ttl := defaultHostLockTTL
	if raw := strings.TrimSpace(os.Getenv("GROUNDED_HOST_LOCK_TTL")); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			ttl = d
		}
	}
	return Config{
		Addr:            envOr("GROUNDED_ADDR", ":23580"),
		HealthAddr:      envOr("GROUNDED_HEALTH_ADDR", ":23581"),
		DatabaseURL:     strings.TrimSpace(os.Getenv("GROUNDED_DATABASE_URL")),
		StorageDir:      envOr("GROUNDED_STORAGE_DIR", "./data"),
		XBLInternalURL:  envOr("XBL_INTERNAL_URL", "http://openpak-xbl:23513"),
		XBLInternalKey:  firstNonEmpty(os.Getenv("XBL_INTERNAL_KEY"), os.Getenv("OPENPAK_INTERNAL_KEY")),
		AccountEraseKey: firstNonEmpty(os.Getenv("ACCOUNT_ERASE_KEY"), os.Getenv("XBL_INTERNAL_KEY")),
		HostLockTTL:     ttl,
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

type server struct {
	store           Store
	blobs           *blobStore
	xbl             XBLVerifier
	rewards         rewardsSink
	accountEraseKey string
	now             func() time.Time
}

func newServer(store Store, blobs *blobStore, xbl XBLVerifier, eraseKey string) *server {
	return &server{
		store:           store,
		blobs:           blobs,
		xbl:             xbl,
		accountEraseKey: strings.TrimSpace(eraseKey),
		now:             time.Now,
	}
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if isPlaygroundsRequest(r) {
		s.handlePlaygrounds(w, r)
		return
	}
	s.handleSharedSave(w, r)
}

func isPlaygroundsRequest(r *http.Request) bool {
	if svc := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Grounded-Service"))); svc != "" {
		return svc == "playgrounds" || svc == "playground"
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSpace(host))
	if strings.Contains(host, "playground") {
		return true
	}
	if strings.Contains(host, "sharedsave") {
		return false
	}
	path := strings.ToLower(r.URL.Path)
	return strings.HasPrefix(path, "/playgrounds")
}

func (s *server) authenticate(w http.ResponseWriter, r *http.Request) (SaveUser, bool) {
	authHeader := r.Header.Get("Authorization")
	if strings.TrimSpace(authHeader) == "" {
		writeError(w, http.StatusUnauthorized, "missing Authorization header")
		return SaveUser{}, false
	}
	id, err := s.xbl.Verify(r.Context(), authHeader)
	if err != nil {
		switch {
		case errors.Is(err, errXBLMissing):
			writeError(w, http.StatusUnauthorized, "missing Authorization header")
		case errors.Is(err, errXBLInvalid):
			// HTTP 440 triggers Grounded's built-in silent XSTS token renewal & retry.
			writeError(w, 440, "xsts token invalid or expired")
		case errors.Is(err, errXBLLocked):
			writeError(w, http.StatusForbidden, "account unavailable")
		default:
			log.Printf("[grounded] xbl verify failed: %v", err)
			writeError(w, http.StatusBadGateway, "authentication service unavailable")
		}
		return SaveUser{}, false
	}
	user, err := s.store.UpsertUser(r.Context(), id)
	if err != nil {
		log.Printf("[grounded] upsert user xuid=%s failed: %v", id.XUID, err)
		writeError(w, http.StatusInternalServerError, "failed to load user")
		return SaveUser{}, false
	}
	return user, true
}

func (s *server) healthHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := s.store.Ping(ctx); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{
				"status":  "unhealthy",
				"service": "groundedd",
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{
			"status":  "ok",
			"service": "groundedd",
		})
	})
	mux.HandleFunc("/internal/accounts/", s.handleAccountErase)
	return mux
}

func (s *server) handleAccountErase(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.accountEraseKey == "" {
		writeError(w, http.StatusServiceUnavailable, "erasure key not configured")
		return
	}
	provided := strings.TrimSpace(r.Header.Get("X-Internal-Key"))
	if provided == "" {
		if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(auth, "Bearer ") {
			provided = strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
		}
	}
	if subtle.ConstantTimeCompare([]byte(provided), []byte(s.accountEraseKey)) != 1 {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	// Path: /internal/accounts/<account_id>/data
	trimmed := strings.TrimPrefix(r.URL.Path, "/internal/accounts/")
	accountID := strings.TrimSuffix(trimmed, "/data")
	accountID = strings.TrimSpace(accountID)
	if accountID == "" || strings.Contains(accountID, "/") || !strings.HasSuffix(trimmed, "/data") {
		writeError(w, http.StatusBadRequest, "invalid account path")
		return
	}
	sharedIDs, pgIDs, err := s.store.EraseAccount(r.Context(), accountID)
	if err != nil {
		log.Printf("[grounded] erase account=%s failed: %v", accountID, err)
		writeError(w, http.StatusInternalServerError, "erasure failed")
		return
	}
	for _, id := range sharedIDs {
		_ = s.blobs.DeleteContainer("shared", id)
	}
	for _, id := range pgIDs {
		_ = s.blobs.DeleteContainer("playgrounds", id)
	}
	log.Printf("[grounded] erased account=%s shared=%d playgrounds=%d", accountID, len(sharedIDs), len(pgIDs))
	writeJSON(w, http.StatusOK, map[string]any{
		"status":             "ok",
		"deletedSharedSaves": len(sharedIDs),
		"deletedPlaygrounds": len(pgIDs),
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{
		"status":  "error",
		"message": msg,
	})
}

func writeStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, errForbidden):
		writeError(w, http.StatusForbidden, "forbidden")
	case errors.Is(err, errConflict):
		writeError(w, http.StatusConflict, "save is currently hosted by another player")
	case errors.Is(err, errSlotLimit):
		writeError(w, http.StatusConflict, "slot limit reached")
	case errors.Is(err, errInvalidInput):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		log.Printf("[grounded] store error: %v", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func main() {
	cfg := configFromEnv()
	ctx := context.Background()

	blobs, err := newBlobStore(cfg.StorageDir)
	if err != nil {
		log.Fatalf("[grounded] blob store init: %v", err)
	}

	var store Store
	if cfg.DatabaseURL != "" {
		pg, err := openPGStore(ctx, cfg.DatabaseURL, cfg.HostLockTTL)
		if err != nil {
			log.Fatalf("[grounded] postgres init: %v", err)
		}
		store = pg
		log.Printf("[grounded] connected to postgres")
	} else {
		store = newMemStore(cfg.HostLockTTL)
		log.Printf("[grounded] GROUNDED_DATABASE_URL unset; using in-memory metadata store")
	}
	defer store.Close()

	xbl := newXBLVerifier(cfg.XBLInternalURL, cfg.XBLInternalKey)
	srv := newServer(store, blobs, xbl, cfg.AccountEraseKey)
	rw := emit.FromEnv("grounded")
	if rw.Enabled() {
		srv.rewards = rw
		log.Printf("[grounded] rewards event emitter enabled")
	}

	healthHTTP := &http.Server{
		Addr:              cfg.HealthAddr,
		Handler:           srv.healthHandler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	apiHTTP := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv,
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       5 * time.Minute,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		log.Printf("[grounded] health/internal on %s", cfg.HealthAddr)
		if err := healthHTTP.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("[grounded] health server: %v", err)
		}
	}()

	go func() {
		log.Printf("[grounded] serving SharedSaveAPI + UserMapSaveAPI on %s (storage=%q)", cfg.Addr, cfg.StorageDir)
		if err := apiHTTP.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("[grounded] api server: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
	log.Printf("[grounded] shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = apiHTTP.Shutdown(shutdownCtx)
	_ = healthHTTP.Shutdown(shutdownCtx)
	if rw.Enabled() {
		rw.Close(shutdownCtx)
	}
}
