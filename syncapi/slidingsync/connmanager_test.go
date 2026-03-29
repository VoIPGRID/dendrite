// Copyright 2024 New Vector Ltd.
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

package slidingsync_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"

	"github.com/element-hq/dendrite/setup/config"
	"github.com/element-hq/dendrite/syncapi/slidingsync"
)

// stubDB is a minimal in-memory storage.Database stub for tests.
// It implements only the sliding sync methods used by ConnManager.
type stubDB struct {
	mu         sync.Mutex
	conns      map[string]stubConn // key: userID+deviceID+connID
	upsertErr  error
	deleteErr  error
	expireErr  error
}

type stubConn struct {
	pos       int64
	stateJSON string
}

func (s *stubDB) UpsertSlidingSyncConnection(ctx context.Context, userID, deviceID, connID string, pos int64, stateJSON string) error {
	if s.upsertErr != nil {
		return s.upsertErr
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conns == nil {
		s.conns = make(map[string]stubConn)
	}
	s.conns[userID+"\x00"+deviceID+"\x00"+connID] = stubConn{pos: pos, stateJSON: stateJSON}
	return nil
}

func (s *stubDB) DeleteSlidingSyncConnection(ctx context.Context, userID, deviceID, connID string) error {
	if s.deleteErr != nil {
		return s.deleteErr
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.conns, userID+"\x00"+deviceID+"\x00"+connID)
	return nil
}

func (s *stubDB) DeleteExpiredSlidingSyncConnections(ctx context.Context, beforeUnix int64) error {
	if s.expireErr != nil {
		return s.expireErr
	}
	return nil
}

func newStubConfig() *config.SlidingSync {
	cfg := &config.SlidingSync{}
	cfg.Defaults(config.DefaultOpts{})
	return cfg
}

func TestNewConnManager(t *testing.T) {
	db := &stubDB{}
	cfg := newStubConfig()
	mgr := slidingsync.NewConnManager(db, cfg)
	if mgr == nil {
		t.Fatal("NewConnManager returned nil")
	}
	if mgr.ConnectionCount() != 0 {
		t.Errorf("ConnectionCount: got %d, want 0", mgr.ConnectionCount())
	}
}

func TestGetOrCreateConnectionNewWithEmptyPos(t *testing.T) {
	db := &stubDB{}
	cfg := newStubConfig()
	mgr := slidingsync.NewConnManager(db, cfg)

	conn, isInitial, err := mgr.GetOrCreateConnection(context.Background(), "@alice:example.com", "deviceA", "conn1", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !isInitial {
		t.Error("isInitial should be true for new connection with empty pos")
	}
	if conn == nil {
		t.Fatal("conn should not be nil")
	}
	if conn.UserID != "@alice:example.com" {
		t.Errorf("UserID: got %q", conn.UserID)
	}
	if mgr.ConnectionCount() != 1 {
		t.Errorf("ConnectionCount: got %d, want 1", mgr.ConnectionCount())
	}
}

func TestGetOrCreateConnectionNewWithZeroPos(t *testing.T) {
	db := &stubDB{}
	cfg := newStubConfig()
	mgr := slidingsync.NewConnManager(db, cfg)

	// pos "0" is also treated as initial sync.
	conn, isInitial, err := mgr.GetOrCreateConnection(context.Background(), "@alice:example.com", "deviceA", "conn1", "0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !isInitial {
		t.Error("isInitial should be true for pos=0")
	}
	if conn == nil {
		t.Fatal("conn should not be nil")
	}
}

func TestGetOrCreateConnectionExistingMatchingPos(t *testing.T) {
	db := &stubDB{}
	cfg := newStubConfig()
	mgr := slidingsync.NewConnManager(db, cfg)

	// Create a connection.
	conn1, _, err := mgr.GetOrCreateConnection(context.Background(), "@alice:example.com", "deviceA", "conn1", "")
	if err != nil {
		t.Fatalf("create: unexpected error: %v", err)
	}
	conn1.NextPos() // advance to pos=1

	// Now retrieve it with the correct pos.
	conn2, isInitial, err := mgr.GetOrCreateConnection(context.Background(), "@alice:example.com", "deviceA", "conn1", strconv.FormatInt(conn1.Pos(), 10))
	if err != nil {
		t.Fatalf("retrieve: unexpected error: %v", err)
	}
	if isInitial {
		t.Error("isInitial should be false for existing connection with matching pos")
	}
	if conn2 != conn1 {
		t.Error("should return same ConnState pointer for existing connection")
	}
}

func TestGetOrCreateConnectionPosMismatch(t *testing.T) {
	db := &stubDB{}
	cfg := newStubConfig()
	mgr := slidingsync.NewConnManager(db, cfg)

	// Create and advance the connection.
	conn1, _, err := mgr.GetOrCreateConnection(context.Background(), "@alice:example.com", "deviceA", "conn1", "")
	if err != nil {
		t.Fatalf("create: unexpected error: %v", err)
	}
	conn1.NextPos() // pos is now 1

	// Request with a wrong (stale) pos.
	_, _, err = mgr.GetOrCreateConnection(context.Background(), "@alice:example.com", "deviceA", "conn1", "999")
	if err == nil {
		t.Fatal("expected error for pos mismatch, got nil")
	}
	if !errors.Is(err, slidingsync.ErrUnknownPos) {
		t.Errorf("expected ErrUnknownPos, got %v", err)
	}
}

func TestGetOrCreateConnectionUnknownConnID(t *testing.T) {
	db := &stubDB{}
	cfg := newStubConfig()
	mgr := slidingsync.NewConnManager(db, cfg)

	// Request a non-existent connection with a non-zero pos.
	_, _, err := mgr.GetOrCreateConnection(context.Background(), "@alice:example.com", "deviceA", "conn-unknown", "5")
	if err == nil {
		t.Fatal("expected error for unknown connID with non-zero pos, got nil")
	}
	if !errors.Is(err, slidingsync.ErrUnknownPos) {
		t.Errorf("expected ErrUnknownPos, got %v", err)
	}
}

func TestConnectionCount(t *testing.T) {
	db := &stubDB{}
	cfg := newStubConfig()
	mgr := slidingsync.NewConnManager(db, cfg)

	if mgr.ConnectionCount() != 0 {
		t.Errorf("initial ConnectionCount: got %d, want 0", mgr.ConnectionCount())
	}

	mgr.GetOrCreateConnection(context.Background(), "@alice:example.com", "deviceA", "conn1", "")
	if mgr.ConnectionCount() != 1 {
		t.Errorf("after 1st create: got %d, want 1", mgr.ConnectionCount())
	}

	mgr.GetOrCreateConnection(context.Background(), "@alice:example.com", "deviceB", "conn1", "")
	if mgr.ConnectionCount() != 2 {
		t.Errorf("after 2nd create: got %d, want 2", mgr.ConnectionCount())
	}

	mgr.GetOrCreateConnection(context.Background(), "@bob:example.com", "deviceA", "conn1", "")
	if mgr.ConnectionCount() != 3 {
		t.Errorf("after 3rd create: got %d, want 3", mgr.ConnectionCount())
	}
}

func TestConnectionCountForUser(t *testing.T) {
	db := &stubDB{}
	cfg := newStubConfig()
	mgr := slidingsync.NewConnManager(db, cfg)

	mgr.GetOrCreateConnection(context.Background(), "@alice:example.com", "deviceA", "conn1", "")
	mgr.GetOrCreateConnection(context.Background(), "@alice:example.com", "deviceB", "conn1", "")
	mgr.GetOrCreateConnection(context.Background(), "@bob:example.com", "deviceA", "conn1", "")

	if got := mgr.ConnectionCountForUser("@alice:example.com"); got != 2 {
		t.Errorf("ConnectionCountForUser(@alice): got %d, want 2", got)
	}
	if got := mgr.ConnectionCountForUser("@bob:example.com"); got != 1 {
		t.Errorf("ConnectionCountForUser(@bob): got %d, want 1", got)
	}
	if got := mgr.ConnectionCountForUser("@nobody:example.com"); got != 0 {
		t.Errorf("ConnectionCountForUser(@nobody): got %d, want 0", got)
	}
}

func TestCloseConnectionRemovesFromMemory(t *testing.T) {
	db := &stubDB{}
	cfg := newStubConfig()
	mgr := slidingsync.NewConnManager(db, cfg)

	mgr.GetOrCreateConnection(context.Background(), "@alice:example.com", "deviceA", "conn1", "")
	if mgr.ConnectionCount() != 1 {
		t.Fatalf("pre-close ConnectionCount: got %d, want 1", mgr.ConnectionCount())
	}

	err := mgr.CloseConnection(context.Background(), "@alice:example.com", "deviceA", "conn1")
	if err != nil {
		t.Fatalf("CloseConnection returned error: %v", err)
	}

	if mgr.ConnectionCount() != 0 {
		t.Errorf("post-close ConnectionCount: got %d, want 0", mgr.ConnectionCount())
	}
}

func TestCloseConnectionNonExistentIsNoOp(t *testing.T) {
	db := &stubDB{}
	cfg := newStubConfig()
	mgr := slidingsync.NewConnManager(db, cfg)

	// Should not error when closing a connection that does not exist.
	err := mgr.CloseConnection(context.Background(), "@nobody:example.com", "deviceX", "connX")
	if err != nil {
		t.Errorf("CloseConnection for non-existent conn returned error: %v", err)
	}
}

func TestPersistConnection(t *testing.T) {
	db := &stubDB{}
	cfg := newStubConfig()
	mgr := slidingsync.NewConnManager(db, cfg)

	conn, _, err := mgr.GetOrCreateConnection(context.Background(), "@alice:example.com", "deviceA", "conn1", "")
	if err != nil {
		t.Fatalf("GetOrCreateConnection: %v", err)
	}
	conn.NextPos()

	if err := mgr.PersistConnection(context.Background(), conn); err != nil {
		t.Fatalf("PersistConnection returned error: %v", err)
	}

	// Verify the stub was called.
	db.mu.Lock()
	defer db.mu.Unlock()
	if len(db.conns) == 0 {
		t.Error("expected connection to be persisted in stub DB, but none found")
	}
}

func TestConcurrentGetOrCreateConnection(t *testing.T) {
	db := &stubDB{}
	cfg := newStubConfig()
	mgr := slidingsync.NewConnManager(db, cfg)

	const numGoroutines = 20
	var wg sync.WaitGroup
	wg.Add(numGoroutines)

	for i := 0; i < numGoroutines; i++ {
		go func(i int) {
			defer wg.Done()
			userID := fmt.Sprintf("@user%d:example.com", i)
			_, _, err := mgr.GetOrCreateConnection(context.Background(), userID, "deviceA", "conn1", "")
			if err != nil {
				t.Errorf("goroutine %d: GetOrCreateConnection error: %v", i, err)
			}
		}(i)
	}

	wg.Wait()

	if mgr.ConnectionCount() != numGoroutines {
		t.Errorf("ConnectionCount after concurrent creates: got %d, want %d", mgr.ConnectionCount(), numGoroutines)
	}
}

func TestConcurrentCloseConnection(t *testing.T) {
	db := &stubDB{}
	cfg := newStubConfig()
	mgr := slidingsync.NewConnManager(db, cfg)

	const numGoroutines = 10

	// Create all connections first.
	for i := 0; i < numGoroutines; i++ {
		userID := fmt.Sprintf("@user%d:example.com", i)
		mgr.GetOrCreateConnection(context.Background(), userID, "deviceA", "conn1", "")
	}

	// Close them all concurrently.
	var wg sync.WaitGroup
	wg.Add(numGoroutines)
	for i := 0; i < numGoroutines; i++ {
		go func(i int) {
			defer wg.Done()
			userID := fmt.Sprintf("@user%d:example.com", i)
			if err := mgr.CloseConnection(context.Background(), userID, "deviceA", "conn1"); err != nil {
				t.Errorf("goroutine %d: CloseConnection error: %v", i, err)
			}
		}(i)
	}

	wg.Wait()

	if mgr.ConnectionCount() != 0 {
		t.Errorf("ConnectionCount after concurrent closes: got %d, want 0", mgr.ConnectionCount())
	}
}

func TestExpireConnections(t *testing.T) {
	db := &stubDB{}
	cfg := newStubConfig()
	mgr := slidingsync.NewConnManager(db, cfg)

	// ExpireConnections should call the DB without error even with an empty manager.
	if err := mgr.ExpireConnections(context.Background()); err != nil {
		t.Errorf("ExpireConnections returned error: %v", err)
	}
}

func TestExpireConnectionsDBError(t *testing.T) {
	db := &stubDB{expireErr: errors.New("db failure")}
	cfg := newStubConfig()
	mgr := slidingsync.NewConnManager(db, cfg)

	if err := mgr.ExpireConnections(context.Background()); err == nil {
		t.Error("expected error from ExpireConnections when DB returns error, got nil")
	}
}
