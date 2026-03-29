// Copyright 2024 New Vector Ltd.
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

package postgres

import (
	"context"
	"database/sql"
	"time"

	"github.com/element-hq/dendrite/internal"
	"github.com/element-hq/dendrite/internal/sqlutil"
	"github.com/element-hq/dendrite/syncapi/storage/tables"
)

func NewPostgresSlidingSyncConnectionsTable(db *sql.DB) (tables.SlidingSyncConnections, error) {
	_, err := db.Exec(slidingSyncConnectionsSchema)
	if err != nil {
		return nil, err
	}
	r := &slidingSyncConnectionsStatements{}
	return r, sqlutil.StatementList{
		{&r.upsertConnection, upsertSlidingSyncConnectionSQL},
		{&r.selectConnection, selectSlidingSyncConnectionSQL},
		{&r.deleteConnection, deleteSlidingSyncConnectionSQL},
		{&r.deleteExpired, deleteExpiredSlidingSyncConnectionsSQL},
		{&r.selectAllForUser, selectAllSlidingSyncConnectionsForUserSQL},
	}.Prepare(db)
}

type slidingSyncConnectionsStatements struct {
	upsertConnection *sql.Stmt
	selectConnection *sql.Stmt
	deleteConnection *sql.Stmt
	deleteExpired    *sql.Stmt
	selectAllForUser *sql.Stmt
}

const slidingSyncConnectionsSchema = `
CREATE TABLE IF NOT EXISTS syncapi_sliding_sync_connections (
	user_id TEXT NOT NULL,
	device_id TEXT NOT NULL,
	conn_id TEXT NOT NULL,
	pos BIGINT NOT NULL DEFAULT 0,
	state_json TEXT NOT NULL DEFAULT '{}',
	created_at BIGINT NOT NULL,
	last_active_at BIGINT NOT NULL,
	CONSTRAINT syncapi_sliding_sync_connections_unique UNIQUE (user_id, device_id, conn_id)
);`

const upsertSlidingSyncConnectionSQL = `` +
	`INSERT INTO syncapi_sliding_sync_connections (user_id, device_id, conn_id, pos, state_json, created_at, last_active_at)` +
	` VALUES ($1, $2, $3, $4, $5, $6, $6)` +
	` ON CONFLICT (user_id, device_id, conn_id)` +
	` DO UPDATE SET pos = $4, state_json = $5, last_active_at = $6`

const selectSlidingSyncConnectionSQL = `` +
	`SELECT pos, state_json FROM syncapi_sliding_sync_connections WHERE user_id = $1 AND device_id = $2 AND conn_id = $3`

const deleteSlidingSyncConnectionSQL = `` +
	`DELETE FROM syncapi_sliding_sync_connections WHERE user_id = $1 AND device_id = $2 AND conn_id = $3`

const deleteExpiredSlidingSyncConnectionsSQL = `` +
	`DELETE FROM syncapi_sliding_sync_connections WHERE last_active_at < $1`

const selectAllSlidingSyncConnectionsForUserSQL = `` +
	`SELECT user_id, device_id, conn_id, pos, state_json FROM syncapi_sliding_sync_connections WHERE user_id = $1`

func (r *slidingSyncConnectionsStatements) UpsertConnection(
	ctx context.Context, txn *sql.Tx, userID, deviceID, connID string, pos int64, stateJSON string,
) error {
	_, err := sqlutil.TxStmt(txn, r.upsertConnection).ExecContext(ctx, userID, deviceID, connID, pos, stateJSON, time.Now().Unix())
	return err
}

func (r *slidingSyncConnectionsStatements) SelectConnection(
	ctx context.Context, txn *sql.Tx, userID, deviceID, connID string,
) (pos int64, stateJSON string, err error) {
	err = sqlutil.TxStmt(txn, r.selectConnection).QueryRowContext(ctx, userID, deviceID, connID).Scan(&pos, &stateJSON)
	if err == sql.ErrNoRows {
		return 0, "", sql.ErrNoRows
	}
	return pos, stateJSON, err
}

func (r *slidingSyncConnectionsStatements) DeleteConnection(
	ctx context.Context, txn *sql.Tx, userID, deviceID, connID string,
) error {
	_, err := sqlutil.TxStmt(txn, r.deleteConnection).ExecContext(ctx, userID, deviceID, connID)
	return err
}

func (r *slidingSyncConnectionsStatements) DeleteExpiredConnections(
	ctx context.Context, txn *sql.Tx, beforeUnix int64,
) error {
	_, err := sqlutil.TxStmt(txn, r.deleteExpired).ExecContext(ctx, beforeUnix)
	return err
}

func (r *slidingSyncConnectionsStatements) SelectAllConnectionsForUser(
	ctx context.Context, txn *sql.Tx, userID string,
) ([]tables.SlidingSyncConnectionRow, error) {
	rows, err := sqlutil.TxStmt(txn, r.selectAllForUser).QueryContext(ctx, userID)
	if err != nil {
		return nil, err
	}
	defer internal.CloseAndLogIfError(ctx, rows, "SelectAllConnectionsForUser: rows.close() failed")

	var result []tables.SlidingSyncConnectionRow
	for rows.Next() {
		var row tables.SlidingSyncConnectionRow
		if err = rows.Scan(&row.UserID, &row.DeviceID, &row.ConnID, &row.Pos, &row.StateJSON); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}
