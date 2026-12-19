package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultSharedOwnedSlots     uint32 = 3
	defaultSharedMemberSlots    uint32 = 50
	defaultPlaygroundOwnedSlots uint32 = 10
	defaultPlaygroundMembers    uint32 = 50
	defaultHostLockTTL                 = 3 * time.Minute
)

var (
	errNotFound     = errors.New("not found")
	errForbidden    = errors.New("forbidden")
	errConflict     = errors.New("conflict")
	errSlotLimit    = errors.New("slot limit exceeded")
	errInvalidInput = errors.New("invalid input")
)

type SaveUser struct {
	ID        string `json:"_id"`
	AccountID string `json:"-"`
	Name      string `json:"name"`
	XUID      string `json:"xuid"`
	PXUID     string `json:"pxuid"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
	V         int32  `json:"__v"`
}

type SaveLimits struct {
	OwnedSlots  uint32 `json:"ownedSlots"`
	MemberSlots uint32 `json:"memberSlots"`
}

type AuthorizedUser struct {
	UserID    string   `json:"userId"`
	User      SaveUser `json:"user"`
	Role      string   `json:"role"`
	CreatedAt string   `json:"createdAt"`
	UpdatedAt string   `json:"updatedAt"`
	V         int32    `json:"__v"`
}

type SharedSave struct {
	ID            string           `json:"_id"`
	Name          string           `json:"name"`
	Users         []AuthorizedUser `json:"users"`
	CurrentHostID string           `json:"currentHostId"`
	State         string           `json:"state"`
	CreatedAt     string           `json:"createdAt"`
	UpdatedAt     string           `json:"updatedAt"`
	V             int32            `json:"__v"`
}

type SaveFile struct {
	Name string     `json:"name"`
	Data BufferJSON `json:"data"`
}

type SharedSaveContainer struct {
	ID    string     `json:"id"`
	Files []SaveFile `json:"files"`
}

type Playground struct {
	Users       []string `json:"users"`
	ID          string   `json:"_id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Code        string   `json:"code"`
	Hidden      bool     `json:"hidden"`
	Version     int32    `json:"version"`
	Theme       string   `json:"theme"`
	CreatedAt   string   `json:"createdAt"`
	UpdatedAt   string   `json:"updatedAt"`
	Downloads   int32    `json:"downloads"`
	V           int32    `json:"__v"`

	// Metadata not serialized directly on UserMapSave but used for filtering & container building.
	OwnerUserID    string `json:"-"`
	AuthorName     string `json:"-"`
	Genre          int32  `json:"-"`
	PlayerCount    int32  `json:"-"`
	Upvotes        int32  `json:"-"`
	Downvotes      int32  `json:"-"`
	WeightedRating int32  `json:"-"`
	CallerRating   int32  `json:"-"`
	HasStorage     bool   `json:"-"`
}

type PlaygroundVersion struct {
	Code    string `json:"code"`
	Version int32  `json:"version"`
}

type PlaygroundContainer struct {
	Author         string     `json:"author"`
	ID             string     `json:"id"`
	Code           string     `json:"code"`
	Version        int32      `json:"version"`
	Downloads      int32      `json:"downloads"`
	RatingScore    int32      `json:"ratingScore"`
	Upvotes        int32      `json:"upvotes"`
	Downvotes      int32      `json:"downvotes"`
	WeightedRating int32      `json:"weightedRating"`
	Files          []SaveFile `json:"files"`
}

type PlaygroundSearchParams struct {
	Type        string
	Count       int
	Page        int
	Genre       int32
	PlayerCount int32
	Name        string
}

// VoteOutcome identifies the rated playground and its owner for Rewards emission.
type VoteOutcome struct {
	PlaygroundID   string
	OwnerUserID    string
	OwnerAccountID string
}

type Store interface {
	Close()
	Ping(ctx context.Context) error

	// Users
	UpsertUser(ctx context.Context, id XBLIdentity) (SaveUser, error)

	// Shared Worlds
	ListSharedSaves(ctx context.Context, userID string) ([]SharedSave, error)
	GetSharedSave(ctx context.Context, saveID, callerUserID string) (SharedSave, error)
	CreateSharedSave(ctx context.Context, caller SaveUser, name string) (SharedSave, error)
	DeleteSharedSave(ctx context.Context, saveID, callerUserID string) error
	DeleteOwnedSharedSaves(ctx context.Context, callerUserID string) ([]string, error)
	StartSharedSaveHost(ctx context.Context, saveID, callerUserID string) (SharedSave, error)
	HeartbeatSharedSaveHost(ctx context.Context, saveID, callerUserID string) error
	StopSharedSaveHost(ctx context.Context, saveID, callerUserID string) error
	AuthorizeSharedSaveUser(ctx context.Context, saveID, callerUserID, targetXUID, targetName string) (SaveUser, SharedSave, error)
	DeauthorizeSharedSaveUser(ctx context.Context, saveID, callerUserID, targetXUID string) (SaveUser, SharedSave, error)
	LeaveSharedSave(ctx context.Context, saveID, callerUserID string) (SharedSave, error)
	CheckSharedSaveAccess(ctx context.Context, saveID, callerUserID string, requireOwner bool) error
	TouchSharedSaveStorage(ctx context.Context, saveID string) (firstUpload bool, ownerAccountID string, err error)

	// Community Playgrounds
	ListPlaygrounds(ctx context.Context, ownerUserID string) ([]Playground, error)
	GetPlaygroundByID(ctx context.Context, playgroundID, callerUserID string) (Playground, error)
	GetPlaygroundByCode(ctx context.Context, code, callerUserID string, incDownloads bool) (Playground, error)
	CreatePlayground(ctx context.Context, caller SaveUser, name, description string, genre, playerCount int32) (Playground, error)
	UpdatePlayground(ctx context.Context, playgroundID, callerUserID, name, description string, genre, playerCount int32) error
	DeletePlayground(ctx context.Context, playgroundID, callerUserID string) error
	DeleteOwnedPlaygrounds(ctx context.Context, callerUserID string) ([]string, error)
	SetPlaygroundStorageVersion(ctx context.Context, playgroundID, callerUserID string, version int32, hasStorage bool) (firstUpload bool, err error)
	GetPlaygroundVersions(ctx context.Context, codes []string) ([]PlaygroundVersion, error)
	SearchPlaygrounds(ctx context.Context, callerUserID string, p PlaygroundSearchParams) ([]Playground, error)
	VotePlayground(ctx context.Context, code, callerUserID string, score int32) (VoteOutcome, error)
	ReportPlayground(ctx context.Context, code, callerUserID string, reasonID int32) error

	// Account erasure
	EraseAccount(ctx context.Context, accountID string) (sharedIDs []string, playgroundIDs []string, err error)
}

func newObjectID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		now := time.Now().UnixNano()
		return fmt.Sprintf("%024x", now)
	}
	return hex.EncodeToString(b[:])
}

const shareCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func newShareCode() string {
	var raw [9]byte
	_, _ = rand.Read(raw[:])
	var out [11]byte
	pos := 0
	for i := 0; i < 9; i++ {
		if i == 3 || i == 6 {
			out[pos] = '-'
			pos++
		}
		out[pos] = shareCodeAlphabet[int(raw[i])%len(shareCodeAlphabet)]
		pos++
	}
	return string(out[:])
}

