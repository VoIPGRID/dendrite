// Copyright 2024 New Vector Ltd.
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

package slidingsync_test

import (
	"encoding/json"
	"testing"

	"github.com/element-hq/dendrite/syncapi/slidingsync"
)

// strPtr is a local helper for *string literals in test data.
func strPtr(s string) *string { return &s }

func TestRequestUnmarshalFull(t *testing.T) {
	raw := `{
		"conn_id": "conn1",
		"pos": "5",
		"txn_id": "txn42",
		"timeout": 30000,
		"lists": {
			"main": {
				"ranges": [[0, 9]],
				"sort": ["by_notification_level", "by_recency"],
				"required_state": [["m.room.name", ""], ["m.room.member", "@alice:example.com"]],
				"timeline_limit": 50,
				"filters": {
					"is_dm": true,
					"is_encrypted": false,
					"room_name_like": "test",
					"room_types": ["m.space", null],
					"not_room_types": [null],
					"tags": ["m.favourite"],
					"not_tags": ["m.lowpriority"]
				},
				"bump_event_types": ["m.room.message"],
				"slow_get_all_rooms": false
			}
		},
		"room_subscriptions": {
			"!room1:example.com": {
				"required_state": [["m.room.topic", ""]],
				"timeline_limit": 10
			}
		},
		"unsubscribe_rooms": ["!old:example.com"],
		"extensions": {
			"e2ee": {"enabled": true},
			"to_device": {"enabled": true, "since": "tok1", "limit": 100},
			"account_data": {"enabled": true, "lists": ["main"], "rooms": ["!room1:example.com"]},
			"typing": {"enabled": true, "lists": ["main"]},
			"receipts": {"enabled": false},
			"presence": {"enabled": true}
		}
	}`

	var req slidingsync.Request
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatalf("unexpected unmarshal error: %v", err)
	}

	if req.ConnID != "conn1" {
		t.Errorf("ConnID: got %q, want %q", req.ConnID, "conn1")
	}
	if req.Pos != "5" {
		t.Errorf("Pos: got %q, want %q", req.Pos, "5")
	}
	if req.TxnID != "txn42" {
		t.Errorf("TxnID: got %q, want %q", req.TxnID, "txn42")
	}
	if req.Timeout != 30000 {
		t.Errorf("Timeout: got %d, want %d", req.Timeout, 30000)
	}

	mainList, ok := req.Lists["main"]
	if !ok {
		t.Fatal("Lists[main] missing")
	}
	if len(mainList.Ranges) != 1 || mainList.Ranges[0] != [2]int64{0, 9} {
		t.Errorf("Ranges: got %v, want [[0 9]]", mainList.Ranges)
	}
	if len(mainList.Sort) != 2 {
		t.Errorf("Sort len: got %d, want 2", len(mainList.Sort))
	}
	if len(mainList.RequiredState) != 2 {
		t.Errorf("RequiredState len: got %d, want 2", len(mainList.RequiredState))
	}
	if mainList.TimelineLimit == nil || *mainList.TimelineLimit != 50 {
		t.Errorf("TimelineLimit: got %v, want 50", mainList.TimelineLimit)
	}

	f := mainList.Filters
	if f == nil {
		t.Fatal("Filters is nil")
	}
	if f.IsDM == nil || !*f.IsDM {
		t.Errorf("IsDM: got %v, want true", f.IsDM)
	}
	if f.IsEncrypted == nil || *f.IsEncrypted {
		t.Errorf("IsEncrypted: got %v, want false", f.IsEncrypted)
	}
	if f.RoomNameLike != "test" {
		t.Errorf("RoomNameLike: got %q, want %q", f.RoomNameLike, "test")
	}
	// room_types: ["m.space", null] — two elements, second is nil
	if len(f.RoomTypes) != 2 {
		t.Errorf("RoomTypes len: got %d, want 2", len(f.RoomTypes))
	} else {
		if f.RoomTypes[0] == nil || *f.RoomTypes[0] != "m.space" {
			t.Errorf("RoomTypes[0]: got %v, want m.space", f.RoomTypes[0])
		}
		if f.RoomTypes[1] != nil {
			t.Errorf("RoomTypes[1]: got %v, want nil (default room type)", f.RoomTypes[1])
		}
	}
	// not_room_types: [null] — one nil element
	if len(f.NotRoomTypes) != 1 || f.NotRoomTypes[0] != nil {
		t.Errorf("NotRoomTypes: got %v, want [nil]", f.NotRoomTypes)
	}
	if len(f.Tags) != 1 || f.Tags[0] != "m.favourite" {
		t.Errorf("Tags: got %v, want [m.favourite]", f.Tags)
	}
	if len(f.NotTags) != 1 || f.NotTags[0] != "m.lowpriority" {
		t.Errorf("NotTags: got %v, want [m.lowpriority]", f.NotTags)
	}

	if mainList.SlowGetAllRooms == nil || *mainList.SlowGetAllRooms {
		t.Errorf("SlowGetAllRooms: got %v, want false", mainList.SlowGetAllRooms)
	}

	sub, ok := req.RoomSubscriptions["!room1:example.com"]
	if !ok {
		t.Fatal("RoomSubscriptions[!room1] missing")
	}
	if sub.TimelineLimit == nil || *sub.TimelineLimit != 10 {
		t.Errorf("sub.TimelineLimit: got %v, want 10", sub.TimelineLimit)
	}

	if len(req.UnsubscribeRooms) != 1 || req.UnsubscribeRooms[0] != "!old:example.com" {
		t.Errorf("UnsubscribeRooms: got %v", req.UnsubscribeRooms)
	}

	// Extensions
	ext := req.Extensions
	if ext.E2EE == nil || ext.E2EE.Enabled == nil || !*ext.E2EE.Enabled {
		t.Errorf("E2EE.Enabled: got %v, want true", ext.E2EE)
	}
	if ext.ToDevice == nil || ext.ToDevice.Since != "tok1" {
		t.Errorf("ToDevice.Since: got %v", ext.ToDevice)
	}
	if ext.ToDevice.Limit == nil || *ext.ToDevice.Limit != 100 {
		t.Errorf("ToDevice.Limit: got %v, want 100", ext.ToDevice.Limit)
	}
	if ext.AccountData == nil || len(ext.AccountData.Lists) != 1 {
		t.Errorf("AccountData: got %v", ext.AccountData)
	}
	if ext.Typing == nil {
		t.Error("Typing extension is nil")
	}
	if ext.Receipts == nil || ext.Receipts.Enabled == nil || *ext.Receipts.Enabled {
		t.Errorf("Receipts.Enabled: got %v, want false", ext.Receipts)
	}
	if ext.Presence == nil || ext.Presence.Enabled == nil || !*ext.Presence.Enabled {
		t.Errorf("Presence.Enabled: got %v, want true", ext.Presence)
	}
}

