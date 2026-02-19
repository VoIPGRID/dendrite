// Copyright 2024 New Vector Ltd.
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

package slidingsync_test

import (
	"testing"

	"github.com/element-hq/dendrite/syncapi/slidingsync"
)

func TestNewConnState(t *testing.T) {
	cs := slidingsync.NewConnState("@alice:example.com", "deviceA", "conn1")
	if cs == nil {
		t.Fatal("NewConnState returned nil")
	}
	if cs.UserID != "@alice:example.com" {
		t.Errorf("UserID: got %q, want %q", cs.UserID, "@alice:example.com")
	}
	if cs.DeviceID != "deviceA" {
		t.Errorf("DeviceID: got %q, want %q", cs.DeviceID, "deviceA")
	}
	if cs.ConnID != "conn1" {
		t.Errorf("ConnID: got %q, want %q", cs.ConnID, "conn1")
	}
	if cs.Pos() != 0 {
		t.Errorf("initial Pos: got %d, want 0", cs.Pos())
	}
	if cs.Lists == nil {
		t.Error("Lists map should be initialised, got nil")
	}
	if cs.RoomSubscriptions == nil {
		t.Error("RoomSubscriptions map should be initialised, got nil")
	}
	if cs.SentRooms == nil {
		t.Error("SentRooms map should be initialised, got nil")
	}
}

func TestNextPos(t *testing.T) {
	cs := slidingsync.NewConnState("@alice:example.com", "deviceA", "conn1")
	if got := cs.NextPos(); got != 1 {
		t.Errorf("first NextPos: got %d, want 1", got)
	}
	if got := cs.NextPos(); got != 2 {
		t.Errorf("second NextPos: got %d, want 2", got)
	}
	if got := cs.NextPos(); got != 3 {
		t.Errorf("third NextPos: got %d, want 3", got)
	}
	if cs.Pos() != 3 {
		t.Errorf("Pos after three increments: got %d, want 3", cs.Pos())
	}
}

func TestProcessRequestAppliesLists(t *testing.T) {
	cs := slidingsync.NewConnState("@alice:example.com", "deviceA", "conn1")

	limit := int64(20)
	req := &slidingsync.Request{
		Lists: map[string]slidingsync.RequestList{
			"main": {
				Ranges:        [][2]int64{{0, 9}},
				Sort:          []string{"by_recency"},
				TimelineLimit: &limit,
			},
		},
	}
	cs.ProcessRequest(req)

	list, ok := cs.Lists["main"]
	if !ok {
		t.Fatal("Lists[main] missing after ProcessRequest")
	}
	if len(list.Ranges) != 1 || list.Ranges[0] != [2]int64{0, 9} {
		t.Errorf("list.Ranges: got %v, want [[0 9]]", list.Ranges)
	}
	if list.TimelineLimit == nil || *list.TimelineLimit != 20 {
		t.Errorf("list.TimelineLimit: got %v, want 20", list.TimelineLimit)
	}
}

func TestProcessRequestAppliesRoomSubscriptions(t *testing.T) {
	cs := slidingsync.NewConnState("@alice:example.com", "deviceA", "conn1")

	limit := int64(10)
	req := &slidingsync.Request{
		RoomSubscriptions: map[string]slidingsync.RoomSubscription{
			"!room1:example.com": {
				TimelineLimit: &limit,
			},
		},
	}
	cs.ProcessRequest(req)

	sub, ok := cs.RoomSubscriptions["!room1:example.com"]
	if !ok {
		t.Fatal("RoomSubscriptions[!room1] missing after ProcessRequest")
	}
	if sub.TimelineLimit == nil || *sub.TimelineLimit != 10 {
		t.Errorf("sub.TimelineLimit: got %v, want 10", sub.TimelineLimit)
	}
}

func TestProcessRequestUnsubscribesRooms(t *testing.T) {
	cs := slidingsync.NewConnState("@alice:example.com", "deviceA", "conn1")

	// Subscribe first.
	limit := int64(10)
	cs.ProcessRequest(&slidingsync.Request{
		RoomSubscriptions: map[string]slidingsync.RoomSubscription{
			"!room1:example.com": {TimelineLimit: &limit},
			"!room2:example.com": {TimelineLimit: &limit},
		},
	})

	// Then unsubscribe room1.
	cs.ProcessRequest(&slidingsync.Request{
		UnsubscribeRooms: []string{"!room1:example.com"},
	})

	if _, ok := cs.RoomSubscriptions["!room1:example.com"]; ok {
		t.Error("!room1 should have been removed from RoomSubscriptions")
	}
	if _, ok := cs.RoomSubscriptions["!room2:example.com"]; !ok {
		t.Error("!room2 should still be in RoomSubscriptions")
	}
}

func TestProcessRequestMergesLists(t *testing.T) {
	cs := slidingsync.NewConnState("@alice:example.com", "deviceA", "conn1")

	limit1 := int64(10)
	cs.ProcessRequest(&slidingsync.Request{
		Lists: map[string]slidingsync.RequestList{
			"main": {Ranges: [][2]int64{{0, 9}}, TimelineLimit: &limit1},
		},
	})

	limit2 := int64(50)
	cs.ProcessRequest(&slidingsync.Request{
		Lists: map[string]slidingsync.RequestList{
			"dms": {Ranges: [][2]int64{{0, 4}}, TimelineLimit: &limit2},
		},
	})

	if _, ok := cs.Lists["main"]; !ok {
		t.Error("main list should still be present after second request")
	}
	if _, ok := cs.Lists["dms"]; !ok {
		t.Error("dms list should be present after second request")
	}
}