func normalizeCode(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

// blobStore persists raw save files atomically on the local filesystem.
type blobStore struct {
	root string
	mu   sync.RWMutex
}

func newBlobStore(root string) (*blobStore, error) {
	if root == "" {
		return nil, errors.New("storage dir is empty")
	}
	if err := os.MkdirAll(root, 0o750); err != nil {
		return nil, fmt.Errorf("mkdir storage dir: %w", err)
	}
	return &blobStore{root: root}, nil
}

func (b *blobStore) containerDir(kind, id string) (string, error) {
	if kind != "shared" && kind != "playgrounds" {
		return "", errInvalidInput
	}
	cleanID, ok := sanitizeBlobFilename(id)
	if !ok {
		return "", errInvalidInput
	}
	return filepath.Join(b.root, kind, cleanID), nil
}

func (b *blobStore) WriteContainer(kind, id string, files map[string][]byte) error {
	dir, err := b.containerDir(kind, id)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return errInvalidInput
	}
	cleanFiles := make(map[string][]byte, len(files))
	for name, data := range files {
		cleanName, ok := sanitizeBlobFilename(name)
		if !ok {
			return fmt.Errorf("%w: invalid filename %q", errInvalidInput, name)
		}
		cleanFiles[cleanName] = data
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}

	// Write each file atomically via a temp file in the same directory.
	for name, data := range cleanFiles {
		tmp, err := os.CreateTemp(dir, ".upload-*")
		if err != nil {
			return err
		}
		tmpName := tmp.Name()
		if _, err := tmp.Write(data); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
			return err
		}
		if err := tmp.Close(); err != nil {
			_ = os.Remove(tmpName)
			return err
		}
		if err := os.Rename(tmpName, filepath.Join(dir, name)); err != nil {
			_ = os.Remove(tmpName)
			return err
		}
	}

	// Remove any stale files from an older upload (e.g. .png replaced by .jpg).
	entries, err := os.ReadDir(dir)
	if err == nil {
		for _, e := range entries {
			if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			if _, keep := cleanFiles[e.Name()]; !keep {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	return nil
}

func (b *blobStore) ReadContainer(kind, id string, headersOnly bool) ([]SaveFile, error) {
	dir, err := b.containerDir(kind, id)
	if err != nil {
		return nil, err
	}

	b.mu.RLock()
	defer b.mu.RUnlock()

	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if headersOnly && !isHeaderFile(e.Name()) {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	files := make([]SaveFile, 0, len(names))
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		files = append(files, SaveFile{
			Name: name,
			Data: BufferJSON(data),
		})
	}
	return files, nil
}

func (b *blobStore) DeleteContainer(kind, id string) error {
	dir, err := b.containerDir(kind, id)
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := os.RemoveAll(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// ---------- PostgreSQL Store ----------

type pgStore struct {
	pool    *pgxpool.Pool
	lockTTL time.Duration
	now     func() time.Time
}

func openPGStore(ctx context.Context, dsn string, lockTTL time.Duration) (*pgStore, error) {
	if lockTTL <= 0 {
		lockTTL = defaultHostLockTTL
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("pgxpool connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("pg ping: %w", err)
	}
	s := &pgStore{
		pool:    pool,
		lockTTL: lockTTL,
		now:     time.Now,
	}
	if err := s.migrate(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("pg migrate: %w", err)
	}
	return s, nil
}

func (s *pgStore) Close() {
	s.pool.Close()
}

func (s *pgStore) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

func (s *pgStore) migrate(ctx context.Context) error {
	const ddl = `
CREATE TABLE IF NOT EXISTS grounded_users (
	id TEXT PRIMARY KEY,
	account_id TEXT NOT NULL DEFAULT '',
	xuid TEXT NOT NULL UNIQUE,
	pxuid TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_grounded_users_account_id ON grounded_users (account_id) WHERE account_id <> '';

CREATE TABLE IF NOT EXISTS shared_saves (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	owner_user_id TEXT NOT NULL REFERENCES grounded_users(id) ON DELETE CASCADE,
	state TEXT NOT NULL DEFAULT 'IDLE',
	current_host_id TEXT NOT NULL DEFAULT '',
	host_heartbeat_at TIMESTAMPTZ,
	has_storage BOOLEAN NOT NULL DEFAULT FALSE,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_shared_saves_owner ON shared_saves (owner_user_id);

CREATE TABLE IF NOT EXISTS shared_save_members (
	save_id TEXT NOT NULL REFERENCES shared_saves(id) ON DELETE CASCADE,
	user_id TEXT NOT NULL REFERENCES grounded_users(id) ON DELETE CASCADE,
	role TEXT NOT NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	PRIMARY KEY (save_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_shared_save_members_user ON shared_save_members (user_id);

CREATE TABLE IF NOT EXISTS playgrounds (
	id TEXT PRIMARY KEY,
	owner_user_id TEXT NOT NULL REFERENCES grounded_users(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	code TEXT NOT NULL UNIQUE,
	genre INTEGER NOT NULL DEFAULT 0,
	player_count INTEGER NOT NULL DEFAULT 0,
	hidden BOOLEAN NOT NULL DEFAULT FALSE,
	version INTEGER NOT NULL DEFAULT 1,
	theme TEXT NOT NULL DEFAULT '',
	downloads INTEGER NOT NULL DEFAULT 0,
	has_storage BOOLEAN NOT NULL DEFAULT FALSE,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_playgrounds_owner ON playgrounds (owner_user_id);
CREATE INDEX IF NOT EXISTS idx_playgrounds_code ON playgrounds (UPPER(code));

CREATE TABLE IF NOT EXISTS playground_votes (
	playground_id TEXT NOT NULL REFERENCES playgrounds(id) ON DELETE CASCADE,
	user_id TEXT NOT NULL REFERENCES grounded_users(id) ON DELETE CASCADE,
	score INTEGER NOT NULL CHECK (score IN (-1, 1)),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	PRIMARY KEY (playground_id, user_id)
);

CREATE TABLE IF NOT EXISTS playground_reports (
	id BIGSERIAL PRIMARY KEY,
	playground_id TEXT NOT NULL REFERENCES playgrounds(id) ON DELETE CASCADE,
	reporter_user_id TEXT NOT NULL REFERENCES grounded_users(id) ON DELETE CASCADE,
	reason_id INTEGER NOT NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
`
	_, err := s.pool.Exec(ctx, ddl)
	return err
}

func (s *pgStore) UpsertUser(ctx context.Context, id XBLIdentity) (SaveUser, error) {
	now := s.now().UTC()
	candidateID := newObjectID()
	name := strings.TrimSpace(id.Gamertag)
	if name == "" {
		name = "Player"
	}
	var u SaveUser
	var createdAt, updatedAt time.Time
	err := s.pool.QueryRow(ctx, `
INSERT INTO grounded_users (id, account_id, xuid, pxuid, name, created_at, updated_at)
VALUES ($1, $2, $3, $3, $4, $5, $5)
ON CONFLICT (xuid) DO UPDATE SET
	account_id = CASE WHEN EXCLUDED.account_id <> '' THEN EXCLUDED.account_id ELSE grounded_users.account_id END,
	name = CASE WHEN EXCLUDED.name <> '' THEN EXCLUDED.name ELSE grounded_users.name END,
	updated_at = EXCLUDED.updated_at
RETURNING id, account_id, xuid, pxuid, name, created_at, updated_at
`, candidateID, id.AccountID, id.XUID, name, now).Scan(
		&u.ID, &u.AccountID, &u.XUID, &u.PXUID, &u.Name, &createdAt, &updatedAt,
	)
	if err != nil {
		return SaveUser{}, err
	}
	u.CreatedAt = formatTime(createdAt)
	u.UpdatedAt = formatTime(updatedAt)
	return u, nil
}

func (s *pgStore) upsertPlaceholderUserTx(ctx context.Context, tx pgx.Tx, xuid, name string) (SaveUser, error) {
	now := s.now().UTC()
	candidateID := newObjectID()
	name = strings.TrimSpace(name)
	if name == "" {
		name = xuid
	}
	var u SaveUser
	var createdAt, updatedAt time.Time
	err := tx.QueryRow(ctx, `
INSERT INTO grounded_users (id, account_id, xuid, pxuid, name, created_at, updated_at)
VALUES ($1, '', $2, $2, $3, $4, $4)
ON CONFLICT (xuid) DO UPDATE SET
	name = CASE WHEN grounded_users.name = '' OR grounded_users.name = grounded_users.xuid THEN EXCLUDED.name ELSE grounded_users.name END,
	updated_at = EXCLUDED.updated_at
RETURNING id, account_id, xuid, pxuid, name, created_at, updated_at
`, candidateID, xuid, name, now).Scan(
		&u.ID, &u.AccountID, &u.XUID, &u.PXUID, &u.Name, &createdAt, &updatedAt,
	)
	if err != nil {
		return SaveUser{}, err
	}
	u.CreatedAt = formatTime(createdAt)
	u.UpdatedAt = formatTime(updatedAt)
	return u, nil
}

func (s *pgStore) effectiveState(state, currentHostID string, heartbeat *time.Time) (string, string) {
	if strings.EqualFold(state, "IDLE") || currentHostID == "" {
		return "IDLE", ""
	}
	if heartbeat == nil || s.now().UTC().Sub(*heartbeat) > s.lockTTL {
		return "IDLE", ""
	}
	return state, currentHostID
}

func (s *pgStore) loadSharedSaveByID(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, saveID string) (SharedSave, error) {
	var save SharedSave
	var rawState, rawHost string
	var heartbeat *time.Time
	var createdAt, updatedAt time.Time
	err := q.QueryRow(ctx, `
SELECT id, name, state, current_host_id, host_heartbeat_at, created_at, updated_at
FROM shared_saves WHERE id = $1
`, saveID).Scan(&save.ID, &save.Name, &rawState, &rawHost, &heartbeat, &createdAt, &updatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SharedSave{}, errNotFound
		}
		return SharedSave{}, err
	}
	save.State, save.CurrentHostID = s.effectiveState(rawState, rawHost, heartbeat)
	save.CreatedAt = formatTime(createdAt)
	save.UpdatedAt = formatTime(updatedAt)

	rows, err := q.Query(ctx, `
SELECT m.user_id, m.role, m.created_at, m.updated_at,
       u.id, u.account_id, u.name, u.xuid, u.pxuid, u.created_at, u.updated_at
FROM shared_save_members m
JOIN grounded_users u ON u.id = m.user_id
WHERE m.save_id = $1
ORDER BY CASE WHEN m.role = 'OWNER' THEN 0 ELSE 1 END, m.created_at ASC
`, saveID)
	if err != nil {
		return SharedSave{}, err
	}
	defer rows.Close()

	save.Users = make([]AuthorizedUser, 0)
	for rows.Next() {
		var au AuthorizedUser
		var mCreated, mUpdated, uCreated, uUpdated time.Time
		if err := rows.Scan(
			&au.UserID, &au.Role, &mCreated, &mUpdated,
			&au.User.ID, &au.User.AccountID, &au.User.Name, &au.User.XUID, &au.User.PXUID, &uCreated, &uUpdated,
		); err != nil {
			return SharedSave{}, err
		}
		au.CreatedAt = formatTime(mCreated)
		au.UpdatedAt = formatTime(mUpdated)
		au.User.CreatedAt = formatTime(uCreated)
		au.User.UpdatedAt = formatTime(uUpdated)
		save.Users = append(save.Users, au)
	}
	if err := rows.Err(); err != nil {
		return SharedSave{}, err
	}
	return save, nil
}

func (s *pgStore) ListSharedSaves(ctx context.Context, userID string) ([]SharedSave, error) {
	rows, err := s.pool.Query(ctx, `
SELECT s.id
FROM shared_saves s
JOIN shared_save_members m ON m.save_id = s.id
WHERE m.user_id = $1
ORDER BY s.updated_at DESC
`, userID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]SharedSave, 0, len(ids))
	for _, id := range ids {
		save, err := s.loadSharedSaveByID(ctx, s.pool, id)
		if err != nil {
			if errors.Is(err, errNotFound) {
				continue
			}
			return nil, err
		}
		out = append(out, save)
	}
	return out, nil
}

func (s *pgStore) GetSharedSave(ctx context.Context, saveID, callerUserID string) (SharedSave, error) {
	if err := s.CheckSharedSaveAccess(ctx, saveID, callerUserID, false); err != nil {
		return SharedSave{}, err
	}
	return s.loadSharedSaveByID(ctx, s.pool, saveID)
}

func (s *pgStore) CreateSharedSave(ctx context.Context, caller SaveUser, name string) (SharedSave, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Shared World"
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SharedSave{}, err
	}
	defer tx.Rollback(ctx)

	var owned int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM shared_saves WHERE owner_user_id = $1`, caller.ID).Scan(&owned); err != nil {
		return SharedSave{}, err
	}
	if uint32(owned) >= defaultSharedOwnedSlots {
		return SharedSave{}, errSlotLimit
	}

	now := s.now().UTC()
	saveID := newObjectID()
	if _, err := tx.Exec(ctx, `
INSERT INTO shared_saves (id, name, owner_user_id, state, current_host_id, created_at, updated_at)
VALUES ($1, $2, $3, 'IDLE', '', $4, $4)
`, saveID, name, caller.ID, now); err != nil {
		return SharedSave{}, err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO shared_save_members (save_id, user_id, role, created_at, updated_at)
VALUES ($1, $2, 'OWNER', $3, $3)
`, saveID, caller.ID, now); err != nil {
		return SharedSave{}, err
	}

	save, err := s.loadSharedSaveByID(ctx, tx, saveID)
	if err != nil {
		return SharedSave{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SharedSave{}, err
	}
	return save, nil
}

func (s *pgStore) DeleteSharedSave(ctx context.Context, saveID, callerUserID string) error {
	if err := s.CheckSharedSaveAccess(ctx, saveID, callerUserID, true); err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM shared_saves WHERE id = $1`, saveID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNotFound
	}
	return nil
}

func (s *pgStore) DeleteOwnedSharedSaves(ctx context.Context, callerUserID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `DELETE FROM shared_saves WHERE owner_user_id = $1 RETURNING id`, callerUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *pgStore) StartSharedSaveHost(ctx context.Context, saveID, callerUserID string) (SharedSave, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SharedSave{}, err
	}
	defer tx.Rollback(ctx)

	var state, hostID string
	var heartbeat *time.Time
	err = tx.QueryRow(ctx, `
SELECT state, current_host_id, host_heartbeat_at
FROM shared_saves WHERE id = $1 FOR UPDATE
`, saveID).Scan(&state, &hostID, &heartbeat)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SharedSave{}, errNotFound
		}
		return SharedSave{}, err
	}

	var role string
	if err := tx.QueryRow(ctx, `SELECT role FROM shared_save_members WHERE save_id = $1 AND user_id = $2`, saveID, callerUserID).Scan(&role); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SharedSave{}, errForbidden
		}
		return SharedSave{}, err
	}

	effState, effHost := s.effectiveState(state, hostID, heartbeat)
	if effState != "IDLE" && effHost != "" && effHost != callerUserID {
		return SharedSave{}, errConflict
	}

	now := s.now().UTC()
	if _, err := tx.Exec(ctx, `
UPDATE shared_saves
SET state = 'ACTIVE', current_host_id = $2, host_heartbeat_at = $3, updated_at = $3
WHERE id = $1
`, saveID, callerUserID, now); err != nil {
		return SharedSave{}, err
	}

	save, err := s.loadSharedSaveByID(ctx, tx, saveID)
	if err != nil {
		return SharedSave{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SharedSave{}, err
	}
	return save, nil
}

func (s *pgStore) HeartbeatSharedSaveHost(ctx context.Context, saveID, callerUserID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var state, hostID string
	var heartbeat *time.Time
	err = tx.QueryRow(ctx, `
SELECT state, current_host_id, host_heartbeat_at
FROM shared_saves WHERE id = $1 FOR UPDATE
`, saveID).Scan(&state, &hostID, &heartbeat)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		return err
	}
	var role string
	if err := tx.QueryRow(ctx, `SELECT role FROM shared_save_members WHERE save_id = $1 AND user_id = $2`, saveID, callerUserID).Scan(&role); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errForbidden
		}
		return err
	}
	effState, effHost := s.effectiveState(state, hostID, heartbeat)
	if effState != "IDLE" && effHost != "" && effHost != callerUserID {
		return errConflict
	}

	now := s.now().UTC()
	if _, err := tx.Exec(ctx, `
UPDATE shared_saves
SET state = 'ACTIVE', current_host_id = $2, host_heartbeat_at = $3, updated_at = $3
WHERE id = $1
`, saveID, callerUserID, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *pgStore) StopSharedSaveHost(ctx context.Context, saveID, callerUserID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var hostID string
	err = tx.QueryRow(ctx, `SELECT current_host_id FROM shared_saves WHERE id = $1 FOR UPDATE`, saveID).Scan(&hostID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		return err
	}
	var role string
	if err := tx.QueryRow(ctx, `SELECT role FROM shared_save_members WHERE save_id = $1 AND user_id = $2`, saveID, callerUserID).Scan(&role); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errForbidden
		}
		return err
	}
	if hostID != "" && hostID != callerUserID && role != "OWNER" {
		return errForbidden
	}

	now := s.now().UTC()
	if _, err := tx.Exec(ctx, `
UPDATE shared_saves
SET state = 'IDLE', current_host_id = '', host_heartbeat_at = NULL, updated_at = $2
WHERE id = $1
`, saveID, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *pgStore) AuthorizeSharedSaveUser(ctx context.Context, saveID, callerUserID, targetXUID, targetName string) (SaveUser, SharedSave, error) {
	targetXUID = strings.TrimSpace(targetXUID)
	if targetXUID == "" {
		return SaveUser{}, SharedSave{}, errInvalidInput
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SaveUser{}, SharedSave{}, err
	}
	defer tx.Rollback(ctx)

	var ownerID string
	if err := tx.QueryRow(ctx, `SELECT owner_user_id FROM shared_saves WHERE id = $1 FOR UPDATE`, saveID).Scan(&ownerID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SaveUser{}, SharedSave{}, errNotFound
		}
		return SaveUser{}, SharedSave{}, err
	}
	if ownerID != callerUserID {
		return SaveUser{}, SharedSave{}, errForbidden
	}

	target, err := s.upsertPlaceholderUserTx(ctx, tx, targetXUID, targetName)
	if err != nil {
		return SaveUser{}, SharedSave{}, err
	}

	var memberCount int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM shared_save_members WHERE save_id = $1 AND role = 'MEMBER'`, saveID).Scan(&memberCount); err != nil {
		return SaveUser{}, SharedSave{}, err
	}
	var exists bool
	_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM shared_save_members WHERE save_id = $1 AND user_id = $2)`, saveID, target.ID).Scan(&exists)
	if !exists && uint32(memberCount) >= defaultSharedMemberSlots {
		return SaveUser{}, SharedSave{}, errSlotLimit
	}

	now := s.now().UTC()
	if !exists {
		if _, err := tx.Exec(ctx, `
INSERT INTO shared_save_members (save_id, user_id, role, created_at, updated_at)
VALUES ($1, $2, 'MEMBER', $3, $3)
`, saveID, target.ID, now); err != nil {
			return SaveUser{}, SharedSave{}, err
		}
		_, _ = tx.Exec(ctx, `UPDATE shared_saves SET updated_at = $2 WHERE id = $1`, saveID, now)
	}

	save, err := s.loadSharedSaveByID(ctx, tx, saveID)
	if err != nil {
		return SaveUser{}, SharedSave{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SaveUser{}, SharedSave{}, err
	}
	return target, save, nil
}

func (s *pgStore) DeauthorizeSharedSaveUser(ctx context.Context, saveID, callerUserID, targetXUID string) (SaveUser, SharedSave, error) {
	targetXUID = strings.TrimSpace(targetXUID)
	if targetXUID == "" {
		return SaveUser{}, SharedSave{}, errInvalidInput
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SaveUser{}, SharedSave{}, err
	}
	defer tx.Rollback(ctx)

	var ownerID string
	if err := tx.QueryRow(ctx, `SELECT owner_user_id FROM shared_saves WHERE id = $1 FOR UPDATE`, saveID).Scan(&ownerID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SaveUser{}, SharedSave{}, errNotFound
		}
		return SaveUser{}, SharedSave{}, err
	}
	if ownerID != callerUserID {
		return SaveUser{}, SharedSave{}, errForbidden
	}

	var target SaveUser
	var createdAt, updatedAt time.Time
	err = tx.QueryRow(ctx, `SELECT id, account_id, xuid, pxuid, name, created_at, updated_at FROM grounded_users WHERE xuid = $1`, targetXUID).Scan(
		&target.ID, &target.AccountID, &target.XUID, &target.PXUID, &target.Name, &createdAt, &updatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SaveUser{}, SharedSave{}, errNotFound
		}
		return SaveUser{}, SharedSave{}, err
	}
	target.CreatedAt = formatTime(createdAt)
	target.UpdatedAt = formatTime(updatedAt)

	if target.ID == ownerID {
		return SaveUser{}, SharedSave{}, errForbidden
	}

	if _, err := tx.Exec(ctx, `DELETE FROM shared_save_members WHERE save_id = $1 AND user_id = $2`, saveID, target.ID); err != nil {
		return SaveUser{}, SharedSave{}, err
	}
	now := s.now().UTC()
	_, _ = tx.Exec(ctx, `
UPDATE shared_saves
SET state = CASE WHEN current_host_id = $2 THEN 'IDLE' ELSE state END,
    current_host_id = CASE WHEN current_host_id = $2 THEN '' ELSE current_host_id END,
    host_heartbeat_at = CASE WHEN current_host_id = $2 THEN NULL ELSE host_heartbeat_at END,
    updated_at = $3
WHERE id = $1
`, saveID, target.ID, now)

	save, err := s.loadSharedSaveByID(ctx, tx, saveID)
	if err != nil {
		return SaveUser{}, SharedSave{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SaveUser{}, SharedSave{}, err
	}
	return target, save, nil
}

func (s *pgStore) LeaveSharedSave(ctx context.Context, saveID, callerUserID string) (SharedSave, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SharedSave{}, err
	}
	defer tx.Rollback(ctx)

	var ownerID string
	if err := tx.QueryRow(ctx, `SELECT owner_user_id FROM shared_saves WHERE id = $1 FOR UPDATE`, saveID).Scan(&ownerID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SharedSave{}, errNotFound
		}
		return SharedSave{}, err
	}
	if ownerID == callerUserID {
		return SharedSave{}, errForbidden
	}
	tag, err := tx.Exec(ctx, `DELETE FROM shared_save_members WHERE save_id = $1 AND user_id = $2`, saveID, callerUserID)
	if err != nil {
		return SharedSave{}, err
	}
	if tag.RowsAffected() == 0 {
		return SharedSave{}, errNotFound
	}
	now := s.now().UTC()
	_, _ = tx.Exec(ctx, `
UPDATE shared_saves
SET state = CASE WHEN current_host_id = $2 THEN 'IDLE' ELSE state END,
    current_host_id = CASE WHEN current_host_id = $2 THEN '' ELSE current_host_id END,
    host_heartbeat_at = CASE WHEN current_host_id = $2 THEN NULL ELSE host_heartbeat_at END,
    updated_at = $3
WHERE id = $1
`, saveID, callerUserID, now)

	save, err := s.loadSharedSaveByID(ctx, tx, saveID)
	if err != nil {
		return SharedSave{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SharedSave{}, err
	}
	return save, nil
}

func (s *pgStore) CheckSharedSaveAccess(ctx context.Context, saveID, callerUserID string, requireOwner bool) error {
	var ownerID string
	if err := s.pool.QueryRow(ctx, `SELECT owner_user_id FROM shared_saves WHERE id = $1`, saveID).Scan(&ownerID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		return err
	}
	if requireOwner {
		if ownerID != callerUserID {
			return errForbidden
		}
		return nil
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM shared_save_members WHERE save_id = $1 AND user_id = $2)`, saveID, callerUserID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return errForbidden
	}
	return nil
}

