// Copyright 2024 New Vector Ltd.
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

package slidingsync

// RoomDelta describes what changed for a room between two sync positions.
type RoomDelta struct {
	// RoomID is the Matrix room identifier.
	RoomID string

	// NewTimeline is true when there are new timeline events since the last
	// position sent to this connection.
	NewTimeline bool

	// StateChanged is true when state events changed in this room.
	// (Derived from timeline events that are also state events.)
	StateChanged bool

	// JoinedRoom is true when the user newly joined this room since the last
	// sent position.
	JoinedRoom bool

	// LeftRoom is true when the user left this room since the last sent position.
	LeftRoom bool
}

// ComputeRoomDeltas determines which rooms have changes between the
// connection's last-seen PDU position and the current position.
//
// changedRoomIDs is the set of room IDs that have new PDU events in the range
// (conn.LastPDUPos, currentPDUPos].  This list is provided by the caller
// (typically obtained from the storage layer) to keep this function free of
// database access.
//
// The function cross-references changedRoomIDs with the connection state to
// determine:
//   - Whether this is the first time a room is being seen by the client
//     (JoinedRoom = true).
//   - Whether the client has already seen the room and this is an incremental
//     update (NewTimeline = true).
//
// Note: StateChanged and LeftRoom detection require richer input than what is
// available here (they need per-event type metadata).  Those fields are set to
// false in this implementation and are intended to be enriched by higher-level
// callers that have access to individual event types.
func ComputeRoomDeltas(conn *ConnState, changedRoomIDs []string, currentPDUPos int64) []RoomDelta {
	if len(changedRoomIDs) == 0 {
		return nil
	}

	deltas := make([]RoomDelta, 0, len(changedRoomIDs))

	for _, roomID := range changedRoomIDs {
		delta := RoomDelta{
			RoomID: roomID,
		}

		lastSentPos, wasSent := conn.RoomSentAt(roomID)

		if !wasSent {
			// The client has never received data for this room — treat it as
			// a newly joined room from the client's perspective.
			delta.JoinedRoom = true
			delta.NewTimeline = true
		} else if lastSentPos < currentPDUPos {
			// The client has seen this room before but there are newer events.
			delta.NewTimeline = true
		}

		deltas = append(deltas, delta)
	}

	return deltas
}
