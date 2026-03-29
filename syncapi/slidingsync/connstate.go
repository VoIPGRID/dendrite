// Copyright 2024 New Vector Ltd.
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

package slidingsync

import "encoding/json"

// ConnState tracks per-connection state for a sliding sync connection.
type ConnState struct {
	// Connection identity.
	UserID   string
	DeviceID string
	ConnID   string

	// pos is the monotonically incrementing per-connection position counter.
	pos int64

	// Lists contains active list subscriptions keyed by list name.
	Lists map[string]RequestList

	// RoomSubscriptions contains active room subscriptions keyed by room ID.
	RoomSubscriptions map[string]RoomSubscription

	// SentRooms maps room_id to the last stream position sent for that room.
	SentRooms map[string]int64

	// Last-seen stream positions per event type, used for delta computation.
	LastPDUPos         int64
	LastReceiptPos     int64
	LastAccountDataPos int64
	LastToDevicePos    int64
	LastPresencePos    int64
	LastDeviceListPos  int64
	LastTypingPos      int64
	LastInvitePos      int64
	LastNotifPos       int64
}

// NewConnState creates a new empty connection state.
func NewConnState(userID, deviceID, connID string) *ConnState {
	return &ConnState{
		UserID:            userID,
		DeviceID:          deviceID,
		ConnID:            connID,
		Lists:             make(map[string]RequestList),
		RoomSubscriptions: make(map[string]RoomSubscription),
		SentRooms:         make(map[string]int64),
	}
}

// NextPos increments and returns the next position token.
func (s *ConnState) NextPos() int64 {
	s.pos++
	return s.pos
}

// Pos returns the current position.
func (s *ConnState) Pos() int64 {
	return s.pos
}

// ProcessRequest updates the connection state based on the incoming request.
// It merges list subscriptions, applies new room subscriptions, and removes
// any explicitly unsubscribed rooms.
func (s *ConnState) ProcessRequest(req *Request) {
	if req == nil {
		return
	}

	// Merge list subscriptions.
	for name, list := range req.Lists {
		s.Lists[name] = list
	}

	// Merge room subscriptions.
	for roomID, sub := range req.RoomSubscriptions {
		s.RoomSubscriptions[roomID] = sub
	}

	// Remove explicitly unsubscribed rooms.
	for _, roomID := range req.UnsubscribeRooms {
		delete(s.RoomSubscriptions, roomID)
	}
}

// MarkRoomSent records that a room's data has been sent at the given stream position.
func (s *ConnState) MarkRoomSent(roomID string, pos int64) {
	s.SentRooms[roomID] = pos
}

// RoomSentAt returns the last position at which room data was sent, and whether
// the room has ever been sent to the client.
func (s *ConnState) RoomSentAt(roomID string) (int64, bool) {
	pos, ok := s.SentRooms[roomID]
	return pos, ok
}

// IsRoomInSubscription returns true if the room is explicitly subscribed via
// room_subscriptions (not via list membership).
func (s *ConnState) IsRoomInSubscription(roomID string) bool {
	_, ok := s.RoomSubscriptions[roomID]
	return ok
}

// connStateSnapshot is the JSON-serializable form of ConnState used for
// database persistence. The pos field is stored separately in the DB row.
type connStateSnapshot struct {
	Lists             map[string]RequestList    `json:"lists"`
	RoomSubscriptions map[string]RoomSubscription `json:"room_subscriptions"`
	SentRooms         map[string]int64          `json:"sent_rooms"`
	LastPDUPos        int64                     `json:"last_pdu_pos"`
	LastReceiptPos    int64                     `json:"last_receipt_pos"`
	LastAccountDataPos int64                    `json:"last_account_data_pos"`
	LastToDevicePos   int64                     `json:"last_to_device_pos"`
	LastPresencePos   int64                     `json:"last_presence_pos"`
	LastDeviceListPos int64                     `json:"last_device_list_pos"`
	LastTypingPos     int64                     `json:"last_typing_pos"`
	LastInvitePos     int64                     `json:"last_invite_pos"`
	LastNotifPos      int64                     `json:"last_notif_pos"`
}

// Snapshot serialises the connection state into a JSON string suitable for
// storage in the database. The pos is stored as a separate column.
func (s *ConnState) Snapshot() (string, error) {
	snap := connStateSnapshot{
		Lists:              s.Lists,
		RoomSubscriptions:  s.RoomSubscriptions,
		SentRooms:          s.SentRooms,
		LastPDUPos:         s.LastPDUPos,
		LastReceiptPos:     s.LastReceiptPos,
		LastAccountDataPos: s.LastAccountDataPos,
		LastToDevicePos:    s.LastToDevicePos,
		LastPresencePos:    s.LastPresencePos,
		LastDeviceListPos:  s.LastDeviceListPos,
		LastTypingPos:      s.LastTypingPos,
		LastInvitePos:      s.LastInvitePos,
		LastNotifPos:       s.LastNotifPos,
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// RestoreConnState deserialises a connection state from the database row values.
func RestoreConnState(userID, deviceID, connID string, pos int64, stateJSON string) (*ConnState, error) {
	var snap connStateSnapshot
	if err := json.Unmarshal([]byte(stateJSON), &snap); err != nil {
		return nil, err
	}

	// Ensure maps are never nil even if the stored JSON omitted them.
	if snap.Lists == nil {
		snap.Lists = make(map[string]RequestList)
	}
	if snap.RoomSubscriptions == nil {
		snap.RoomSubscriptions = make(map[string]RoomSubscription)
	}
	if snap.SentRooms == nil {
		snap.SentRooms = make(map[string]int64)
	}

	return &ConnState{
		UserID:             userID,
		DeviceID:           deviceID,
		ConnID:             connID,
		pos:                pos,
		Lists:              snap.Lists,
		RoomSubscriptions:  snap.RoomSubscriptions,
		SentRooms:          snap.SentRooms,
		LastPDUPos:         snap.LastPDUPos,
		LastReceiptPos:     snap.LastReceiptPos,
		LastAccountDataPos: snap.LastAccountDataPos,
		LastToDevicePos:    snap.LastToDevicePos,
		LastPresencePos:    snap.LastPresencePos,
		LastDeviceListPos:  snap.LastDeviceListPos,
		LastTypingPos:      snap.LastTypingPos,
		LastInvitePos:      snap.LastInvitePos,
		LastNotifPos:       snap.LastNotifPos,
	}, nil
}