func (s *pgStore) TouchSharedSaveStorage(ctx context.Context, saveID string) (bool, string, error) {
	var hadStorage bool
	var ownerAccountID string
	err := s.pool.QueryRow(ctx, `
SELECT s.has_storage, u.account_id
FROM shared_saves s
JOIN grounded_users u ON u.id = s.owner_user_id
WHERE s.id = $1
`, saveID).Scan(&hadStorage, &ownerAccountID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, "", errNotFound
		}
		return false, "", err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE shared_saves SET has_storage = TRUE, updated_at = $2 WHERE id = $1`, saveID, s.now().UTC()); err != nil {
		return false, "", err
	}
	return !hadStorage, ownerAccountID, nil
}

// ---------- Playgrounds (PG) ----------

const playgroundSelectCols = `
	p.id, p.owner_user_id, u.name AS author_name, p.name, p.description, p.code, p.genre, p.player_count,
	p.hidden, p.version, p.theme, p.downloads, p.has_storage, p.created_at, p.updated_at,
	COALESCE((SELECT COUNT(*) FROM playground_votes v WHERE v.playground_id = p.id AND v.score = 1), 0) AS upvotes,
	COALESCE((SELECT COUNT(*) FROM playground_votes v WHERE v.playground_id = p.id AND v.score = -1), 0) AS downvotes,
	COALESCE((SELECT v.score FROM playground_votes v WHERE v.playground_id = p.id AND v.user_id = $1), 0) AS caller_rating
`

func scanPlayground(row pgx.Row) (Playground, error) {
	var p Playground
	var createdAt, updatedAt time.Time
	err := row.Scan(
		&p.ID, &p.OwnerUserID, &p.AuthorName, &p.Name, &p.Description, &p.Code, &p.Genre, &p.PlayerCount,
		&p.Hidden, &p.Version, &p.Theme, &p.Downloads, &p.HasStorage, &createdAt, &updatedAt,
		&p.Upvotes, &p.Downvotes, &p.CallerRating,
	)
	if err != nil {
		return Playground{}, err
	}
	p.Users = []string{p.OwnerUserID}
	p.WeightedRating = p.Upvotes - p.Downvotes
	p.CreatedAt = formatTime(createdAt)
	p.UpdatedAt = formatTime(updatedAt)
	return p, nil
}

func (s *pgStore) ListPlaygrounds(ctx context.Context, ownerUserID string) ([]Playground, error) {
	rows, err := s.pool.Query(ctx, `
SELECT `+playgroundSelectCols+`
FROM playgrounds p
JOIN grounded_users u ON u.id = p.owner_user_id
WHERE p.owner_user_id = $1
ORDER BY p.updated_at DESC
`, ownerUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Playground, 0)
	for rows.Next() {
		p, err := scanPlayground(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *pgStore) GetPlaygroundByID(ctx context.Context, playgroundID, callerUserID string) (Playground, error) {
	p, err := scanPlayground(s.pool.QueryRow(ctx, `
SELECT `+playgroundSelectCols+`
FROM playgrounds p
JOIN grounded_users u ON u.id = p.owner_user_id
WHERE p.id = $2
`, callerUserID, playgroundID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Playground{}, errNotFound
		}
		return Playground{}, err
	}
	if p.Hidden && p.OwnerUserID != callerUserID {
		return Playground{}, errNotFound
	}
	return p, nil
}

func (s *pgStore) GetPlaygroundByCode(ctx context.Context, code, callerUserID string, incDownloads bool) (Playground, error) {
	norm := normalizeCode(code)
	if norm == "" {
		return Playground{}, errInvalidInput
	}
	p, err := scanPlayground(s.pool.QueryRow(ctx, `
SELECT `+playgroundSelectCols+`
FROM playgrounds p
JOIN grounded_users u ON u.id = p.owner_user_id
WHERE UPPER(p.code) = $2
`, callerUserID, norm))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Playground{}, errNotFound
		}
		return Playground{}, err
	}
	if p.Hidden && p.OwnerUserID != callerUserID {
		return Playground{}, errNotFound
	}
	if incDownloads {
		if err := s.pool.QueryRow(ctx, `UPDATE playgrounds SET downloads = downloads + 1 WHERE id = $1 RETURNING downloads`, p.ID).Scan(&p.Downloads); err != nil {
			return Playground{}, err
		}
	}
	return p, nil
}

func (s *pgStore) CreatePlayground(ctx context.Context, caller SaveUser, name, description string, genre, playerCount int32) (Playground, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Playground"
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Playground{}, err
	}
	defer tx.Rollback(ctx)

	var owned int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM playgrounds WHERE owner_user_id = $1`, caller.ID).Scan(&owned); err != nil {
		return Playground{}, err
	}
	if uint32(owned) >= defaultPlaygroundOwnedSlots {
		return Playground{}, errSlotLimit
	}

	now := s.now().UTC()
	pgID := newObjectID()
	var code string
	for attempt := 0; attempt < 8; attempt++ {
		code = newShareCode()
		var exists bool
		_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM playgrounds WHERE UPPER(code) = $1)`, code).Scan(&exists)
		if !exists {
			break
		}
	}

	if _, err := tx.Exec(ctx, `
