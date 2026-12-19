package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeXBL struct {
	tokens map[string]XBLIdentity
}

func (f *fakeXBL) Verify(_ context.Context, authHeader string) (XBLIdentity, error) {
	if strings.TrimSpace(authHeader) == "" {
		return XBLIdentity{}, errXBLMissing
	}
	id, ok := f.tokens[authHeader]
	if !ok {
		return XBLIdentity{}, errXBLInvalid
	}
	return id, nil
}

func newTestServer(t *testing.T) (*server, *memStore, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	st := newMemStore(3 * time.Minute)
	st.now = func() time.Time { return now }
	blobs, err := newBlobStore(t.TempDir())
	if err != nil {
		t.Fatalf("newBlobStore: %v", err)
	}
	xbl := &fakeXBL{
		tokens: map[string]XBLIdentity{
			"XBL3.0 x=u1;tok-alice": {AccountID: "acct-alice", XUID: "2535400000000001", Gamertag: "Alice"},
			"XBL3.0 x=u2;tok-bob":   {AccountID: "acct-bob", XUID: "2535400000000002", Gamertag: "Bob"},
		},
	}
	srv := newServer(st, blobs, xbl, "erase-secret")
	srv.now = func() time.Time { return now }
	return srv, st, &now
}

func doReq(t *testing.T, h http.Handler, method, host, path, auth string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "http://"+host+path, body)
	req.Host = host
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func makeGroundedMultipart(t *testing.T, boundary, idField, idVal, version string, files map[string][]byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.SetBoundary(boundary); err != nil {
		t.Fatal(err)
	}
	_ = w.WriteField("version", version)
	_ = w.WriteField(idField, idVal)
	for name, data := range files {
		// Reproduce Grounded's UE4 *Key bug where filename is truncated to 1 char!
		pw, err := w.CreateFormFile(name, name[:1])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	// Grounded sends no space after semicolon: multipart/form-data;boundary=...
	return buf.Bytes(), "multipart/form-data;boundary=" + boundary
}

func TestBufferJSONFormat(t *testing.T) {
	b := BufferJSON([]byte{83, 65, 86, 0, 255})
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"type":"Buffer","data":[83,65,86,0,255]}`
	if string(raw) != want {
		t.Fatalf("got %s, want %s", string(raw), want)
	}
	var decoded BufferJSON
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !bytes.Equal(decoded, b) {
		t.Fatalf("roundtrip mismatch: %v != %v", decoded, b)
	}
}

func TestSharedSaveLifecycle(t *testing.T) {
	srv, _, now := newTestServer(t)
	host := "as-maine-sharedsave-prod.azurewebsites.net"
	alice := "XBL3.0 x=u1;tok-alice"
	bob := "XBL3.0 x=u2;tok-bob"

	// 1. Unauthenticated /config
	rec := doReq(t, srv, http.MethodGet, host, "/config", "", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /config status=%d body=%s", rec.Code, rec.Body.String())
	}
	var cfg struct {
		Status     string `json:"status"`
		APIStatus  int    `json:"apiStatus"`
		APIVersion string `json:"apiVersion"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.APIStatus != 0 || cfg.APIVersion != "1.0.0.0" {
		t.Fatalf("bad config: %+v", cfg)
	}

	// 2. Invalid token returns 440 so Grounded triggers RenewAuthorization
	rec = doReq(t, srv, http.MethodGet, host, "/token", "XBL3.0 x=bad;expired", nil, "")
	if rec.Code != 440 {
		t.Fatalf("expected 440 for invalid token, got %d", rec.Code)
	}

	// 3. GET /token
	rec = doReq(t, srv, http.MethodGet, host, "/token", alice, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /token status=%d body=%s", rec.Code, rec.Body.String())
	}
	var tok struct {
		Status        string     `json:"status"`
		ExpiresAtUnix int64      `json:"expiresAtUnix"`
		User          SaveUser   `json:"user"`
		SaveLimits    SaveLimits `json:"saveLimits"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &tok); err != nil {
		t.Fatal(err)
	}
	if tok.User.XUID != "2535400000000001" || tok.SaveLimits.OwnedSlots != 3 || tok.ExpiresAtUnix <= now.Unix() {
		t.Fatalf("unexpected token response: %+v", tok)
	}

	// 4. Create shared save
	rec = doReq(t, srv, http.MethodPost, host, "/saves", alice, strings.NewReader(`{"name":"Backyard Base"}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /saves status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		Save SharedSave `json:"save"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	saveID := created.Save.ID
	if saveID == "" || created.Save.State != "IDLE" || len(created.Save.Users) != 1 || created.Save.Users[0].Role != "OWNER" {
		t.Fatalf("unexpected created save: %+v", created.Save)
	}

	// 5. Upload storage with Grounded's 1-char filename bug
	body, ct := makeGroundedMultipart(t, "--------SharedSaveDataJsf6rAC6oN1ZlA", "saveId", saveID, "1", map[string][]byte{
		"SaveGameHeaderData.savheader": {1, 2, 3, 4},
		"World.sav":                    {10, 20, 30, 40, 50},
		"SaveGameScreenshot.jpg":       {0xff, 0xd8, 0xff},
	})
	rec = doReq(t, srv, http.MethodPost, host, "/storage", alice, bytes.NewReader(body), ct)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /storage status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 6. GET /storage/headers omits World.sav and emits Buffer integer arrays
	rec = doReq(t, srv, http.MethodGet, host, "/storage/headers", alice, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /storage/headers status=%d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"data":[1,2,3,4]`) {
		t.Fatalf("expected integer array buffer JSON, got %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "World.sav") {
		t.Fatalf("headers response should omit World.sav: %s", rec.Body.String())
	}

	// 7. GET /storage/save?id= returns singular "container" with World.sav
	rec = doReq(t, srv, http.MethodGet, host, "/storage/save?id="+saveID, alice, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /storage/save status=%d body=%s", rec.Code, rec.Body.String())
	}
	var single struct {
		Container SharedSaveContainer `json:"container"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &single); err != nil {
		t.Fatal(err)
	}
	if single.Container.ID != saveID || len(single.Container.Files) != 3 {
		t.Fatalf("unexpected single container: %+v", single.Container)
	}

	// 8. Share with Bob (even before Bob calls /token!)
	shareReq := fmt.Sprintf(`{"authorizeXuid":"2535400000000002","authorizeName":"Bob","saveId":"%s"}`, saveID)
	rec = doReq(t, srv, http.MethodPost, host, "/saves/users", alice, strings.NewReader(shareReq), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /saves/users status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"userID":`) {
		t.Fatalf("expected capital userID in response: %s", rec.Body.String())
	}

	// Bob signs in and sees the shared save
	rec = doReq(t, srv, http.MethodGet, host, "/saves", bob, nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), saveID) {
		t.Fatalf("Bob should see shared save: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 9. Exclusive host lock + conflict + TTL expiry
	rec = doReq(t, srv, http.MethodPost, host, "/saves/start", alice, strings.NewReader(`{"saveId":"`+saveID+`"}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("Alice start failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, srv, http.MethodPost, host, "/saves/start", bob, strings.NewReader(`{"saveId":"`+saveID+`"}`), "application/json")
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 host conflict for Bob, got %d", rec.Code)
	}
	// Heartbeat keeps Alice's lock alive
	*now = now.Add(2 * time.Minute)
	rec = doReq(t, srv, http.MethodPost, host, "/saves/heartbeat", alice, strings.NewReader(`{"saveId":"`+saveID+`"}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("heartbeat failed: %d", rec.Code)
	}
	// Advance past TTL without heartbeat -> Bob can now take over!
	*now = now.Add(4 * time.Minute)
	rec = doReq(t, srv, http.MethodPost, host, "/saves/start", bob, strings.NewReader(`{"saveId":"`+saveID+`"}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("Bob should acquire lock after TTL expiry, got %d %s", rec.Code, rec.Body.String())
	}
	// Bob stops hosting
	rec = doReq(t, srv, http.MethodPost, host, "/saves/stop", bob, strings.NewReader(`{"saveId":"`+saveID+`"}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("Bob stop failed: %d", rec.Code)
	}

	// 10. Bob leaves shared save via DELETE /saves/users/self
	rec = doReq(t, srv, http.MethodDelete, host, "/saves/users/self", bob, strings.NewReader(`{"deauthorizeXuid":"","saveId":"`+saveID+`"}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /saves/users/self failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, srv, http.MethodGet, host, "/storage/save?id="+saveID, bob, nil, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 after Bob left, got %d", rec.Code)
	}
}

func TestPlaygroundsLifecycleAndErasure(t *testing.T) {
	srv, _, _ := newTestServer(t)
	host := "as-maine-playground-prod.azurewebsites.net"
	alice := "XBL3.0 x=u1;tok-alice"
	bob := "XBL3.0 x=u2;tok-bob"

	// 1. Mixed-case /Token and /Playgrounds
	rec := doReq(t, srv, http.MethodGet, host, "/Token", alice, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /Token status=%d", rec.Code)
	}

	rec = doReq(t, srv, http.MethodPost, host, "/Playgrounds", alice,
		strings.NewReader(`{"name":"Ant Arena","description":"Combat test","genre":1,"playerCount":3}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /Playgrounds status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		Playground Playground `json:"playground"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	pg := created.Playground
	if pg.ID == "" || len(pg.Code) != 11 || pg.Version != 1 {
		t.Fatalf("unexpected playground: %+v", pg)
	}

	// 2. Upload storage
	body, ct := makeGroundedMultipart(t, "--------SaveDataJsf6rAC6oN1ZlA", "playgroundId", pg.ID, "1", map[string][]byte{
		"SaveGameHeaderData.savheader": {7, 8, 9},
		"World.sav":                    {99, 98, 97},
		"SaveGameScreenshot.png":       {137, 80, 78, 71},
	})
	rec = doReq(t, srv, http.MethodPost, host, "/storage", alice, bytes.NewReader(body), ct)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /storage status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 3. Bob searches and finds Ant Arena (header files only)
	rec = doReq(t, srv, http.MethodGet, host, "/playgrounds/search?type=new&count=10&page=0&genre=1&playerCount=3&name=Ant", bob, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /playgrounds/search status=%d body=%s", rec.Code, rec.Body.String())
	}
	var searchResp struct {
		Containers []PlaygroundContainer `json:"containers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &searchResp); err != nil {
		t.Fatal(err)
	}
	if len(searchResp.Containers) != 1 || searchResp.Containers[0].Code != pg.Code || searchResp.Containers[0].Author != "Alice" {
		t.Fatalf("unexpected search results: %+v", searchResp.Containers)
	}
	for _, f := range searchResp.Containers[0].Files {
		if f.Name == "World.sav" {
			t.Fatalf("search should omit World.sav")
		}
	}

	// 4. Bob downloads by code -> increments downloads & includes World.sav
	rec = doReq(t, srv, http.MethodGet, host, "/storage?code="+strings.ToLower(pg.Code), bob, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /storage?code= status=%d body=%s", rec.Code, rec.Body.String())
	}
	var dl struct {
		Container PlaygroundContainer `json:"container"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &dl); err != nil {
		t.Fatal(err)
	}
	if dl.Container.Downloads != 1 || len(dl.Container.Files) != 3 {
		t.Fatalf("unexpected download container: %+v", dl.Container)
	}

	// 5. Bob upvotes and checks versions
	rec = doReq(t, srv, http.MethodPost, host, "/playgrounds/vote", bob, strings.NewReader(`{"code":"`+pg.Code+`","ratingScore":1}`), "application/json")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /playgrounds/vote status=%d", rec.Code)
	}
	rec = doReq(t, srv, http.MethodGet, host, "/playgrounds/versions?codes="+pg.Code, bob, nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"version":1`) {
		t.Fatalf("GET /playgrounds/versions status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 6. Account erasure deletes Alice's playgrounds and blobs
	h := srv.healthHandler()
	req := httptest.NewRequest(http.MethodDelete, "http://127.0.0.1:23581/internal/accounts/acct-alice/data", nil)
	req.Header.Set("X-Internal-Key", "erase-secret")
	erec := httptest.NewRecorder()
	h.ServeHTTP(erec, req)
	if erec.Code != http.StatusOK {
		t.Fatalf("account erase status=%d body=%s", erec.Code, erec.Body.String())
	}
	rec = doReq(t, srv, http.MethodGet, host, "/storage?code="+pg.Code, bob, nil, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after account erasure, got %d", rec.Code)
	}
}
