package main

import (
	"strings"

	emit "github.com/openpak/rewards-emit"
)

// rewardsSink abstracts *emit.Client so unit tests can capture emitted events.
type rewardsSink interface {
	Event(ev emit.Event)
}

func (s *server) emitReward(ev emit.Event) {
	if s == nil || s.rewards == nil {
		return
	}
	ev.Account = strings.ToLower(strings.TrimSpace(ev.Account))
	if ev.Account == "" || ev.ID == "" || ev.Metric == "" {
		return
	}
	s.rewards.Event(ev)
}

func (s *server) emitSharedWorldCreated(ownerAccountID, saveID string) {
	if saveID == "" {
		return
	}
	s.emitReward(emit.Event{
		ID:      "grounded:shared_created:" + saveID,
		Metric:  "grounded_shared_worlds_created",
		Account: ownerAccountID,
	})
}

func (s *server) emitSharedWorldShared(ownerAccountID, saveID, targetUserID string) {
	if saveID == "" || targetUserID == "" {
		return
	}
	s.emitReward(emit.Event{
		ID:      "grounded:shared_invite:" + saveID + ":" + targetUserID,
		Metric:  "grounded_shared_worlds_shared",
		Account: ownerAccountID,
	})
}

func (s *server) emitPlaygroundPublished(ownerAccountID, pgID string) {
	if pgID == "" {
		return
	}
	s.emitReward(emit.Event{
		ID:      "grounded:pg_published:" + pgID,
		Metric:  "grounded_playgrounds_published",
		Account: ownerAccountID,
	})
}

func (s *server) emitPlaygroundDownloaded(callerAccountID, pgID, callerUserID string) {
	if pgID == "" || callerUserID == "" {
		return
	}
	s.emitReward(emit.Event{
		ID:      "grounded:pg_dl:" + pgID + ":" + callerUserID,
		Metric:  "grounded_playgrounds_downloaded",
		Account: callerAccountID,
	})
}

func (s *server) emitPlaygroundVoted(callerAccountID, ownerAccountID, pgID, callerUserID string, score int32) {
	if pgID == "" || callerUserID == "" || score == 0 {
		return
	}
	s.emitReward(emit.Event{
		ID:      "grounded:pg_vote:" + pgID + ":" + callerUserID,
		Metric:  "grounded_playgrounds_votes_given",
		Account: callerAccountID,
	})
	if score > 0 && strings.TrimSpace(ownerAccountID) != "" {
		s.emitReward(emit.Event{
			ID:      "grounded:pg_upvote:" + pgID + ":" + callerUserID,
			Metric:  "grounded_playgrounds_upvotes_received",
			Account: ownerAccountID,
		})
	}
}
