// Copyright 2024 New Vector Ltd.
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

package slidingsync

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestMergeSubscriptionBothNonNil verifies that when both subscriptions are
// provided the merge uses the maximum timeline_limit and the union of
// required_state.
func TestMergeSubscriptionBothNonNil(t *testing.T) {
	t.Parallel()

	listSub := &RoomSubscription{
		TimelineLimit: Int64Ptr(10),
		RequiredState: [][2]string{
			{"m.room.name", ""},
			{"m.room.topic", ""},
		},
	}
	roomSub := &RoomSubscription{
		TimelineLimit: Int64Ptr(20),
		RequiredState: [][2]string{
			{"m.room.avatar", ""},
		},
	}

	merged := MergeSubscription(listSub, roomSub)

	if merged.TimelineLimit == nil {
		t.Fatal("merged.TimelineLimit is nil")
	}
	if *merged.TimelineLimit != 20 {
		t.Errorf("merged.TimelineLimit = %d, want 20", *merged.TimelineLimit)
	}

	wantState := [][2]string{
		{"m.room.name", ""},
		{"m.room.topic", ""},
		{"m.room.avatar", ""},
	}
	if !reflect.DeepEqual(merged.RequiredState, wantState) {
		t.Errorf("merged.RequiredState = %v, want %v", merged.RequiredState, wantState)
	}
}

// TestMergeSubscriptionListSubNil verifies that a nil list subscription
// falls back to the room subscription values.
func TestMergeSubscriptionListSubNil(t *testing.T) {
	t.Parallel()

	roomSub := &RoomSubscription{
		TimelineLimit: Int64Ptr(5),
		RequiredState: [][2]string{{"m.room.member", "*"}},
	}

	merged := MergeSubscription(nil, roomSub)

	if merged.TimelineLimit == nil || *merged.TimelineLimit != 5 {
		t.Errorf("merged.TimelineLimit = %v, want 5", merged.TimelineLimit)
	}
	if !reflect.DeepEqual(merged.RequiredState, roomSub.RequiredState) {
		t.Errorf("merged.RequiredState = %v, want %v", merged.RequiredState, roomSub.RequiredState)
	}
}

// TestMergeSubscriptionRoomSubNil verifies that a nil room subscription
// falls back to the list subscription values.
func TestMergeSubscriptionRoomSubNil(t *testing.T) {
	t.Parallel()

	listSub := &RoomSubscription{
		TimelineLimit: Int64Ptr(15),
		RequiredState: [][2]string{{"m.room.name", ""}},
	}

	merged := MergeSubscription(listSub, nil)

	if merged.TimelineLimit == nil || *merged.TimelineLimit != 15 {
		t.Errorf("merged.TimelineLimit = %v, want 15", merged.TimelineLimit)
	}
	if !reflect.DeepEqual(merged.RequiredState, listSub.RequiredState) {
		t.Errorf("merged.RequiredState = %v, want %v", merged.RequiredState, listSub.RequiredState)
	}
}

// TestMergeSubscriptionBothNil verifies safe handling when both arguments are nil.
func TestMergeSubscriptionBothNil(t *testing.T) {
	t.Parallel()

	merged := MergeSubscription(nil, nil)

	if merged.TimelineLimit == nil || *merged.TimelineLimit != 0 {
		t.Errorf("merged.TimelineLimit = %v, want 0", merged.TimelineLimit)
	}
	if len(merged.RequiredState) != 0 {
		t.Errorf("merged.RequiredState = %v, want empty", merged.RequiredState)
	}
}

// TestMergeSubscriptionListLimitHigher verifies list timeline_limit wins when higher.
func TestMergeSubscriptionListLimitHigher(t *testing.T) {
	t.Parallel()

	listSub := &RoomSubscription{TimelineLimit: Int64Ptr(100)}
	roomSub := &RoomSubscription{TimelineLimit: Int64Ptr(1)}

	merged := MergeSubscription(listSub, roomSub)

	if merged.TimelineLimit == nil || *merged.TimelineLimit != 100 {
		t.Errorf("merged.TimelineLimit = %v, want 100", merged.TimelineLimit)
	}
}

// TestMergeSubscriptionNilTimelineLimits verifies that nil timeline limits are
// treated as 0 and the merge produces 0.
func TestMergeSubscriptionNilTimelineLimits(t *testing.T) {
	t.Parallel()

	listSub := &RoomSubscription{} // TimelineLimit is nil
	roomSub := &RoomSubscription{} // TimelineLimit is nil

	merged := MergeSubscription(listSub, roomSub)

	if merged.TimelineLimit == nil || *merged.TimelineLimit != 0 {
		t.Errorf("merged.TimelineLimit = %v, want 0", merged.TimelineLimit)
	}
}

// rawJSON returns a json.RawMessage from the given JSON string for test use.
func rawJSON(s string) json.RawMessage {
	return json.RawMessage(s)
}