INSERT INTO playgrounds (id, owner_user_id, name, description, code, genre, player_count, hidden, version, theme, downloads, has_storage, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, FALSE, 1, '', 0, FALSE, $8, $8)
`, pgID, caller.ID, name, description, code, genre, playerCount, now); err != nil {
		return Playground{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Playground{}, err
	}
	return s.GetPlaygroundByID(ctx, pgID, caller.ID)
}

func (s *pgStore) UpdatePlayground(ctx context.Context, playgroundID, callerUserID, name, description string, genre, playerCount int32) error {
	var ownerID string
	if err := s.pool.QueryRow(ctx, `SELECT owner_user_id FROM playgrounds WHERE id = $1`, playgroundID).Scan(&ownerID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		return err
	}
	if ownerID != callerUserID {
		return errForbidden
	}
	_, err := s.pool.Exec(ctx, `
UPDATE playgrounds
SET name = CASE WHEN $2 <> '' THEN $2 ELSE name END,
    description = $3,
    genre = $4,
    player_count = $5,
    updated_at = $6
WHERE id = $1
`, playgroundID, strings.TrimSpace(name), description, genre, playerCount, s.now().UTC())
	return err
}

func (s *pgStore) DeletePlayground(ctx context.Context, playgroundID, callerUserID string) error {
	var ownerID string
	if err := s.pool.QueryRow(ctx, `SELECT owner_user_id FROM playgrounds WHERE id = $1`, playgroundID).Scan(&ownerID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		return err
	}
	if ownerID != callerUserID {
		return errForbidden
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM playgrounds WHERE id = $1`, playgroundID)
	return err
}

