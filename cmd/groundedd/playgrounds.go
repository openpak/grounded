package main

import (
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (s *server) handlePlaygrounds(w http.ResponseWriter, r *http.Request) {
	path := strings.ToLower(strings.TrimRight(r.URL.Path, "/"))
	if path == "" {
		path = "/"
	}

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
				OwnedSlots:  defaultPlaygroundOwnedSlots,
				MemberSlots: defaultPlaygroundMembers,
			},
		})

	case r.Method == http.MethodGet && path == "/playgrounds":
		pgs, err := s.store.ListPlaygrounds(r.Context(), user.ID)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":      "ok",
			"playgrounds": pgs,
		})

	case r.Method == http.MethodPost && path == "/playgrounds":
		var req struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Genre       int32  `json:"genre"`
			PlayerCount int32  `json:"playerCount"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		pg, err := s.store.CreatePlayground(r.Context(), user, req.Name, req.Description, req.Genre, req.PlayerCount)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		log.Printf("[grounded][playgrounds] created id=%s code=%s owner=%s name=%q", pg.ID, pg.Code, user.XUID, pg.Name)
		writeJSON(w, http.StatusOK, map[string]any{
			"status":     "ok",
			"playground": pg,
		})

	case r.Method == http.MethodPatch && path == "/playgrounds":
		pgID := strings.TrimSpace(r.URL.Query().Get("playgroundId"))
		if pgID == "" {
			writeError(w, http.StatusBadRequest, "playgroundId is required")
			return
		}
		var req struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Genre       int32  `json:"genre"`
			PlayerCount int32  `json:"playerCount"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if err := s.store.UpdatePlayground(r.Context(), pgID, user.ID, req.Name, req.Description, req.Genre, req.PlayerCount); err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})

	case r.Method == http.MethodDelete && path == "/playgrounds":
		pgID := strings.TrimSpace(r.URL.Query().Get("playgroundId"))
		if pgID == "" {
			writeError(w, http.StatusBadRequest, "playgroundId is required")
			return
		}
		if err := s.store.DeletePlayground(r.Context(), pgID, user.ID); err != nil {
			writeStoreError(w, err)
			return
		}
		_ = s.blobs.DeleteContainer("playgrounds", pgID)
		writeJSON(w, http.StatusOK, map[string]any{
			"status":       "ok",
			"playgroundId": pgID,
		})

	case r.Method == http.MethodDelete && path == "/saves/owned":
		ids, err := s.store.DeleteOwnedPlaygrounds(r.Context(), user.ID)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		for _, id := range ids {
			_ = s.blobs.DeleteContainer("playgrounds", id)
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})

	case r.Method == http.MethodGet && path == "/playgrounds/versions":
		codes := splitCSV(r.URL.Query().Get("codes"))
		versions, err := s.store.GetPlaygroundVersions(r.Context(), codes)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"versions": versions,
		})

	case r.Method == http.MethodGet && path == "/playgrounds/search":
		q := r.URL.Query()
		params := PlaygroundSearchParams{
			Type:        q.Get("type"),
			Count:       parseIntDefault(q.Get("count"), 10),
			Page:        parseIntDefault(q.Get("page"), 0),
			Genre:       int32(parseIntDefault(q.Get("genre"), 0)),
			PlayerCount: int32(parseIntDefault(q.Get("playerCount"), 0)),
			Name:        q.Get("name"),
		}
		pgs, err := s.store.SearchPlaygrounds(r.Context(), user.ID, params)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		containers := make([]PlaygroundContainer, 0, len(pgs))
		for _, pg := range pgs {
			files, err := s.blobs.ReadContainer("playgrounds", pg.ID, true)
			if err != nil || len(files) == 0 {
				continue
			}
			containers = append(containers, makePlaygroundContainer(pg, files))
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":     "ok",
			"containers": containers,
		})

	case r.Method == http.MethodPost && path == "/playgrounds/report":
		var req struct {
			Code           string `json:"code"`
			ReportReasonID int32  `json:"reportReasonId"`
		}
		if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.Code) == "" {
			writeError(w, http.StatusBadRequest, "code is required")
			return
		}
		if err := s.store.ReportPlayground(r.Context(), req.Code, user.ID, req.ReportReasonID); err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})

	case r.Method == http.MethodPost && path == "/playgrounds/vote":
		var req struct {
			Code        string `json:"code"`
			RatingScore int32  `json:"ratingScore"`
		}
		if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.Code) == "" {
			writeError(w, http.StatusBadRequest, "code is required")
			return
		}
		outcome, err := s.store.VotePlayground(r.Context(), req.Code, user.ID, req.RatingScore)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if outcome.OwnerUserID != user.ID && req.RatingScore != 0 {
			s.emitPlaygroundVoted(user.AccountID, outcome.OwnerAccountID, outcome.PlaygroundID, user.ID, req.RatingScore)
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})

	case r.Method == http.MethodDelete && path == "/playgrounds/vote":
		var req struct {
			Code string `json:"code"`
		}
		if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.Code) == "" {
			writeError(w, http.StatusBadRequest, "code is required")
			return
		}
		if _, err := s.store.VotePlayground(r.Context(), req.Code, user.ID, 0); err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})

	case r.Method == http.MethodPost && path == "/storage":
		pgID, version, files, err := readMultipartStorage(w, r, "playgroundId")
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		firstUpload, err := s.store.SetPlaygroundStorageVersion(r.Context(), pgID, user.ID, version, true)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		if err := s.blobs.WriteContainer("playgrounds", pgID, files); err != nil {
			writeStoreError(w, err)
			return
		}
		if firstUpload {
			s.emitPlaygroundPublished(user.AccountID, pgID)
		}
		log.Printf("[grounded][playgrounds] uploaded storage id=%s version=%d user=%s files=%d", pgID, version, user.XUID, len(files))
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})

	case r.Method == http.MethodGet && path == "/storage/headers":
		pgs, err := s.store.ListPlaygrounds(r.Context(), user.ID)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		containers := make([]PlaygroundContainer, 0, len(pgs))
		for _, pg := range pgs {
			files, err := s.blobs.ReadContainer("playgrounds", pg.ID, true)
			if err != nil || len(files) == 0 {
				continue
			}
			containers = append(containers, makePlaygroundContainer(pg, files))
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":     "ok",
			"containers": containers,
		})

	case r.Method == http.MethodGet && path == "/storage/saves":
		ids := splitCSV(r.URL.Query().Get("ids"))
		containers := make([]PlaygroundContainer, 0, len(ids))
		for _, id := range ids {
			pg, err := s.store.GetPlaygroundByID(r.Context(), id, user.ID)
			if err != nil {
				continue
			}
			files, err := s.blobs.ReadContainer("playgrounds", pg.ID, false)
			if err != nil || len(files) == 0 {
				continue
			}
			containers = append(containers, makePlaygroundContainer(pg, files))
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":     "ok",
			"containers": containers,
		})

	case r.Method == http.MethodGet && path == "/storage":
		code := strings.TrimSpace(r.URL.Query().Get("code"))
		if code == "" {
			writeError(w, http.StatusBadRequest, "code is required")
			return
		}
		pg, err := s.store.GetPlaygroundByCode(r.Context(), code, user.ID, true)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		files, err := s.blobs.ReadContainer("playgrounds", pg.ID, false)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "storage read error")
			return
		}
		if len(files) == 0 {
			writeError(w, http.StatusNotFound, "playground storage not found")
			return
		}
		if pg.OwnerUserID != user.ID {
			s.emitPlaygroundDownloaded(user.AccountID, pg.ID, user.ID)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":    "ok",
			"container": makePlaygroundContainer(pg, files),
		})

	case r.Method == http.MethodDelete && path == "/storage":
		pgID := strings.TrimSpace(r.URL.Query().Get("id"))
		if pgID == "" {
			writeError(w, http.StatusBadRequest, "id is required")
			return
		}
		if _, err := s.store.SetPlaygroundStorageVersion(r.Context(), pgID, user.ID, 0, false); err != nil {
			writeStoreError(w, err)
			return
		}
		if err := s.blobs.DeleteContainer("playgrounds", pgID); err != nil {
			writeError(w, http.StatusInternalServerError, "storage delete error")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})

	default:
		writeError(w, http.StatusNotFound, "endpoint not found")
	}
}

func makePlaygroundContainer(pg Playground, files []SaveFile) PlaygroundContainer {
	return PlaygroundContainer{
		Author:         pg.AuthorName,
		ID:             pg.ID,
		Code:           pg.Code,
		Version:        pg.Version,
		Downloads:      pg.Downloads,
		RatingScore:    pg.CallerRating,
		Upvotes:        pg.Upvotes,
		Downvotes:      pg.Downvotes,
		WeightedRating: pg.WeightedRating,
		Files:          files,
	}
}

func parseIntDefault(raw string, def int) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return v
}
