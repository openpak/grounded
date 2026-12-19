package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	emit "github.com/openpak/rewards-emit"
)

type captureRewards struct {
	events []emit.Event
}

func (c *captureRewards) Event(ev emit.Event) {
	c.events = append(c.events, ev)
}

func buildMultipart(t *testing.T, idField, idVal string, files map[string][]byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField(idField, idVal); err != nil {
		t.Fatalf("WriteField: %v", err)
	}
	if err := mw.WriteField("version", "1"); err != nil {
		t.Fatalf("WriteField version: %v", err)
	}
	for name, data := range files {
		pw, err := mw.CreateFormFile(name, "x")
		if err != nil {
			t.Fatalf("CreateFormFile %s: %v", name, err)
		}
		if _, err := pw.Write(data); err != nil {
			t.Fatalf("Write %s: %v", name, err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("Close multipart: %v", err)
	}
	return &buf, mw.FormDataContentType()
}

func TestGroundedRewardsEvents(t *testing.T) {
	srv, _, _ := newTestServer(t)
	cap := &captureRewards{}
	srv.rewards = cap

	const (
		sharedHost = "as-maine-sharedsave-prod.azurewebsites.net"
		pgHost     = "as-maine-playground-prod.azurewebsites.net"
		aliceAuth  = "XBL3.0 x=u1;tok-alice"
		bobAuth    = "XBL3.0 x=u2;tok-bob"
	)

	// 1. Create Shared World (metadata alone emits nothing).
	rec := doReq(t, srv, http.MethodPost, sharedHost, "/saves", aliceAuth, strings.NewReader(`{"name":"Yard"}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("create shared save: %d %s", rec.Code, rec.Body)
	}
	var createSaveResp struct {
		Save SharedSave `json:"save"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &createSaveResp)
	saveID := createSaveResp.Save.ID
	if len(cap.events) != 0 {
		t.Fatalf("metadata-only save creation must emit 0 events, got %+v", cap.events)
	}

	// First upload emits grounded_shared_worlds_created once; second upload emits nothing.
	body, ct := buildMultipart(t, "saveId", saveID, map[string][]byte{"World.csav": []byte("save1")})
	rec = doReq(t, srv, http.MethodPost, sharedHost, "/storage", aliceAuth, body, ct)
	if rec.Code != 200 {
		t.Fatalf("first shared upload: %d %s", rec.Code, rec.Body)
	}
	body2, ct2 := buildMultipart(t, "saveId", saveID, map[string][]byte{"World.csav": []byte("save2")})
	rec = doReq(t, srv, http.MethodPost, sharedHost, "/storage", aliceAuth, body2, ct2)
	if rec.Code != 200 {
		t.Fatalf("second shared upload: %d %s", rec.Code, rec.Body)
	}
	if len(cap.events) != 1 || cap.events[0].Metric != "grounded_shared_worlds_created" || cap.events[0].Account != "acct-alice" {
		t.Fatalf("unexpected events after shared uploads: %+v", cap.events)
	}

	// 2. Authorize Bob on Shared World emits grounded_shared_worlds_shared once to Alice.
	rec = doReq(t, srv, http.MethodPost, sharedHost, "/saves/users", aliceAuth,
		strings.NewReader(`{"saveId":"`+saveID+`","authorizeXuid":"2535400000000002","authorizeName":"Bob"}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("authorize bob: %d %s", rec.Code, rec.Body)
	}
	if len(cap.events) != 2 || cap.events[1].Metric != "grounded_shared_worlds_shared" || cap.events[1].Account != "acct-alice" {
		t.Fatalf("unexpected events after share: %+v", cap.events)
	}

	// 3. Create Playground (metadata alone emits nothing), upload emits grounded_playgrounds_published once.
	rec = doReq(t, srv, http.MethodPost, pgHost, "/Playgrounds", aliceAuth,
		strings.NewReader(`{"name":"Arena","description":"Fun","genre":1,"playerCount":2}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("create playground: %d %s", rec.Code, rec.Body)
	}
	var createPGResp struct {
		Playground Playground `json:"playground"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &createPGResp)
	pgID := createPGResp.Playground.ID
	pgCode := createPGResp.Playground.Code

	pgBody, pgCT := buildMultipart(t, "playgroundId", pgID, map[string][]byte{"World.csav": []byte("pg1")})
	rec = doReq(t, srv, http.MethodPost, pgHost, "/storage", aliceAuth, pgBody, pgCT)
	if rec.Code != 200 {
		t.Fatalf("upload playground: %d %s", rec.Code, rec.Body)
	}
	pgBody2, pgCT2 := buildMultipart(t, "playgroundId", pgID, map[string][]byte{"World.csav": []byte("pg2")})
	rec = doReq(t, srv, http.MethodPost, pgHost, "/storage", aliceAuth, pgBody2, pgCT2)
	if rec.Code != 200 {
		t.Fatalf("re-upload playground: %d %s", rec.Code, rec.Body)
	}
	if len(cap.events) != 3 || cap.events[2].Metric != "grounded_playgrounds_published" || cap.events[2].Account != "acct-alice" {
		t.Fatalf("unexpected events after playground publish: %+v", cap.events)
	}

	// 4. Self-download and self-vote by Alice must emit NOTHING.
	rec = doReq(t, srv, http.MethodGet, pgHost, "/storage?code="+pgCode, aliceAuth, nil, "")
	if rec.Code != 200 {
		t.Fatalf("self download: %d %s", rec.Code, rec.Body)
	}
	rec = doReq(t, srv, http.MethodPost, pgHost, "/playgrounds/vote", aliceAuth,
		strings.NewReader(`{"code":"`+pgCode+`","ratingScore":1}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("self vote: %d %s", rec.Code, rec.Body)
	}
	if len(cap.events) != 3 {
		t.Fatalf("self-download/self-vote emitted unexpected events: %+v", cap.events[3:])
	}

	// 5. Bob downloads Alice's playground -> grounded_playgrounds_downloaded to Bob.
	rec = doReq(t, srv, http.MethodGet, pgHost, "/storage?code="+pgCode, bobAuth, nil, "")
	if rec.Code != 200 {
		t.Fatalf("bob download: %d %s", rec.Code, rec.Body)
	}
	if len(cap.events) != 4 || cap.events[3].Metric != "grounded_playgrounds_downloaded" || cap.events[3].Account != "acct-bob" {
		t.Fatalf("unexpected events after bob download: %+v", cap.events)
	}

	// 6. Bob upvotes Alice's playground -> grounded_playgrounds_votes_given (Bob) + grounded_playgrounds_upvotes_received (Alice).
	rec = doReq(t, srv, http.MethodPost, pgHost, "/playgrounds/vote", bobAuth,
		strings.NewReader(`{"code":"`+pgCode+`","ratingScore":1}`), "application/json")
	if rec.Code != 200 {
		t.Fatalf("bob upvote: %d %s", rec.Code, rec.Body)
	}
	if len(cap.events) != 6 {
		t.Fatalf("expected 6 total events, got %d: %+v", len(cap.events), cap.events)
	}
	if cap.events[4].Metric != "grounded_playgrounds_votes_given" || cap.events[4].Account != "acct-bob" {
		t.Fatalf("unexpected vote event: %+v", cap.events[4])
	}
	if cap.events[5].Metric != "grounded_playgrounds_upvotes_received" || cap.events[5].Account != "acct-alice" {
		t.Fatalf("unexpected upvote event: %+v", cap.events[5])
	}
}