// TestBuildRoomResponseInitial verifies that isInitial sets the initial flag.
func TestBuildRoomResponseInitial(t *testing.T) {
	t.Parallel()

	data := &RoomData{
		Name:              "Test Room",
		NotificationCount: 3,
		HighlightCount:    1,
		JoinedCount:       5,
		Initial:           true,
		Timestamp:         1700000000000,
		BumpStamp:         42,
	}

	resp := BuildRoomResponse(data, true)

	if resp.Name != "Test Room" {
		t.Errorf("Name = %q, want %q", resp.Name, "Test Room")
	}
	if resp.Initial == nil || !*resp.Initial {
		t.Error("Initial should be true")
	}
	if resp.NotificationCount == nil || *resp.NotificationCount != 3 {
		t.Errorf("NotificationCount = %v, want 3", resp.NotificationCount)
	}
	if resp.HighlightCount == nil || *resp.HighlightCount != 1 {
		t.Errorf("HighlightCount = %v, want 1", resp.HighlightCount)
	}
	if resp.JoinedCount == nil || *resp.JoinedCount != 5 {
		t.Errorf("JoinedCount = %v, want 5", resp.JoinedCount)
	}
	if resp.Timestamp == nil || *resp.Timestamp != 1700000000000 {
		t.Errorf("Timestamp = %v, want 1700000000000", resp.Timestamp)
	}
	if resp.BumpStamp == nil || *resp.BumpStamp != 42 {
		t.Errorf("BumpStamp = %v, want 42", resp.BumpStamp)
	}
}

// TestBuildRoomResponseNotInitial verifies that isInitial=false leaves
// the initial field unset.
func TestBuildRoomResponseNotInitial(t *testing.T) {
	t.Parallel()

	data := &RoomData{
		Name: "Some Room",
	}

	resp := BuildRoomResponse(data, false)

	if resp.Initial != nil {
		t.Errorf("Initial should be nil for non-initial response, got %v", *resp.Initial)
	}
}

// TestBuildRoomResponseWithTimeline verifies that timeline and required_state
// are forwarded verbatim.
func TestBuildRoomResponseWithTimeline(t *testing.T) {
	t.Parallel()

	data := &RoomData{
		Timeline: []json.RawMessage{
			rawJSON(`{"type":"m.room.message"}`),
			rawJSON(`{"type":"m.room.message"}`),
		},
		RequiredState: []json.RawMessage{
			rawJSON(`{"type":"m.room.name"}`),
		},
	}

	resp := BuildRoomResponse(data, false)

	if len(resp.Timeline) != 2 {
		t.Errorf("len(Timeline) = %d, want 2", len(resp.Timeline))
	}
	if len(resp.RequiredState) != 1 {
		t.Errorf("len(RequiredState) = %d, want 1", len(resp.RequiredState))
	}
}

// TestBuildRoomResponseHeroes verifies that heroes are forwarded.
func TestBuildRoomResponseHeroes(t *testing.T) {
	t.Parallel()

	data := &RoomData{
		Heroes: []Hero{
			{UserID: "@alice:example.com", Name: "Alice"},
			{UserID: "@bob:example.com", Name: "Bob"},
		},
	}

	resp := BuildRoomResponse(data, false)

	if len(resp.Heroes) != 2 {
		t.Errorf("len(Heroes) = %d, want 2", len(resp.Heroes))
	}
	if resp.Heroes[0].UserID != "@alice:example.com" {
		t.Errorf("Heroes[0].UserID = %q, want @alice:example.com", resp.Heroes[0].UserID)
	}
}

// TestBuildRoomResponseZeroCountsAreIncluded verifies that zero notification
// and highlight counts are still included in the response (as *int64(0)).
func TestBuildRoomResponseZeroCountsAreIncluded(t *testing.T) {
	t.Parallel()

	data := &RoomData{
		NotificationCount: 0,
		HighlightCount:    0,
	}

	resp := BuildRoomResponse(data, false)

	if resp.NotificationCount == nil {
		t.Error("NotificationCount should not be nil even when 0")
	}
	if resp.HighlightCount == nil {
		t.Error("HighlightCount should not be nil even when 0")
	}
}

// TestBuildRoomResponsePrevBatch verifies PrevBatch is forwarded when set.
func TestBuildRoomResponsePrevBatch(t *testing.T) {
	t.Parallel()

	data := &RoomData{PrevBatch: "t42-token"}
	resp := BuildRoomResponse(data, false)

	if resp.PrevBatch != "t42-token" {
		t.Errorf("PrevBatch = %q, want %q", resp.PrevBatch, "t42-token")
	}
}

// TestBuildRoomResponseNumLive verifies NumLive is forwarded when positive.
func TestBuildRoomResponseNumLive(t *testing.T) {
	t.Parallel()

	data := &RoomData{NumLive: 3}
	resp := BuildRoomResponse(data, false)

	if resp.NumLive == nil || *resp.NumLive != 3 {
		t.Errorf("NumLive = %v, want 3", resp.NumLive)
	}
}