func TestRequestUnmarshalMinimal(t *testing.T) {
	raw := `{}`

	var req slidingsync.Request
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatalf("unexpected unmarshal error: %v", err)
	}

	if req.ConnID != "" {
		t.Errorf("ConnID: got %q, want empty", req.ConnID)
	}
	if req.Lists != nil {
		t.Errorf("Lists: got %v, want nil", req.Lists)
	}
	if req.RoomSubscriptions != nil {
		t.Errorf("RoomSubscriptions: got %v, want nil", req.RoomSubscriptions)
	}
	if req.UnsubscribeRooms != nil {
		t.Errorf("UnsubscribeRooms: got %v, want nil", req.UnsubscribeRooms)
	}
	// Extensions should be a zero-value struct with all nil pointers
	ext := req.Extensions
	if ext.E2EE != nil || ext.ToDevice != nil || ext.AccountData != nil ||
		ext.Typing != nil || ext.Receipts != nil || ext.Presence != nil {
		t.Errorf("Extensions: expected all nil, got %+v", ext)
	}
}

func TestResponseMarshalFull(t *testing.T) {
	roomEvent := json.RawMessage(`{"type":"m.room.message","content":{"body":"hello"}}`)
	stateEvent := json.RawMessage(`{"type":"m.room.name","content":{"name":"Test Room"}}`)

	notif := int64(3)
	highlight := int64(1)
	initial := true
	joinedCount := 5

	resp := slidingsync.Response{
		Pos:   "42",
		TxnID: "txn1",
		Lists: map[string]slidingsync.ResponseList{
			"main": {
				Count: 100,
				Ops: []slidingsync.SlidingOp{
					{
						Op:      slidingsync.SlidingOpSync,
						Range:   [2]int64{0, 9},
						RoomIDs: []string{"!room1:example.com", "!room2:example.com"},
					},
				},
			},
		},
		Rooms: map[string]slidingsync.RoomResponse{
			"!room1:example.com": {
				Name:              "Test Room",
				RequiredState:     []json.RawMessage{stateEvent},
				Timeline:          []json.RawMessage{roomEvent},
				NotificationCount: &notif,
				HighlightCount:    &highlight,
				Initial:           &initial,
				JoinedCount:       &joinedCount,
				Heroes: []slidingsync.Hero{
					{UserID: "@alice:example.com", Name: "Alice", Avatar: "mxc://example.com/abc"},
				},
			},
		},
	}

	data, err := json.Marshal(&resp)
	if err != nil {
		t.Fatalf("unexpected marshal error: %v", err)
	}

	// Round-trip to verify structure
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unexpected decode error: %v", err)
	}

	if _, ok := decoded["pos"]; !ok {
		t.Error("pos field missing from response")
	}
	if _, ok := decoded["lists"]; !ok {
		t.Error("lists field missing from response")
	}
	if _, ok := decoded["rooms"]; !ok {
		t.Error("rooms field missing from response")
	}

	// Verify pos is correct
	var pos string
	if err := json.Unmarshal(decoded["pos"], &pos); err != nil || pos != "42" {
		t.Errorf("pos: got %q, want %q", pos, "42")
	}
}