func (s *pgStore) DeleteOwnedPlaygrounds(ctx context.Context, callerUserID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `DELETE FROM playgrounds WHERE owner_user_id = $1 RETURNING id`, callerUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *pgStore) SetPlaygroundStorageVersion(ctx context.Context, playgroundID, callerUserID string, version int32, hasStorage bool) (bool, error) {
	var ownerID string
	var hadStorage bool
	if err := s.pool.QueryRow(ctx, `SELECT owner_user_id, has_storage FROM playgrounds WHERE id = $1`, playgroundID).Scan(&ownerID, &hadStorage); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, errNotFound
		}
		return false, err
	}
	if ownerID != callerUserID {
		return false, errForbidden
	}
	if version > 0 {
		if _, err := s.pool.Exec(ctx, `UPDATE playgrounds SET version = $2, has_storage = $3, updated_at = $4 WHERE id = $1`, playgroundID, version, hasStorage, s.now().UTC()); err != nil {
			return false, err
		}
		return hasStorage && !hadStorage, nil
	}
	if _, err := s.pool.Exec(ctx, `UPDATE playgrounds SET has_storage = $2, updated_at = $3 WHERE id = $1`, playgroundID, hasStorage, s.now().UTC()); err != nil {
		return false, err
	}
	return hasStorage && !hadStorage, nil
}

