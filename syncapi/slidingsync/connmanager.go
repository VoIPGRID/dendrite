// Copyright 2024 New Vector Ltd.
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

package slidingsync

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/element-hq/dendrite/setup/config"
	log "github.com/sirupsen/logrus"
)

// ErrUnknownPos is returned when a client provides a position token that does
// not match the server-side connection state (M_UNKNOWN_POS).
var ErrUnknownPos = errors.New("M_UNKNOWN_POS")

// ConnDatabase is the subset of the storage.Database interface that the
// ConnManager requires. Defining it here keeps the slidingsync package free of
// import cycles against the full storage package and makes the ConnManager easy
// to test with a small stub.
type ConnDatabase interface {
	// UpsertSlidingSyncConnection creates or updates a sliding sync connection.
	UpsertSlidingSyncConnection(ctx context.Context, userID, deviceID, connID string, pos int64, stateJSON string) error
	// DeleteSlidingSyncConnection removes a sliding sync connection.
	DeleteSlidingSyncConnection(ctx context.Context, userID, deviceID, connID string) error
	// DeleteExpiredSlidingSyncConnections removes connections not active since the given Unix timestamp.
	DeleteExpiredSlidingSyncConnections(ctx context.Context, beforeUnix int64) error
}

// connKey uniquely identifies a connection.
type connKey struct {
	UserID   string
	DeviceID string
	ConnID   string
}

// ConnManager manages sliding sync connections in memory, backed by a database
// for persistence across process restarts.
type ConnManager struct {
	mu    sync.RWMutex
	conns map[connKey]*ConnState
	db    ConnDatabase
	cfg   *config.SlidingSync
}

// NewConnManager creates a new connection manager.
func NewConnManager(db ConnDatabase, cfg *config.SlidingSync) *ConnManager {
	return &ConnManager{
		conns: make(map[connKey]*ConnState),
		db:    db,
		cfg:   cfg,
	}
}

// GetOrCreateConnection returns an existing connection or creates a new one.
//
//   - If requestPos is empty or "0" this is an initial sync: a fresh ConnState
//     is created (overwriting any existing in-memory state for the same key) and
//     isInitial is true.
//   - If requestPos is a non-zero integer and a connection with that key exists
//     in memory with a matching position, the existing ConnState is returned and
//     isInitial is false.
//   - If requestPos is non-zero but no matching connection is found, or the
//     stored position does not match, ErrUnknownPos is returned.
func (m *ConnManager) GetOrCreateConnection(
	ctx context.Context,
	userID, deviceID, connID string,
	requestPos string,
) (*ConnState, bool, error) {
	key := connKey{UserID: userID, DeviceID: deviceID, ConnID: connID}

	// Parse the position token sent by the client.
	var clientPos int64
	if requestPos != "" && requestPos != "0" {
		var err error
		clientPos, err = strconv.ParseInt(requestPos, 10, 64)
		if err != nil {
			return nil, false, ErrUnknownPos
		}
	}

	// Initial sync: pos is empty or zero — always create a fresh connection.
	if clientPos == 0 {
		conn := NewConnState(userID, deviceID, connID)
		m.mu.Lock()
		m.conns[key] = conn
		m.mu.Unlock()
		log.WithFields(log.Fields{
			"user_id":   userID,
			"device_id": deviceID,
			"conn_id":   connID,
		}).Debug("sliding sync: new connection created")
		return conn, true, nil
	}

	// Non-initial sync: look up the existing connection.
	m.mu.RLock()
	conn, ok := m.conns[key]
	m.mu.RUnlock()

	if !ok {
		// Connection not in memory; the client is referring to a position we
		// do not recognise.
		return nil, false, ErrUnknownPos
	}

	if conn.Pos() != clientPos {
		log.WithFields(log.Fields{
			"user_id":    userID,
			"device_id":  deviceID,
			"conn_id":    connID,
			"client_pos": clientPos,
			"server_pos": conn.Pos(),
		}).Debug("sliding sync: position mismatch")
		return nil, false, ErrUnknownPos
	}

	return conn, false, nil
}

// PersistConnection saves the current connection state snapshot to the database.
func (m *ConnManager) PersistConnection(ctx context.Context, conn *ConnState) error {
	stateJSON, err := conn.Snapshot()
	if err != nil {
		return err
	}
	return m.db.UpsertSlidingSyncConnection(ctx, conn.UserID, conn.DeviceID, conn.ConnID, conn.Pos(), stateJSON)
}

// CloseConnection removes a connection from memory and deletes it from the
// database. It is a no-op if the connection does not exist.
func (m *ConnManager) CloseConnection(ctx context.Context, userID, deviceID, connID string) error {
	key := connKey{UserID: userID, DeviceID: deviceID, ConnID: connID}
	m.mu.Lock()
	delete(m.conns, key)
	m.mu.Unlock()

	if err := m.db.DeleteSlidingSyncConnection(ctx, userID, deviceID, connID); err != nil {
		log.WithFields(log.Fields{
			"user_id":   userID,
			"device_id": deviceID,
			"conn_id":   connID,
			"error":     err,
		}).Warn("sliding sync: failed to delete connection from database")
		return err
	}
	return nil
}

// ConnectionCount returns the total number of active in-memory connections.
func (m *ConnManager) ConnectionCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.conns)
}

// ConnectionCountForUser returns the number of active in-memory connections
// belonging to the given user.
func (m *ConnManager) ConnectionCountForUser(userID string) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	count := 0
	for k := range m.conns {
		if k.UserID == userID {
			count++
		}
	}
	return count
}

// ExpireConnections deletes connection rows from the database that have not
// been active within the configured TTL. It does not evict in-memory
// connections; those are closed when the long-poll goroutine terminates.
func (m *ConnManager) ExpireConnections(ctx context.Context) error {
	ttl := m.cfg.ConnectionTTL
	if ttl == 0 {
		ttl = 30 * time.Minute
	}
	cutoff := time.Now().Add(-ttl).Unix()
	if err := m.db.DeleteExpiredSlidingSyncConnections(ctx, cutoff); err != nil {
		return err
	}
	return nil
}

// LoadFromDB loads all persisted connection states for a user from the database
// and stores them in memory. This is used during connection re-establishment
// after a server restart when the client provides an existing position token.
//
// Note: this method is deliberately NOT called automatically — callers choose
// when to hydrate state from the DB (typically on first request from a user
// that has no in-memory connections).
func (m *ConnManager) LoadFromDB(ctx context.Context, userID string) error {
	// LoadFromDB is intentionally a lightweight path: the ConnManager only
	// stores in-memory connections that are currently being served. If we have
	// no in-memory state for a user (e.g. after restart), the handler layer
	// should treat a non-zero pos as ErrUnknownPos and force the client to
	// restart with an initial sync.
	//
	// A future enhancement may hydrate state here; for now this is a no-op
	// that satisfies the interface contract.
	log.WithField("user_id", userID).Debug("sliding sync: LoadFromDB called (no-op in this implementation)")
	return nil
}