func TestResponseMarshalOmitsEmpty(t *testing.T) {
	resp := slidingsync.Response{
		Pos: "1",
	}

	data, err := json.Marshal(&resp)
	if err != nil {
		t.Fatalf("unexpected marshal error: %v", err)
	}

	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unexpected decode error: %v", err)
	}

	// pos must always be present
	if _, ok := decoded["pos"]; !ok {
		t.Error("pos field missing")
	}
	// empty/nil fields must be omitted
	for _, field := range []string{"txn_id", "lists", "rooms"} {
		if _, ok := decoded[field]; ok {
			t.Errorf("field %q should be omitted when empty, but was present", field)
		}
	}
}

func TestOptionalBoolPointer(t *testing.T) {
	// nil *bool must not appear in JSON output (omitempty)
	req := slidingsync.RequestFilters{}
	data, err := json.Marshal(&req)
	if err != nil {
		t.Fatalf("unexpected marshal error: %v", err)
	}
	if string(data) != "{}" {
		t.Errorf("empty RequestFilters: got %s, want {}", data)
	}

	// false *bool must appear when explicitly set
	f := slidingsync.BoolPtr(false)
	req.IsDM = f
	data, err = json.Marshal(&req)
	if err != nil {
		t.Fatalf("unexpected marshal error: %v", err)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unexpected decode error: %v", err)
	}
	if _, ok := decoded["is_dm"]; !ok {
		t.Error("is_dm should be present when set to false via pointer")
	}
	var isDM bool
	if err := json.Unmarshal(decoded["is_dm"], &isDM); err != nil || isDM {
		t.Errorf("is_dm: got %v, want false", isDM)
	}
}

func TestSlidingOpConstants(t *testing.T) {
	if slidingsync.SlidingOpSync != "SYNC" {
		t.Errorf("SlidingOpSync: got %q, want %q", slidingsync.SlidingOpSync, "SYNC")
	}
	if slidingsync.SlidingOpInvalidate != "INVALIDATE" {
		t.Errorf("SlidingOpInvalidate: got %q, want %q", slidingsync.SlidingOpInvalidate, "INVALIDATE")
	}
	if slidingsync.SlidingOpDelete != "DELETE" {
		t.Errorf("SlidingOpDelete: got %q, want %q", slidingsync.SlidingOpDelete, "DELETE")
	}
	if slidingsync.SlidingOpInsert != "INSERT" {
		t.Errorf("SlidingOpInsert: got %q, want %q", slidingsync.SlidingOpInsert, "INSERT")
	}
}

func TestRequestFiltersNullRoomTypes(t *testing.T) {
	// null element in room_types represents the default room type.
	raw := `{"room_types": ["m.space", null, "m.team"], "not_room_types": [null]}`
	var f slidingsync.RequestFilters
	if err := json.Unmarshal([]byte(raw), &f); err != nil {
		t.Fatalf("unexpected unmarshal error: %v", err)
	}
	if len(f.RoomTypes) != 3 {
		t.Fatalf("RoomTypes len: got %d, want 3", len(f.RoomTypes))
	}
	if f.RoomTypes[0] == nil || *f.RoomTypes[0] != "m.space" {
		t.Errorf("RoomTypes[0]: got %v, want m.space", f.RoomTypes[0])
	}
	if f.RoomTypes[1] != nil {
		t.Errorf("RoomTypes[1]: got %v, want nil (default room type)", f.RoomTypes[1])
	}
	if f.RoomTypes[2] == nil || *f.RoomTypes[2] != "m.team" {
		t.Errorf("RoomTypes[2]: got %v, want m.team", f.RoomTypes[2])
	}
	if len(f.NotRoomTypes) != 1 || f.NotRoomTypes[0] != nil {
		t.Errorf("NotRoomTypes: got %v, want [nil]", f.NotRoomTypes)
	}
}

