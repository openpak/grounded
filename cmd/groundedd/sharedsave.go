package main

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	apiVersion         = "1.0.0.0"
	maxUploadBytes     = 128 << 20 // 128 MiB per multipart upload
	maxSingleFileBytes = 64 << 20  // 64 MiB per file part
)

func (s *server) handleSharedSave(w http.ResponseWriter, r *http.Request) {
	path := strings.ToLower(strings.TrimRight(r.URL.Path, "/"))
	if path == "" {
		path = "/"
	}

	// Unauthenticated config check.
	if r.Method == http.MethodGet && path == "/config" {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":     "ok",
			"apiStatus":  0,
			"apiVersion": apiVersion,
		})
		return
	}

	user, ok := s.authenticate(w, r)
	if !ok {
		return
	}

	switch {
	case r.Method == http.MethodGet && path == "/token":
		writeJSON(w, http.StatusOK, map[string]any{
			"status":        "ok",
			"expiresAtUnix": s.now().Add(6 * time.Hour).Unix(),
			"user":          user,
			"saveLimits": SaveLimits{
				OwnedSlots:  defaultSharedOwnedSlots,
				MemberSlots: defaultSharedMemberSlots,
			},
		})

	case r.Method == http.MethodGet && path == "/users":
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "ok",
			"user":   user,
		})

	case r.Method == http.MethodGet && path == "/saves":
		saves, err := s.store.ListSharedSaves(r.Context(), user.ID)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "ok",
			"saves":  saves,
		})

	case r.Method == http.MethodPost && path == "/saves":
		var req struct {
			Name string `json:"name"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		save, err := s.store.CreateSharedSave(r.Context(), user, req.Name)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		log.Printf("[grounded][shared] created save=%s owner=%s name=%q", save.ID, user.XUID, save.Name)
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "ok",
			"save":   save,
		})

	case r.Method == http.MethodDelete && path == "/saves":
		var req struct {
			SaveID string `json:"saveId"`
		}
		if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.SaveID) == "" {
			writeError(w, http.StatusBadRequest, "saveId is required")
			return
		}
		if err := s.store.DeleteSharedSave(r.Context(), req.SaveID, user.ID); err != nil {
			writeStoreError(w, err)
			return
		}
		_ = s.blobs.DeleteContainer("shared", req.SaveID)
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "ok",
			"saveId": req.SaveID,
		})

	case r.Method == http.MethodDelete && path == "/saves/owned":
		ids, err := s.store.DeleteOwnedSharedSaves(r.Context(), user.ID)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		for _, id := range ids {
			_ = s.blobs.DeleteContainer("shared", id)
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})

	case r.Method == http.MethodPost && path == "/saves/start":
		var req struct {
			SaveID string `json:"saveId"`
		}
		if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.SaveID) == "" {
			writeError(w, http.StatusBadRequest, "saveId is required")
			return
		}
		save, err := s.store.StartSharedSaveHost(r.Context(), req.SaveID, user.ID)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		log.Printf("[grounded][shared] host start save=%s host=%s", save.ID, user.XUID)
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "ok",
			"save":   save,
		})

	case r.Method == http.MethodPost && path == "/saves/heartbeat":
		var req struct {
			SaveID string `json:"saveId"`
		}
		if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.SaveID) == "" {
			writeError(w, http.StatusBadRequest, "saveId is required")
			return
		}
		if err := s.store.HeartbeatSharedSaveHost(r.Context(), req.SaveID, user.ID); err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})

	case r.Method == http.MethodPost && path == "/saves/stop":
		var req struct {
			SaveID string `json:"saveId"`
		}
		if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.SaveID) == "" {
			writeError(w, http.StatusBadRequest, "saveId is required")
			return
		}
		if err := s.store.StopSharedSaveHost(r.Context(), req.SaveID, user.ID); err != nil {
			writeStoreError(w, err)
			return
		}
		log.Printf("[grounded][shared] host stop save=%s user=%s", req.SaveID, user.XUID)
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "ok",
			"saveId": req.SaveID,
		})

	case r.Method == http.MethodPost && path == "/saves/users":
		var req struct {
			AuthorizeXUID string `json:"authorizeXuid"`
			AuthorizeName string `json:"authorizeName"`
			SaveID        string `json:"saveId"`
		}
		if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.SaveID) == "" || strings.TrimSpace(req.AuthorizeXUID) == "" {
			writeError(w, http.StatusBadRequest, "saveId and authorizeXuid are required")
			return
		}
		added, save, err := s.store.AuthorizeSharedSaveUser(r.Context(), req.SaveID, user.ID, req.AuthorizeXUID, req.AuthorizeName)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if added.ID != "" && added.ID != user.ID {
			s.emitSharedWorldShared(user.AccountID, req.SaveID, added.ID)
		}
		displayName := req.AuthorizeName
		if strings.TrimSpace(displayName) == "" {
			displayName = added.Name
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":      "ok",
			"userID":      added.ID,
			"displayName": displayName,
			"save":        save,
		})

	case r.Method == http.MethodDelete && path == "/saves/users":
		var req struct {
			DeauthorizeXUID string `json:"deauthorizeXuid"`
			SaveID          string `json:"saveId"`
		}
		if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.SaveID) == "" || strings.TrimSpace(req.DeauthorizeXUID) == "" {
			writeError(w, http.StatusBadRequest, "saveId and deauthorizeXuid are required")
			return
		}
		removed, save, err := s.store.DeauthorizeSharedSaveUser(r.Context(), req.SaveID, user.ID, req.DeauthorizeXUID)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":      "ok",
			"userID":      removed.ID,
			"displayName": removed.Name,
			"save":        save,
		})

	case r.Method == http.MethodDelete && path == "/saves/users/self":
		var req struct {
			SaveID string `json:"saveId"`
		}
		if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.SaveID) == "" {
			writeError(w, http.StatusBadRequest, "saveId is required")
			return
		}
		save, err := s.store.LeaveSharedSave(r.Context(), req.SaveID, user.ID)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "ok",
			"save":   save,
		})

	case r.Method == http.MethodPost && path == "/storage":
		s.handleSharedStorageUpload(w, r, user)

	case r.Method == http.MethodGet && path == "/storage/headers":
		saves, err := s.store.ListSharedSaves(r.Context(), user.ID)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		containers := make([]SharedSaveContainer, 0, len(saves))
		for _, sv := range saves {
			files, err := s.blobs.ReadContainer("shared", sv.ID, true)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "storage read error")
				return
			}
			if len(files) == 0 {
				continue
			}
			containers = append(containers, SharedSaveContainer{
				ID:    sv.ID,
				Files: files,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":     "ok",
			"containers": containers,
		})

	case r.Method == http.MethodGet && path == "/storage/saves":
		ids := splitCSV(r.URL.Query().Get("ids"))
		containers := make([]SharedSaveContainer, 0, len(ids))
		for _, id := range ids {
			if err := s.store.CheckSharedSaveAccess(r.Context(), id, user.ID, false); err != nil {
				continue
			}
			files, err := s.blobs.ReadContainer("shared", id, false)
			if err != nil || len(files) == 0 {
				continue
			}
			containers = append(containers, SharedSaveContainer{
				ID:    id,
				Files: files,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":     "ok",
			"containers": containers,
		})

	case r.Method == http.MethodGet && path == "/storage/save":
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if id == "" {
			writeError(w, http.StatusBadRequest, "id is required")
			return
		}
		if err := s.store.CheckSharedSaveAccess(r.Context(), id, user.ID, false); err != nil {
			writeStoreError(w, err)
			return
		}
		files, err := s.blobs.ReadContainer("shared", id, false)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "storage read error")
			return
		}
		if len(files) == 0 {
			writeError(w, http.StatusNotFound, "save storage not found")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "ok",
			"container": SharedSaveContainer{
				ID:    id,
				Files: files,
			},
		})

	case r.Method == http.MethodDelete && path == "/storage":
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if id == "" {
			writeError(w, http.StatusBadRequest, "id is required")
			return
		}
		if err := s.store.CheckSharedSaveAccess(r.Context(), id, user.ID, true); err != nil {
			writeStoreError(w, err)
			return
		}
		if err := s.blobs.DeleteContainer("shared", id); err != nil {
			writeError(w, http.StatusInternalServerError, "storage delete error")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})

	default:
		writeError(w, http.StatusNotFound, "endpoint not found")
	}
}

func (s *server) handleSharedStorageUpload(w http.ResponseWriter, r *http.Request, user SaveUser) {
	saveID, _, files, err := readMultipartStorage(w, r, "saveId")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.CheckSharedSaveAccess(r.Context(), saveID, user.ID, false); err != nil {
		writeStoreError(w, err)
		return
	}
	if err := s.blobs.WriteContainer("shared", saveID, files); err != nil {
		writeStoreError(w, err)
		return
	}
	firstUpload, ownerAccountID, touchErr := s.store.TouchSharedSaveStorage(r.Context(), saveID)
	if touchErr == nil && firstUpload {
		acct := ownerAccountID
		if acct == "" {
			acct = user.AccountID
		}
		s.emitSharedWorldCreated(acct, saveID)
	}
	log.Printf("[grounded][shared] uploaded storage save=%s user=%s files=%d", saveID, user.XUID, len(files))
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

// readMultipartStorage parses Grounded's POST /storage multipart upload.
// CRITICAL: Grounded's UE4 client has a bug where filename="..." is truncated to
// 1 char (*Key), so we ALWAYS read each file's name from part.FormName().
func readMultipartStorage(w http.ResponseWriter, r *http.Request, idField string) (string, int32, map[string][]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		return "", 0, nil, errors.New("expected multipart/form-data body")
	}
	var (
		entityID string
		version  int32
		files    = make(map[string][]byte)
	)
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", 0, nil, errors.New("failed reading multipart part")
		}
		name := strings.TrimSpace(part.FormName())
		data, readErr := io.ReadAll(io.LimitReader(part, maxSingleFileBytes+1))
		_ = part.Close()
		if readErr != nil {
			return "", 0, nil, errors.New("failed reading part payload")
		}
		if len(data) > maxSingleFileBytes {
			return "", 0, nil, errors.New("file exceeds size limit")
		}
		switch {
		case strings.EqualFold(name, idField):
			entityID = strings.TrimSpace(string(data))
		case strings.EqualFold(name, "version"):
			if v, parseErr := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 32); parseErr == nil {
				version = int32(v)
			}
		default:
			clean, ok := sanitizeBlobFilename(name)
			if !ok {
				return "", 0, nil, errors.New("invalid file part name")
			}
			files[clean] = data
		}
	}
	if entityID == "" {
		return "", 0, nil, errors.New(idField + " part is required")
	}
	if len(files) == 0 {
		return "", 0, nil, errors.New("at least one save file is required")
	}
	return entityID, version, files, nil
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return nil
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}