func TestMarkRoomSentAndRoomSentAt(t *testing.T) {
	cs := slidingsync.NewConnState("@alice:example.com", "deviceA", "conn1")

	_, found := cs.RoomSentAt("!room1:example.com")
	if found {
		t.Error("RoomSentAt should return false for unsent room")
	}

	cs.MarkRoomSent("!room1:example.com", 42)

	pos, found := cs.RoomSentAt("!room1:example.com")
	if !found {
		t.Fatal("RoomSentAt should return true after MarkRoomSent")
	}
	if pos != 42 {
		t.Errorf("RoomSentAt pos: got %d, want 42", pos)
	}

	// Update position.
	cs.MarkRoomSent("!room1:example.com", 99)
	pos, _ = cs.RoomSentAt("!room1:example.com")
	if pos != 99 {
		t.Errorf("RoomSentAt pos after update: got %d, want 99", pos)
	}
}

func TestIsRoomInSubscription(t *testing.T) {
	cs := slidingsync.NewConnState("@alice:example.com", "deviceA", "conn1")

	if cs.IsRoomInSubscription("!room1:example.com") {
		t.Error("IsRoomInSubscription should return false before subscribing")
	}

	limit := int64(10)
	cs.ProcessRequest(&slidingsync.Request{
		RoomSubscriptions: map[string]slidingsync.RoomSubscription{
			"!room1:example.com": {TimelineLimit: &limit},
		},
	})

	if !cs.IsRoomInSubscription("!room1:example.com") {
		t.Error("IsRoomInSubscription should return true after subscribing")
	}

	cs.ProcessRequest(&slidingsync.Request{
		UnsubscribeRooms: []string{"!room1:example.com"},
	})

	if cs.IsRoomInSubscription("!room1:example.com") {
		t.Error("IsRoomInSubscription should return false after unsubscribing")
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	cs := slidingsync.NewConnState("@alice:example.com", "deviceA", "conn1")

	limit := int64(20)
	cs.ProcessRequest(&slidingsync.Request{
		Lists: map[string]slidingsync.RequestList{
			"main": {
				Ranges:        [][2]int64{{0, 9}},
				TimelineLimit: &limit,
			},
		},
		RoomSubscriptions: map[string]slidingsync.RoomSubscription{
			"!room1:example.com": {TimelineLimit: &limit},
		},
	})
	cs.MarkRoomSent("!room1:example.com", 5)
	cs.NextPos()
	cs.NextPos()
	cs.LastPDUPos = 100
	cs.LastReceiptPos = 50

	snap, err := cs.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot returned error: %v", err)
	}
	if snap == "" {
		t.Fatal("Snapshot returned empty string")
	}

	restored, err := slidingsync.RestoreConnState("@alice:example.com", "deviceA", "conn1", cs.Pos(), snap)
	if err != nil {
		t.Fatalf("RestoreConnState returned error: %v", err)
	}

	if restored.UserID != cs.UserID {
		t.Errorf("UserID: got %q, want %q", restored.UserID, cs.UserID)
	}
	if restored.DeviceID != cs.DeviceID {
		t.Errorf("DeviceID: got %q, want %q", restored.DeviceID, cs.DeviceID)
	}
	if restored.ConnID != cs.ConnID {
		t.Errorf("ConnID: got %q, want %q", restored.ConnID, cs.ConnID)
	}
	if restored.Pos() != cs.Pos() {
		t.Errorf("Pos: got %d, want %d", restored.Pos(), cs.Pos())
	}
	if restored.LastPDUPos != cs.LastPDUPos {
		t.Errorf("LastPDUPos: got %d, want %d", restored.LastPDUPos, cs.LastPDUPos)
	}
	if restored.LastReceiptPos != cs.LastReceiptPos {
		t.Errorf("LastReceiptPos: got %d, want %d", restored.LastReceiptPos, cs.LastReceiptPos)
	}

	if _, ok := restored.Lists["main"]; !ok {
		t.Error("Lists[main] missing after restore")
	}
	if _, ok := restored.RoomSubscriptions["!room1:example.com"]; !ok {
		t.Error("RoomSubscriptions[!room1] missing after restore")
	}

	pos, found := restored.RoomSentAt("!room1:example.com")
	if !found {
		t.Error("SentRooms[!room1] missing after restore")
	}
	if pos != 5 {
		t.Errorf("SentRooms[!room1] pos: got %d, want 5", pos)
	}
}

func TestSnapshotRestoreEmptyState(t *testing.T) {
	cs := slidingsync.NewConnState("@bob:example.com", "deviceB", "conn2")

	snap, err := cs.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot of empty state returned error: %v", err)
	}

	restored, err := slidingsync.RestoreConnState("@bob:example.com", "deviceB", "conn2", 0, snap)
	if err != nil {
		t.Fatalf("RestoreConnState returned error: %v", err)
	}

	if restored.Pos() != 0 {
		t.Errorf("Pos: got %d, want 0", restored.Pos())
	}
	if len(restored.Lists) != 0 {
		t.Errorf("Lists: got %v, want empty", restored.Lists)
	}
	if len(restored.RoomSubscriptions) != 0 {
		t.Errorf("RoomSubscriptions: got %v, want empty", restored.RoomSubscriptions)
	}
}

func TestRestoreConnStateInvalidJSON(t *testing.T) {
	_, err := slidingsync.RestoreConnState("@alice:example.com", "deviceA", "conn1", 0, "not-valid-json")
	if err == nil {
		t.Error("RestoreConnState should return error for invalid JSON")
	}
}

func TestProcessRequestNilRequest(t *testing.T) {
	cs := slidingsync.NewConnState("@alice:example.com", "deviceA", "conn1")
	// Should not panic on nil request — the function should be a no-op.
	cs.ProcessRequest(nil)
}
