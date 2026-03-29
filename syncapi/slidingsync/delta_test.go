// Copyright 2024 New Vector Ltd.
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

package slidingsync

import (
	"testing"
)

// TestComputeRoomDeltasNoChanges verifies that an empty changedRoomIDs slice
// produces no deltas.
func TestComputeRoomDeltasNoChanges(t *testing.T) {
	t.Parallel()

	conn := NewConnState("@alice:example.com", "DEVICE1", "conn1")
	conn.LastPDUPos = 100

	deltas := ComputeRoomDeltas(conn, nil, 100)
	if len(deltas) != 0 {
		t.Errorf("expected 0 deltas, got %d: %+v", len(deltas), deltas)
	}

	deltas = ComputeRoomDeltas(conn, []string{}, 100)
	if len(deltas) != 0 {
		t.Errorf("expected 0 deltas for empty slice, got %d: %+v", len(deltas), deltas)
	}
}

// TestComputeRoomDeltasNewTimelineEvents verifies that a room already known to
// the client produces a NewTimeline delta when there are new events.
func TestComputeRoomDeltasNewTimelineEvents(t *testing.T) {
	t.Parallel()

	conn := NewConnState("@alice:example.com", "DEVICE1", "conn1")
	conn.MarkRoomSent("!room:example.com", 50)
	conn.LastPDUPos = 50

	// New events at position 100.
	deltas := ComputeRoomDeltas(conn, []string{"!room:example.com"}, 100)

	if len(deltas) != 1 {
		t.Fatalf("expected 1 delta, got %d: %+v", len(deltas), deltas)
	}
	d := deltas[0]
	if d.RoomID != "!room:example.com" {
		t.Errorf("RoomID = %q, want !room:example.com", d.RoomID)
	}
	if !d.NewTimeline {
		t.Error("NewTimeline should be true")
	}
	if d.JoinedRoom {
		t.Error("JoinedRoom should be false for a previously-seen room")
	}
	if d.LeftRoom {
		t.Error("LeftRoom should be false")
	}
}

// TestComputeRoomDeltasNewlyJoinedRoom verifies that a room never sent to the
// client is treated as a JoinedRoom delta.
func TestComputeRoomDeltasNewlyJoinedRoom(t *testing.T) {
	t.Parallel()

	conn := NewConnState("@bob:example.com", "DEVICE2", "conn2")
	// !newroom has never been sent.

	deltas := ComputeRoomDeltas(conn, []string{"!newroom:example.com"}, 200)

	if len(deltas) != 1 {
		t.Fatalf("expected 1 delta, got %d: %+v", len(deltas), deltas)
	}
	d := deltas[0]
	if d.RoomID != "!newroom:example.com" {
		t.Errorf("RoomID = %q, want !newroom:example.com", d.RoomID)
	}
	if !d.JoinedRoom {
		t.Error("JoinedRoom should be true for a never-seen room")
	}
	if !d.NewTimeline {
		t.Error("NewTimeline should also be true for a newly joined room")
	}
}

// TestComputeRoomDeltasMultipleRooms verifies that multiple rooms are all
// represented in the returned deltas.
func TestComputeRoomDeltasMultipleRooms(t *testing.T) {
	t.Parallel()

	conn := NewConnState("@carol:example.com", "DEVICE3", "conn3")
	// Room A was sent at position 10.
	conn.MarkRoomSent("!a:example.com", 10)
	// Room B was never sent.

	changedRooms := []string{"!a:example.com", "!b:example.com"}
	deltas := ComputeRoomDeltas(conn, changedRooms, 50)

	if len(deltas) != 2 {
		t.Fatalf("expected 2 deltas, got %d: %+v", len(deltas), deltas)
	}

	// Index the deltas by room ID for easy assertion.
	byRoom := make(map[string]RoomDelta, 2)
	for _, d := range deltas {
		byRoom[d.RoomID] = d
	}

	dA, ok := byRoom["!a:example.com"]
	if !ok {
		t.Fatal("missing delta for !a:example.com")
	}
	if !dA.NewTimeline {
		t.Error("!a: NewTimeline should be true")
	}
	if dA.JoinedRoom {
		t.Error("!a: JoinedRoom should be false (room was previously sent)")
	}

	dB, ok := byRoom["!b:example.com"]
	if !ok {
		t.Fatal("missing delta for !b:example.com")
	}
	if !dB.JoinedRoom {
		t.Error("!b: JoinedRoom should be true (never sent)")
	}
	if !dB.NewTimeline {
		t.Error("!b: NewTimeline should be true")
	}
}

// TestComputeRoomDeltasRoomSentAtCurrentPos verifies that a room last sent at
// exactly the current position does not produce a NewTimeline delta.
func TestComputeRoomDeltasRoomSentAtCurrentPos(t *testing.T) {
	t.Parallel()

	conn := NewConnState("@dan:example.com", "DEVICE4", "conn4")
	// Room was last sent at the current position — nothing new.
	conn.MarkRoomSent("!r:example.com", 77)

	deltas := ComputeRoomDeltas(conn, []string{"!r:example.com"}, 77)

	if len(deltas) != 1 {
		t.Fatalf("expected 1 delta, got %d", len(deltas))
	}
	d := deltas[0]
	if d.NewTimeline {
		t.Error("NewTimeline should be false when lastSentPos == currentPDUPos")
	}
	if d.JoinedRoom {
		t.Error("JoinedRoom should be false")
	}
}

// TestComputeRoomDeltasPreservesOrder verifies that the returned deltas are in
// the same order as the input changedRoomIDs.
func TestComputeRoomDeltasPreservesOrder(t *testing.T) {
	t.Parallel()

	conn := NewConnState("@eve:example.com", "DEVICE5", "conn5")

	changedRooms := []string{"!z:s", "!a:s", "!m:s"}
	deltas := ComputeRoomDeltas(conn, changedRooms, 99)

	if len(deltas) != 3 {
		t.Fatalf("expected 3 deltas, got %d", len(deltas))
	}
	for i, roomID := range changedRooms {
		if deltas[i].RoomID != roomID {
			t.Errorf("deltas[%d].RoomID = %q, want %q", i, deltas[i].RoomID, roomID)
		}
	}
}