func TestRoomTypesRoundTrip(t *testing.T) {
	// Verify that null elements survive a marshal/unmarshal round-trip.
	original := slidingsync.RequestFilters{
		RoomTypes: []*string{strPtr("m.space"), nil, strPtr("m.team")},
	}
	data, err := json.Marshal(&original)
	if err != nil {
		t.Fatalf("unexpected marshal error: %v", err)
	}
	var restored slidingsync.RequestFilters
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatalf("unexpected unmarshal error: %v", err)
	}
	if len(restored.RoomTypes) != 3 {
		t.Fatalf("RoomTypes len after round-trip: got %d, want 3", len(restored.RoomTypes))
	}
	if restored.RoomTypes[1] != nil {
		t.Errorf("RoomTypes[1] after round-trip: got %v, want nil", restored.RoomTypes[1])
	}
}

func TestExtensionRequestMarshal(t *testing.T) {
	ext := slidingsync.RequestExtensions{
		E2EE:     &slidingsync.E2EEExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
		ToDevice: &slidingsync.ToDeviceExtensionRequest{Enabled: slidingsync.BoolPtr(true), Since: "s1", Limit: slidingsync.IntPtr(50)},
		AccountData: &slidingsync.AccountDataExtensionRequest{
			Enabled: slidingsync.BoolPtr(true),
			Lists:   []string{"main"},
			Rooms:   []string{"!r:example.com"},
		},
		Typing:   &slidingsync.TypingExtensionRequest{Enabled: slidingsync.BoolPtr(false)},
		Receipts: &slidingsync.ReceiptsExtensionRequest{Enabled: slidingsync.BoolPtr(false)},
		Presence: &slidingsync.PresenceExtensionRequest{Enabled: slidingsync.BoolPtr(true)},
	}

	data, err := json.Marshal(&ext)
	if err != nil {
		t.Fatalf("unexpected marshal error: %v", err)
	}

	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unexpected decode error: %v", err)
	}

	for _, key := range []string{"e2ee", "to_device", "account_data", "typing", "receipts", "presence"} {
		if _, ok := decoded[key]; !ok {
			t.Errorf("extension key %q missing from marshalled output", key)
		}
	}
}

func TestExtensionResponseMarshal(t *testing.T) {
	toDeviceEvent := json.RawMessage(`{"type":"m.new_device"}`)
	presenceEvent := json.RawMessage(`{"type":"m.presence"}`)

	ext := slidingsync.ResponseExtensions{
		E2EE: &slidingsync.E2EEExtensionResponse{
			DeviceLists: &slidingsync.DeviceLists{
				Changed: []string{"@bob:example.com"},
				Left:    []string{"@charlie:example.com"},
			},
			DeviceOneTimeKeysCount:       map[string]int{"curve25519": 10},
			DeviceUnusedFallbackKeyTypes: []string{"signed_curve25519"},
		},
		ToDevice: &slidingsync.ToDeviceExtensionResponse{
			NextBatch: "nb1",
			Events:    []json.RawMessage{toDeviceEvent},
		},
		AccountData: &slidingsync.AccountDataExtensionResponse{
			Global: []json.RawMessage{json.RawMessage(`{"type":"m.push_rules"}`)},
			Rooms: map[string][]json.RawMessage{
				"!r:example.com": {json.RawMessage(`{"type":"m.tag"}`)},
			},
		},
		Presence: &slidingsync.PresenceExtensionResponse{
			Events: []json.RawMessage{presenceEvent},
		},
	}

	data, err := json.Marshal(&ext)
	if err != nil {
		t.Fatalf("unexpected marshal error: %v", err)
	}

	// Verify nil extensions are absent.
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unexpected decode error: %v", err)
	}

	for _, key := range []string{"e2ee", "to_device", "account_data", "presence"} {
		if _, ok := decoded[key]; !ok {
			t.Errorf("extension key %q missing", key)
		}
	}
	// typing and receipts were not set, so they must be absent
	for _, key := range []string{"typing", "receipts"} {
		if _, ok := decoded[key]; ok {
			t.Errorf("extension key %q should be omitted when nil", key)
		}
	}
}

