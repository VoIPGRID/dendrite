// Copyright 2024 New Vector Ltd.
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

package slidingsync

import (
	"reflect"
	"testing"
)

func strPtr(s string) *string { return &s }

// TestSortRoomsByRecency verifies that rooms are sorted most-recent first.
func TestSortRoomsByRecency(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		roomIDs   []string
		positions map[string]int64
		want      []string
	}{
		{
			name:      "empty list",
			roomIDs:   []string{},
			positions: map[string]int64{},
			want:      []string{},
		},
		{
			name:      "single room",
			roomIDs:   []string{"!a:example.com"},
			positions: map[string]int64{"!a:example.com": 5},
			want:      []string{"!a:example.com"},
		},
		{
			name:    "already sorted",
			roomIDs: []string{"!a:example.com", "!b:example.com", "!c:example.com"},
			positions: map[string]int64{
				"!a:example.com": 30,
				"!b:example.com": 20,
				"!c:example.com": 10,
			},
			want: []string{"!a:example.com", "!b:example.com", "!c:example.com"},
		},
		{
			name:    "reverse order",
			roomIDs: []string{"!c:example.com", "!b:example.com", "!a:example.com"},
			positions: map[string]int64{
				"!a:example.com": 30,
				"!b:example.com": 20,
				"!c:example.com": 10,
			},
			want: []string{"!a:example.com", "!b:example.com", "!c:example.com"},
		},
		{
			name:    "random order",
			roomIDs: []string{"!b:example.com", "!c:example.com", "!a:example.com"},
			positions: map[string]int64{
				"!a:example.com": 100,
				"!b:example.com": 50,
				"!c:example.com": 75,
			},
			want: []string{"!a:example.com", "!c:example.com", "!b:example.com"},
		},
		{
			name:    "missing position treated as 0 (sorted last)",
			roomIDs: []string{"!a:example.com", "!b:example.com", "!c:example.com"},
			positions: map[string]int64{
				"!b:example.com": 10,
				// !a and !c have no entry
			},
			want: []string{"!b:example.com", "!a:example.com", "!c:example.com"},
		},
		{
			name:    "stable sort preserves order for equal positions",
			roomIDs: []string{"!x:example.com", "!y:example.com", "!z:example.com"},
			positions: map[string]int64{
				"!x:example.com": 5,
				"!y:example.com": 5,
				"!z:example.com": 5,
			},
			// All equal — stable sort should keep the original order.
			want: []string{"!x:example.com", "!y:example.com", "!z:example.com"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := SortRoomsByRecency(tc.roomIDs, tc.positions)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("SortRoomsByRecency() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestSortRoomsByRecencyDoesNotMutateInput ensures the function does not
// modify the original roomIDs slice.
func TestSortRoomsByRecencyDoesNotMutateInput(t *testing.T) {
	t.Parallel()

	original := []string{"!c:example.com", "!a:example.com", "!b:example.com"}
	positions := map[string]int64{
		"!a:example.com": 30,
		"!b:example.com": 20,
		"!c:example.com": 10,
	}

	inputCopy := make([]string, len(original))
	copy(inputCopy, original)

	SortRoomsByRecency(original, positions)

	if !reflect.DeepEqual(original, inputCopy) {
		t.Errorf("input slice was mutated: got %v, want %v", original, inputCopy)
	}
}

// TestFilterRoomsNilFilters verifies that nil filters pass all rooms through.
func TestFilterRoomsNilFilters(t *testing.T) {
	t.Parallel()

	roomIDs := []string{"!a:example.com", "!b:example.com", "!c:example.com"}
	meta := map[string]*RoomMeta{
		"!a:example.com": {IsEncrypted: true},
		"!b:example.com": {IsDM: true},
		"!c:example.com": {},
	}

	got := FilterRooms(roomIDs, nil, meta)
	if !reflect.DeepEqual(got, roomIDs) {
		t.Errorf("FilterRooms(nil filters) = %v, want %v", got, roomIDs)
	}
}

// TestFilterRoomsIsDM verifies the is_dm filter.
func TestFilterRoomsIsDM(t *testing.T) {
	t.Parallel()

	roomIDs := []string{"!dm:example.com", "!room:example.com", "!dm2:example.com"}
	meta := map[string]*RoomMeta{
		"!dm:example.com":   {IsDM: true},
		"!room:example.com": {IsDM: false},
		"!dm2:example.com":  {IsDM: true},
	}

	t.Run("filter DMs only", func(t *testing.T) {
		filters := &RequestFilters{IsDM: BoolPtr(true)}
		got := FilterRooms(roomIDs, filters, meta)
		want := []string{"!dm:example.com", "!dm2:example.com"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("filter non-DMs only", func(t *testing.T) {
		filters := &RequestFilters{IsDM: BoolPtr(false)}
		got := FilterRooms(roomIDs, filters, meta)
		want := []string{"!room:example.com"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
}

// TestFilterRoomsIsEncrypted verifies the is_encrypted filter.
func TestFilterRoomsIsEncrypted(t *testing.T) {
	t.Parallel()

	roomIDs := []string{"!enc:example.com", "!plain:example.com"}
	meta := map[string]*RoomMeta{
		"!enc:example.com":   {IsEncrypted: true},
		"!plain:example.com": {IsEncrypted: false},
	}

	t.Run("encrypted only", func(t *testing.T) {
		filters := &RequestFilters{IsEncrypted: BoolPtr(true)}
		got := FilterRooms(roomIDs, filters, meta)
		want := []string{"!enc:example.com"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("unencrypted only", func(t *testing.T) {
		filters := &RequestFilters{IsEncrypted: BoolPtr(false)}
		got := FilterRooms(roomIDs, filters, meta)
		want := []string{"!plain:example.com"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
}

// TestFilterRoomsIsInvite verifies the is_invite filter.
func TestFilterRoomsIsInvite(t *testing.T) {
	t.Parallel()

	roomIDs := []string{"!inv:example.com", "!joined:example.com"}
	meta := map[string]*RoomMeta{
		"!inv:example.com":    {Membership: "invite"},
		"!joined:example.com": {Membership: "join"},
	}

	t.Run("invited rooms only", func(t *testing.T) {
		filters := &RequestFilters{IsInvite: BoolPtr(true)}
		got := FilterRooms(roomIDs, filters, meta)
		want := []string{"!inv:example.com"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("non-invited rooms only", func(t *testing.T) {
		filters := &RequestFilters{IsInvite: BoolPtr(false)}
		got := FilterRooms(roomIDs, filters, meta)
		want := []string{"!joined:example.com"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
}

// TestFilterRoomsRoomTypes verifies the room_types allowlist filter.
func TestFilterRoomsRoomTypes(t *testing.T) {
	t.Parallel()

	spaceType := "m.space"
	roomIDs := []string{
		"!space:example.com",
		"!room:example.com",
		"!custom:example.com",
	}
	meta := map[string]*RoomMeta{
		"!space:example.com":  {RoomType: &spaceType},
		"!room:example.com":   {RoomType: nil}, // default room type
		"!custom:example.com": {RoomType: strPtr("io.element.custom")},
	}

	t.Run("spaces only", func(t *testing.T) {
		filters := &RequestFilters{RoomTypes: []*string{&spaceType}}
		got := FilterRooms(roomIDs, filters, meta)
		want := []string{"!space:example.com"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("default room type (null) only", func(t *testing.T) {
		filters := &RequestFilters{RoomTypes: []*string{nil}}
		got := FilterRooms(roomIDs, filters, meta)
		want := []string{"!room:example.com"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("null and space type", func(t *testing.T) {
		filters := &RequestFilters{RoomTypes: []*string{nil, &spaceType}}
		got := FilterRooms(roomIDs, filters, meta)
		want := []string{"!space:example.com", "!room:example.com"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
}

// TestFilterRoomsNotRoomTypes verifies the not_room_types denylist filter.
func TestFilterRoomsNotRoomTypes(t *testing.T) {
	t.Parallel()

	spaceType := "m.space"
	roomIDs := []string{
		"!space:example.com",
		"!room:example.com",
		"!custom:example.com",
	}
	meta := map[string]*RoomMeta{
		"!space:example.com":  {RoomType: &spaceType},
		"!room:example.com":   {RoomType: nil},
		"!custom:example.com": {RoomType: strPtr("io.element.custom")},
	}

	t.Run("exclude spaces", func(t *testing.T) {
		filters := &RequestFilters{NotRoomTypes: []*string{&spaceType}}
		got := FilterRooms(roomIDs, filters, meta)
		want := []string{"!room:example.com", "!custom:example.com"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("exclude default room type", func(t *testing.T) {
		filters := &RequestFilters{NotRoomTypes: []*string{nil}}
		got := FilterRooms(roomIDs, filters, meta)
		want := []string{"!space:example.com", "!custom:example.com"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
}

// TestFilterRoomsCombined verifies that multiple filters are applied together.
func TestFilterRoomsCombined(t *testing.T) {
	t.Parallel()

	roomIDs := []string{
		"!enc-dm:example.com",
		"!enc-room:example.com",
		"!plain-dm:example.com",
		"!plain-room:example.com",
	}
	meta := map[string]*RoomMeta{
		"!enc-dm:example.com":    {IsEncrypted: true, IsDM: true},
		"!enc-room:example.com":  {IsEncrypted: true, IsDM: false},
		"!plain-dm:example.com":  {IsEncrypted: false, IsDM: true},
		"!plain-room:example.com": {IsEncrypted: false, IsDM: false},
	}

	filters := &RequestFilters{
		IsEncrypted: BoolPtr(true),
		IsDM:        BoolPtr(true),
	}
	got := FilterRooms(roomIDs, filters, meta)
	want := []string{"!enc-dm:example.com"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// TestExtractRange verifies the sliding window ExtractRange function.
func TestExtractRange(t *testing.T) {
	t.Parallel()

	rooms := []string{"r0", "r1", "r2", "r3", "r4"}

	tests := []struct {
		name  string
		input []string
		r     [2]int64
		want  []string
	}{
		{
			name:  "full range",
			input: rooms,
			r:     [2]int64{0, 4},
			want:  []string{"r0", "r1", "r2", "r3", "r4"},
		},
		{
			name:  "first two",
			input: rooms,
			r:     [2]int64{0, 1},
			want:  []string{"r0", "r1"},
		},
		{
			name:  "middle slice",
			input: rooms,
			r:     [2]int64{2, 3},
			want:  []string{"r2", "r3"},
		},
		{
			name:  "single element",
			input: rooms,
			r:     [2]int64{2, 2},
			want:  []string{"r2"},
		},
		{
			name:  "clamp end beyond list",
			input: rooms,
			r:     [2]int64{3, 100},
			want:  []string{"r3", "r4"},
		},
		{
			name:  "start out of bounds returns nil",
			input: rooms,
			r:     [2]int64{10, 20},
			want:  nil,
		},
		{
			name:  "empty list returns nil",
			input: []string{},
			r:     [2]int64{0, 5},
			want:  nil,
		},
		{
			name:  "negative start clamped to 0",
			input: rooms,
			r:     [2]int64{-3, 1},
			want:  []string{"r0", "r1"},
		},
		{
			name:  "inverted range (end < start) returns nil",
			input: rooms,
			r:     [2]int64{3, 1},
			want:  nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ExtractRange(tc.input, tc.r)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ExtractRange(%v, %v) = %v, want %v", tc.input, tc.r, got, tc.want)
			}
		})
	}
}