func (s *pgStore) GetPlaygroundVersions(ctx context.Context, codes []string) ([]PlaygroundVersion, error) {
	norm := make([]string, 0, len(codes))
	for _, c := range codes {
		if nc := normalizeCode(c); nc != "" {
			norm = append(norm, nc)
		}
	}
	if len(norm) == 0 {
		return []PlaygroundVersion{}, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT code, version FROM playgrounds WHERE UPPER(code) = ANY($1) AND hidden = FALSE`, norm)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]PlaygroundVersion, 0)
	for rows.Next() {
		var pv PlaygroundVersion
		if err := rows.Scan(&pv.Code, &pv.Version); err != nil {
			return nil, err
		}
		out = append(out, pv)
	}
	return out, rows.Err()
}

func (s *pgStore) SearchPlaygrounds(ctx context.Context, callerUserID string, p PlaygroundSearchParams) ([]Playground, error) {
	count := p.Count
	if count <= 0 {
		count = 10
	}
	if count > 50 {
		count = 50
	}
	page := p.Page
	if page < 0 {
		page = 0
	}
	offset := page * count

	args := []any{callerUserID}
	where := []string{"p.hidden = FALSE", "p.has_storage = TRUE"}
	if p.Genre > 0 {
		args = append(args, p.Genre)
		where = append(where, fmt.Sprintf("p.genre = $%d", len(args)))
	}
	if p.PlayerCount > 1 {
		args = append(args, p.PlayerCount)
		where = append(where, fmt.Sprintf("p.player_count = $%d", len(args)))
	}
	if q := strings.TrimSpace(p.Name); q != "" {
		args = append(args, "%"+q+"%")
		where = append(where, fmt.Sprintf("(p.name ILIKE $%d OR p.description ILIKE $%d OR p.code ILIKE $%d)", len(args), len(args), len(args)))
	}

	var orderBy string
	switch strings.ToLower(strings.TrimSpace(p.Type)) {
	case "new":
		orderBy = "sub.created_at DESC"
	case "recent":
		orderBy = "(CASE WHEN sub.updated_at >= NOW() - INTERVAL '7 days' THEN 1 ELSE 0 END) DESC, (sub.upvotes - sub.downvotes) DESC, sub.downloads DESC, sub.updated_at DESC"
	case "monthly":
		orderBy = "(CASE WHEN sub.updated_at >= NOW() - INTERVAL '30 days' THEN 1 ELSE 0 END) DESC, (sub.upvotes - sub.downvotes) DESC, sub.downloads DESC, sub.updated_at DESC"
	default: // "downloads" / all-time best
		orderBy = "sub.downloads DESC, (sub.upvotes - sub.downvotes) DESC, sub.created_at DESC"
	}

	args = append(args, count, offset)
	query := fmt.Sprintf(`
SELECT * FROM (
	SELECT %s
	FROM playgrounds p
	JOIN grounded_users u ON u.id = p.owner_user_id
	WHERE %s
) sub
ORDER BY %s
LIMIT $%d OFFSET $%d
`, playgroundSelectCols, strings.Join(where, " AND "), orderBy, len(args)-1, len(args))

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Playground, 0)
	for rows.Next() {
		pg, err := scanPlayground(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, pg)
	}
	return out, rows.Err()
}

func (s *pgStore) VotePlayground(ctx context.Context, code, callerUserID string, score int32) (VoteOutcome, error) {
	norm := normalizeCode(code)
	if norm == "" {
		return VoteOutcome{}, errInvalidInput
	}
	var out VoteOutcome
	if err := s.pool.QueryRow(ctx, `
SELECT p.id, p.owner_user_id, u.account_id
FROM playgrounds p
JOIN grounded_users u ON u.id = p.owner_user_id
WHERE UPPER(p.code) = $1 AND p.hidden = FALSE
`, norm).Scan(&out.PlaygroundID, &out.OwnerUserID, &out.OwnerAccountID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return VoteOutcome{}, errNotFound
		}
		return VoteOutcome{}, err
	}
	if score == 0 {
		_, err := s.pool.Exec(ctx, `DELETE FROM playground_votes WHERE playground_id = $1 AND user_id = $2`, out.PlaygroundID, callerUserID)
		return out, err
	}
	if score > 0 {
		score = 1
	} else {
		score = -1
	}
	_, err := s.pool.Exec(ctx, `
INSERT INTO playground_votes (playground_id, user_id, score, updated_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (playground_id, user_id) DO UPDATE SET score = EXCLUDED.score, updated_at = EXCLUDED.updated_at
`, out.PlaygroundID, callerUserID, score, s.now().UTC())
	return out, err
}

func (s *pgStore) ReportPlayground(ctx context.Context, code, callerUserID string, reasonID int32) error {
	norm := normalizeCode(code)
	if norm == "" {
		return errInvalidInput
	}
	var pgID string
	if err := s.pool.QueryRow(ctx, `SELECT id FROM playgrounds WHERE UPPER(code) = $1`, norm).Scan(&pgID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		return err
	}
	_, err := s.pool.Exec(ctx, `
INSERT INTO playground_reports (playground_id, reporter_user_id, reason_id, created_at)
VALUES ($1, $2, $3, $4)
`, pgID, callerUserID, reasonID, s.now().UTC())
	return err
}

func (s *pgStore) EraseAccount(ctx context.Context, accountID string) ([]string, []string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback(ctx)

	var userIDs []string
	rows, err := tx.Query(ctx, `SELECT id FROM grounded_users WHERE account_id = $1`, accountID)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, nil, err
		}
		userIDs = append(userIDs, id)
	}
	rows.Close()
	if len(userIDs) == 0 {
		return nil, nil, nil
	}

	var sharedIDs, pgIDs []string
	sRows, err := tx.Query(ctx, `SELECT id FROM shared_saves WHERE owner_user_id = ANY($1)`, userIDs)
	if err != nil {
		return nil, nil, err
	}
	for sRows.Next() {
		var id string
		if err := sRows.Scan(&id); err != nil {
			sRows.Close()
			return nil, nil, err
		}
		sharedIDs = append(sharedIDs, id)
	}
	sRows.Close()

	pRows, err := tx.Query(ctx, `SELECT id FROM playgrounds WHERE owner_user_id = ANY($1)`, userIDs)
	if err != nil {
		return nil, nil, err
	}
	for pRows.Next() {
		var id string
		if err := pRows.Scan(&id); err != nil {
			pRows.Close()
			return nil, nil, err
		}
		pgIDs = append(pgIDs, id)
	}
	pRows.Close()

	// Release any active host locks held by this account on saves owned by others.
	_, _ = tx.Exec(ctx, `
UPDATE shared_saves
SET state = 'IDLE', current_host_id = '', host_heartbeat_at = NULL
WHERE current_host_id = ANY($1)
`, userIDs)

	if _, err := tx.Exec(ctx, `DELETE FROM grounded_users WHERE id = ANY($1)`, userIDs); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, nil, err
	}
	return sharedIDs, pgIDs, nil
}

// ---------- In-Memory Store (for unit tests & dev) ----------

type memSharedSave struct {
	id          string
	name        string
	ownerUserID string
	state       string
	hostID      string
	heartbeat   *time.Time
	hasStorage  bool
	members     map[string]memMember
	createdAt   time.Time
	updatedAt   time.Time
}

type memMember struct {
	role      string
	createdAt time.Time
	updatedAt time.Time
}

type memPlayground struct {
	id          string
	ownerUserID string
	name        string
	description string
	code        string
	genre       int32
	playerCount int32
	hidden      bool
	version     int32
	theme       string
	downloads   int32
	hasStorage  bool
	votes       map[string]int32
	reports     []int32
	createdAt   time.Time
	updatedAt   time.Time
}

type memStore struct {
	mu          sync.RWMutex
	lockTTL     time.Duration
	now         func() time.Time
	usersByID   map[string]*SaveUser
	usersByXUID map[string]*SaveUser
	shared      map[string]*memSharedSave
	playgrounds map[string]*memPlayground
}

func newMemStore(lockTTL time.Duration) *memStore {
	if lockTTL <= 0 {
		lockTTL = defaultHostLockTTL
	}
	return &memStore{
		lockTTL:     lockTTL,
		now:         time.Now,
		usersByID:   make(map[string]*SaveUser),
		usersByXUID: make(map[string]*SaveUser),
		shared:      make(map[string]*memSharedSave),
		playgrounds: make(map[string]*memPlayground),
	}
}

func (m *memStore) Close()                      {}
func (m *memStore) Ping(context.Context) error  { return nil }

func (m *memStore) UpsertUser(_ context.Context, id XBLIdentity) (SaveUser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := formatTime(m.now().UTC())
	name := strings.TrimSpace(id.Gamertag)
	if name == "" {
		name = "Player"
	}
	if u, ok := m.usersByXUID[id.XUID]; ok {
		if id.AccountID != "" {
			u.AccountID = id.AccountID
		}
		if name != "" {
			u.Name = name
		}
		u.UpdatedAt = now
		return *u, nil
	}
	u := &SaveUser{
		ID:        newObjectID(),
		AccountID: id.AccountID,
		Name:      name,
		XUID:      id.XUID,
		PXUID:     id.XUID,
		CreatedAt: now,
		UpdatedAt: now,
	}
	m.usersByID[u.ID] = u
	m.usersByXUID[u.XUID] = u
	return *u, nil
}

func (m *memStore) effectiveStateLocked(ms *memSharedSave) (string, string) {
	if strings.EqualFold(ms.state, "IDLE") || ms.hostID == "" {
		return "IDLE", ""
	}
	if ms.heartbeat == nil || m.now().UTC().Sub(*ms.heartbeat) > m.lockTTL {
		return "IDLE", ""
	}
	return ms.state, ms.hostID
}

func (m *memStore) toSharedSaveLocked(ms *memSharedSave) SharedSave {
	st, host := m.effectiveStateLocked(ms)
	users := make([]AuthorizedUser, 0, len(ms.members))
	for uid, mem := range ms.members {
		u, ok := m.usersByID[uid]
		if !ok {
			continue
		}
		users = append(users, AuthorizedUser{
			UserID:    uid,
			User:      *u,
			Role:      mem.role,
			CreatedAt: formatTime(mem.createdAt),
			UpdatedAt: formatTime(mem.updatedAt),
		})
	}
	sort.Slice(users, func(i, j int) bool {
		if users[i].Role != users[j].Role {
			return users[i].Role == "OWNER"
		}
		return users[i].CreatedAt < users[j].CreatedAt
	})
	return SharedSave{
		ID:            ms.id,
		Name:          ms.name,
		Users:         users,
		CurrentHostID: host,
		State:         st,
		CreatedAt:     formatTime(ms.createdAt),
		UpdatedAt:     formatTime(ms.updatedAt),
	}
}

func (m *memStore) ListSharedSaves(_ context.Context, userID string) ([]SharedSave, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]SharedSave, 0)
	for _, ms := range m.shared {
		if _, ok := ms.members[userID]; ok {
			out = append(out, m.toSharedSaveLocked(ms))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out, nil
}

func (m *memStore) GetSharedSave(_ context.Context, saveID, callerUserID string) (SharedSave, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ms, ok := m.shared[saveID]
	if !ok {
		return SharedSave{}, errNotFound
	}
	if _, ok := ms.members[callerUserID]; !ok {
		return SharedSave{}, errForbidden
	}
	return m.toSharedSaveLocked(ms), nil
}

func (m *memStore) CreateSharedSave(_ context.Context, caller SaveUser, name string) (SharedSave, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Shared World"
	}
	var owned uint32
	for _, ms := range m.shared {
		if ms.ownerUserID == caller.ID {
			owned++
		}
	}
	if owned >= defaultSharedOwnedSlots {
		return SharedSave{}, errSlotLimit
	}
	now := m.now().UTC()
	ms := &memSharedSave{
		id:          newObjectID(),
		name:        name,
		ownerUserID: caller.ID,
		state:       "IDLE",
		members: map[string]memMember{
			caller.ID: {role: "OWNER", createdAt: now, updatedAt: now},
		},
		createdAt: now,
		updatedAt: now,
	}
	m.shared[ms.id] = ms
	return m.toSharedSaveLocked(ms), nil
}

func (m *memStore) DeleteSharedSave(_ context.Context, saveID, callerUserID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, ok := m.shared[saveID]
	if !ok {
		return errNotFound
	}
	if ms.ownerUserID != callerUserID {
		return errForbidden
	}
	delete(m.shared, saveID)
	return nil
}

func (m *memStore) DeleteOwnedSharedSaves(_ context.Context, callerUserID string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []string
	for id, ms := range m.shared {
		if ms.ownerUserID == callerUserID {
			ids = append(ids, id)
			delete(m.shared, id)
		}
	}
	return ids, nil
}

func (m *memStore) StartSharedSaveHost(_ context.Context, saveID, callerUserID string) (SharedSave, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, ok := m.shared[saveID]
	if !ok {
		return SharedSave{}, errNotFound
	}
	if _, ok := ms.members[callerUserID]; !ok {
		return SharedSave{}, errForbidden
	}
	st, host := m.effectiveStateLocked(ms)
	if st != "IDLE" && host != "" && host != callerUserID {
		return SharedSave{}, errConflict
	}
	now := m.now().UTC()
	ms.state = "ACTIVE"
	ms.hostID = callerUserID
	ms.heartbeat = &now
	ms.updatedAt = now
	return m.toSharedSaveLocked(ms), nil
}

func (m *memStore) HeartbeatSharedSaveHost(_ context.Context, saveID, callerUserID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, ok := m.shared[saveID]
	if !ok {
		return errNotFound
	}
	if _, ok := ms.members[callerUserID]; !ok {
		return errForbidden
	}
	st, host := m.effectiveStateLocked(ms)
	if st != "IDLE" && host != "" && host != callerUserID {
		return errConflict
	}
	now := m.now().UTC()
	ms.state = "ACTIVE"
	ms.hostID = callerUserID
	ms.heartbeat = &now
	ms.updatedAt = now
	return nil
}

func (m *memStore) StopSharedSaveHost(_ context.Context, saveID, callerUserID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, ok := m.shared[saveID]
	if !ok {
		return errNotFound
	}
	mem, ok := ms.members[callerUserID]
	if !ok {
		return errForbidden
	}
	if ms.hostID != "" && ms.hostID != callerUserID && mem.role != "OWNER" {
		return errForbidden
	}
	ms.state = "IDLE"
	ms.hostID = ""
	ms.heartbeat = nil
	ms.updatedAt = m.now().UTC()
	return nil
}

func (m *memStore) AuthorizeSharedSaveUser(_ context.Context, saveID, callerUserID, targetXUID, targetName string) (SaveUser, SharedSave, error) {
	targetXUID = strings.TrimSpace(targetXUID)
	if targetXUID == "" {
		return SaveUser{}, SharedSave{}, errInvalidInput
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, ok := m.shared[saveID]
	if !ok {
		return SaveUser{}, SharedSave{}, errNotFound
	}
	if ms.ownerUserID != callerUserID {
		return SaveUser{}, SharedSave{}, errForbidden
	}
	now := m.now().UTC()
	target, ok := m.usersByXUID[targetXUID]
	if !ok {
		name := strings.TrimSpace(targetName)
		if name == "" {
			name = targetXUID
		}
		target = &SaveUser{
			ID:        newObjectID(),
			Name:      name,
			XUID:      targetXUID,
			PXUID:     targetXUID,
			CreatedAt: formatTime(now),
			UpdatedAt: formatTime(now),
		}
		m.usersByID[target.ID] = target
		m.usersByXUID[targetXUID] = target
	}
	if _, exists := ms.members[target.ID]; !exists {
		if uint32(len(ms.members)-1) >= defaultSharedMemberSlots {
			return SaveUser{}, SharedSave{}, errSlotLimit
		}
		ms.members[target.ID] = memMember{role: "MEMBER", createdAt: now, updatedAt: now}
		ms.updatedAt = now
	}
	return *target, m.toSharedSaveLocked(ms), nil
}

func (m *memStore) DeauthorizeSharedSaveUser(_ context.Context, saveID, callerUserID, targetXUID string) (SaveUser, SharedSave, error) {
	targetXUID = strings.TrimSpace(targetXUID)
	if targetXUID == "" {
		return SaveUser{}, SharedSave{}, errInvalidInput
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, ok := m.shared[saveID]
	if !ok {
		return SaveUser{}, SharedSave{}, errNotFound
	}
	if ms.ownerUserID != callerUserID {
		return SaveUser{}, SharedSave{}, errForbidden
	}
	target, ok := m.usersByXUID[targetXUID]
	if !ok {
		return SaveUser{}, SharedSave{}, errNotFound
	}
	if target.ID == ms.ownerUserID {
		return SaveUser{}, SharedSave{}, errForbidden
	}
	delete(ms.members, target.ID)
	if ms.hostID == target.ID {
		ms.state = "IDLE"
		ms.hostID = ""
		ms.heartbeat = nil
	}
	ms.updatedAt = m.now().UTC()
	return *target, m.toSharedSaveLocked(ms), nil
}

func (m *memStore) LeaveSharedSave(_ context.Context, saveID, callerUserID string) (SharedSave, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, ok := m.shared[saveID]
	if !ok {
		return SharedSave{}, errNotFound
	}
	if ms.ownerUserID == callerUserID {
		return SharedSave{}, errForbidden
	}
	if _, ok := ms.members[callerUserID]; !ok {
		return SharedSave{}, errNotFound
	}
	delete(ms.members, callerUserID)
	if ms.hostID == callerUserID {
		ms.state = "IDLE"
		ms.hostID = ""
		ms.heartbeat = nil
	}
	ms.updatedAt = m.now().UTC()
	return m.toSharedSaveLocked(ms), nil
}

func (m *memStore) CheckSharedSaveAccess(_ context.Context, saveID, callerUserID string, requireOwner bool) error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ms, ok := m.shared[saveID]
	if !ok {
		return errNotFound
	}
	if requireOwner {
		if ms.ownerUserID != callerUserID {
			return errForbidden
		}
		return nil
	}
	if _, ok := ms.members[callerUserID]; !ok {
		return errForbidden
	}
	return nil
}

func (m *memStore) TouchSharedSaveStorage(_ context.Context, saveID string) (bool, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ms, ok := m.shared[saveID]
	if !ok {
		return false, "", errNotFound
	}
	first := !ms.hasStorage
	ms.hasStorage = true
	ms.updatedAt = m.now().UTC()
	ownerAcct := ""
	if u, ok := m.usersByID[ms.ownerUserID]; ok {
		ownerAcct = u.AccountID
	}
	return first, ownerAcct, nil
}

func (m *memStore) toPlaygroundLocked(mp *memPlayground, callerUserID string) Playground {
	var up, down int32
	for _, s := range mp.votes {
		if s > 0 {
			up++
		} else if s < 0 {
			down++
		}
	}
	author := ""
	if u, ok := m.usersByID[mp.ownerUserID]; ok {
		author = u.Name
	}
	return Playground{
		Users:          []string{mp.ownerUserID},
		ID:             mp.id,
		Name:           mp.name,
		Description:    mp.description,
		Code:           mp.code,
		Hidden:         mp.hidden,
		Version:        mp.version,
		Theme:          mp.theme,
		CreatedAt:      formatTime(mp.createdAt),
		UpdatedAt:      formatTime(mp.updatedAt),
		Downloads:      mp.downloads,
		OwnerUserID:    mp.ownerUserID,
		AuthorName:     author,
		Genre:          mp.genre,
		PlayerCount:    mp.playerCount,
		Upvotes:        up,
		Downvotes:      down,
		WeightedRating: up - down,
		CallerRating:   mp.votes[callerUserID],
		HasStorage:     mp.hasStorage,
	}
}

func (m *memStore) ListPlaygrounds(_ context.Context, ownerUserID string) ([]Playground, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Playground, 0)
	for _, mp := range m.playgrounds {
		if mp.ownerUserID == ownerUserID {
			out = append(out, m.toPlaygroundLocked(mp, ownerUserID))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out, nil
}

func (m *memStore) GetPlaygroundByID(_ context.Context, playgroundID, callerUserID string) (Playground, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mp, ok := m.playgrounds[playgroundID]
	if !ok || (mp.hidden && mp.ownerUserID != callerUserID) {
		return Playground{}, errNotFound
	}
	return m.toPlaygroundLocked(mp, callerUserID), nil
}

func (m *memStore) GetPlaygroundByCode(_ context.Context, code, callerUserID string, incDownloads bool) (Playground, error) {
	norm := normalizeCode(code)
	if norm == "" {
		return Playground{}, errInvalidInput
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, mp := range m.playgrounds {
		if normalizeCode(mp.code) == norm {
			if mp.hidden && mp.ownerUserID != callerUserID {
				return Playground{}, errNotFound
			}
			if incDownloads {
				mp.downloads++
			}
			return m.toPlaygroundLocked(mp, callerUserID), nil
		}
	}
	return Playground{}, errNotFound
}

func (m *memStore) CreatePlayground(_ context.Context, caller SaveUser, name, description string, genre, playerCount int32) (Playground, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Playground"
	}
	var owned uint32
	for _, mp := range m.playgrounds {
		if mp.ownerUserID == caller.ID {
			owned++
		}
	}
	if owned >= defaultPlaygroundOwnedSlots {
		return Playground{}, errSlotLimit
	}
	now := m.now().UTC()
	mp := &memPlayground{
		id:          newObjectID(),
		ownerUserID: caller.ID,
		name:        name,
		description: description,
		code:        newShareCode(),
		genre:       genre,
		playerCount: playerCount,
		version:     1,
		votes:       make(map[string]int32),
		createdAt:   now,
		updatedAt:   now,
	}
	m.playgrounds[mp.id] = mp
	return m.toPlaygroundLocked(mp, caller.ID), nil
}

func (m *memStore) UpdatePlayground(_ context.Context, playgroundID, callerUserID, name, description string, genre, playerCount int32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	mp, ok := m.playgrounds[playgroundID]
	if !ok {
		return errNotFound
	}
	if mp.ownerUserID != callerUserID {
		return errForbidden
	}
	if strings.TrimSpace(name) != "" {
		mp.name = strings.TrimSpace(name)
	}
	mp.description = description
	mp.genre = genre
	mp.playerCount = playerCount
	mp.updatedAt = m.now().UTC()
	return nil
}

func (m *memStore) DeletePlayground(_ context.Context, playgroundID, callerUserID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	mp, ok := m.playgrounds[playgroundID]
	if !ok {
		return errNotFound
	}
	if mp.ownerUserID != callerUserID {
		return errForbidden
	}
	delete(m.playgrounds, playgroundID)
	return nil
}

func (m *memStore) DeleteOwnedPlaygrounds(_ context.Context, callerUserID string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []string
	for id, mp := range m.playgrounds {
		if mp.ownerUserID == callerUserID {
			ids = append(ids, id)
			delete(m.playgrounds, id)
		}
	}
	return ids, nil
}

func (m *memStore) SetPlaygroundStorageVersion(_ context.Context, playgroundID, callerUserID string, version int32, hasStorage bool) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mp, ok := m.playgrounds[playgroundID]
	if !ok {
		return false, errNotFound
	}
	if mp.ownerUserID != callerUserID {
		return false, errForbidden
	}
	first := hasStorage && !mp.hasStorage
	if version > 0 {
		mp.version = version
	}
	mp.hasStorage = hasStorage
	mp.updatedAt = m.now().UTC()
	return first, nil
}

func (m *memStore) GetPlaygroundVersions(_ context.Context, codes []string) ([]PlaygroundVersion, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	want := make(map[string]struct{}, len(codes))
	for _, c := range codes {
		if nc := normalizeCode(c); nc != "" {
			want[nc] = struct{}{}
		}
	}
	out := make([]PlaygroundVersion, 0)
	for _, mp := range m.playgrounds {
		if mp.hidden {
			continue
		}
		if _, ok := want[normalizeCode(mp.code)]; ok {
			out = append(out, PlaygroundVersion{Code: mp.code, Version: mp.version})
		}
	}
	return out, nil
}

func (m *memStore) SearchPlaygrounds(_ context.Context, callerUserID string, p PlaygroundSearchParams) ([]Playground, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	count := p.Count
	if count <= 0 {
		count = 10
	}
	if count > 50 {
		count = 50
	}
	page := p.Page
	if page < 0 {
		page = 0
	}
	q := strings.ToLower(strings.TrimSpace(p.Name))
	var matched []Playground
	for _, mp := range m.playgrounds {
		if mp.hidden || !mp.hasStorage {
			continue
		}
		if p.Genre > 0 && mp.genre != p.Genre {
			continue
		}
		if p.PlayerCount > 1 && mp.playerCount != p.PlayerCount {
			continue
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(mp.name), q) &&
				!strings.Contains(strings.ToLower(mp.description), q) &&
				!strings.Contains(strings.ToLower(mp.code), q) {
				continue
			}
		}
		matched = append(matched, m.toPlaygroundLocked(mp, callerUserID))
	}
	switch strings.ToLower(strings.TrimSpace(p.Type)) {
	case "new":
		sort.Slice(matched, func(i, j int) bool { return matched[i].CreatedAt > matched[j].CreatedAt })
	case "recent", "monthly":
		sort.Slice(matched, func(i, j int) bool {
			if matched[i].WeightedRating != matched[j].WeightedRating {
				return matched[i].WeightedRating > matched[j].WeightedRating
			}
			if matched[i].Downloads != matched[j].Downloads {
				return matched[i].Downloads > matched[j].Downloads
			}
			return matched[i].UpdatedAt > matched[j].UpdatedAt
		})
	default:
		sort.Slice(matched, func(i, j int) bool {
			if matched[i].Downloads != matched[j].Downloads {
				return matched[i].Downloads > matched[j].Downloads
			}
			return matched[i].WeightedRating > matched[j].WeightedRating
		})
	}
	start := page * count
	if start >= len(matched) {
		return []Playground{}, nil
	}
	end := start + count
	if end > len(matched) {
		end = len(matched)
	}
	return matched[start:end], nil
}

func (m *memStore) VotePlayground(_ context.Context, code, callerUserID string, score int32) (VoteOutcome, error) {
	norm := normalizeCode(code)
	if norm == "" {
		return VoteOutcome{}, errInvalidInput
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, mp := range m.playgrounds {
		if normalizeCode(mp.code) == norm && !mp.hidden {
			if score == 0 {
				delete(mp.votes, callerUserID)
			} else if score > 0 {
				mp.votes[callerUserID] = 1
			} else {
				mp.votes[callerUserID] = -1
			}
			ownerAcct := ""
			if u, ok := m.usersByID[mp.ownerUserID]; ok {
				ownerAcct = u.AccountID
			}
			return VoteOutcome{
				PlaygroundID:   mp.id,
				OwnerUserID:    mp.ownerUserID,
				OwnerAccountID: ownerAcct,
			}, nil
		}
	}
	return VoteOutcome{}, errNotFound
}

func (m *memStore) ReportPlayground(_ context.Context, code, _ string, reasonID int32) error {
	norm := normalizeCode(code)
	if norm == "" {
		return errInvalidInput
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, mp := range m.playgrounds {
		if normalizeCode(mp.code) == norm {
			mp.reports = append(mp.reports, reasonID)
			return nil
		}
	}
	return errNotFound
}

func (m *memStore) EraseAccount(_ context.Context, accountID string) ([]string, []string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var userIDs []string
	for id, u := range m.usersByID {
		if u.AccountID == accountID {
			userIDs = append(userIDs, id)
		}
	}
	if len(userIDs) == 0 {
		return nil, nil, nil
	}
	uidSet := make(map[string]struct{}, len(userIDs))
	for _, id := range userIDs {
		uidSet[id] = struct{}{}
	}
	var sharedIDs, pgIDs []string
	for id, ms := range m.shared {
		if _, owned := uidSet[ms.ownerUserID]; owned {
			sharedIDs = append(sharedIDs, id)
			delete(m.shared, id)
			continue
		}
		for uid := range uidSet {
			delete(ms.members, uid)
			if ms.hostID == uid {
				ms.state = "IDLE"
				ms.hostID = ""
				ms.heartbeat = nil
			}
		}
	}
	for id, mp := range m.playgrounds {
		if _, owned := uidSet[mp.ownerUserID]; owned {
			pgIDs = append(pgIDs, id)
			delete(m.playgrounds, id)
			continue
		}
		for uid := range uidSet {
			delete(mp.votes, uid)
		}
	}
	for _, uid := range userIDs {
		if u, ok := m.usersByID[uid]; ok {
			delete(m.usersByXUID, u.XUID)
			delete(m.usersByID, uid)
		}
	}
	return sharedIDs, pgIDs, nil
}