func TestBoolPtrHelpers(t *testing.T) {
	t.Run("BoolPtr true", func(t *testing.T) {
		p := slidingsync.BoolPtr(true)
		if p == nil || !*p {
			t.Errorf("BoolPtr(true): got %v", p)
		}
	})
	t.Run("BoolPtr false", func(t *testing.T) {
		p := slidingsync.BoolPtr(false)
		if p == nil || *p {
			t.Errorf("BoolPtr(false): got %v", p)
		}
	})
	t.Run("Int64Ptr", func(t *testing.T) {
		p := slidingsync.Int64Ptr(42)
		if p == nil || *p != 42 {
			t.Errorf("Int64Ptr(42): got %v", p)
		}
	})
	t.Run("IntPtr", func(t *testing.T) {
		p := slidingsync.IntPtr(7)
		if p == nil || *p != 7 {
			t.Errorf("IntPtr(7): got %v", p)
		}
	})
}

func TestIncludeOldRoomsUnmarshal(t *testing.T) {
	raw := `{
		"timeline_limit": 5,
		"required_state": [["m.room.member", "@alice:example.com"]]
	}`
	var ior slidingsync.IncludeOldRooms
	if err := json.Unmarshal([]byte(raw), &ior); err != nil {
		t.Fatalf("unexpected unmarshal error: %v", err)
	}
	if ior.TimelineLimit == nil || *ior.TimelineLimit != 5 {
		t.Errorf("TimelineLimit: got %v, want 5", ior.TimelineLimit)
	}
	if len(ior.RequiredState) != 1 {
		t.Fatalf("RequiredState len: got %d, want 1", len(ior.RequiredState))
	}
	if ior.RequiredState[0] != [2]string{"m.room.member", "@alice:example.com"} {
		t.Errorf("RequiredState[0]: got %v", ior.RequiredState[0])
	}
}

func TestHeroMarshal(t *testing.T) {
	hero := slidingsync.Hero{
		UserID: "@dave:example.com",
		Name:   "Dave",
		Avatar: "mxc://example.com/xyz",
	}
	data, err := json.Marshal(&hero)
	if err != nil {
		t.Fatalf("unexpected marshal error: %v", err)
	}
	var decoded map[string]string
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unexpected decode error: %v", err)
	}
	if decoded["user_id"] != "@dave:example.com" {
		t.Errorf("user_id: got %q, want %q", decoded["user_id"], "@dave:example.com")
	}
	if decoded["displayname"] != "Dave" {
		t.Errorf("displayname: got %q, want %q", decoded["displayname"], "Dave")
	}
	if decoded["avatar_url"] != "mxc://example.com/xyz" {
		t.Errorf("avatar_url: got %q, want %q", decoded["avatar_url"], "mxc://example.com/xyz")
	}
}

func TestHeroMarshalOmitsEmpty(t *testing.T) {
	hero := slidingsync.Hero{UserID: "@eve:example.com"}
	data, err := json.Marshal(&hero)
	if err != nil {
		t.Fatalf("unexpected marshal error: %v", err)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unexpected decode error: %v", err)
	}
	if _, ok := decoded["displayname"]; ok {
		t.Error("displayname should be omitted when empty")
	}
	if _, ok := decoded["avatar_url"]; ok {
		t.Error("avatar_url should be omitted when empty")
	}
}

func TestSlidingOpInsert(t *testing.T) {
	idx := int64(3)
	op := slidingsync.SlidingOp{
		Op:     slidingsync.SlidingOpInsert,
		Index:  &idx,
		RoomID: "!new:example.com",
	}
	data, err := json.Marshal(&op)
	if err != nil {
		t.Fatalf("unexpected marshal error: %v", err)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unexpected decode error: %v", err)
	}
	if _, ok := decoded["index"]; !ok {
		t.Error("index field missing for INSERT op")
	}
	if _, ok := decoded["room_id"]; !ok {
		t.Error("room_id field missing for INSERT op")
	}
	// room_ids should be omitted for INSERT
	if _, ok := decoded["room_ids"]; ok {
		t.Error("room_ids should be omitted for INSERT op")
	}
}
