// Copyright 2024 New Vector Ltd.
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

package slidingsync

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	log "github.com/sirupsen/logrus"
)

// TypingProvider returns typing users for a room if updated after the given position.
type TypingProvider interface {
	GetTypingUsersIfUpdatedAfter(roomID string, position int64) (users []string, updated bool)
}

// ReceiptProvider reads read receipts from storage.
type ReceiptProvider interface {
	// RoomReceiptsAfter returns receipts for the given rooms after a stream position.
	RoomReceiptsAfter(ctx context.Context, roomIDs []string, streamPos int64) (lastPos int64, receipts []ReceiptEvent, err error)
}

// AccountDataProvider reads account data changes from storage.
type AccountDataProvider interface {
	// GetAccountDataInRange returns account data changes within a range.
	// Returns map of roomID ("" for global) -> list of data type strings changed.
	GetAccountDataInRange(ctx context.Context, userID string, from, to int64) (dataTypes map[string][]string, pos int64, err error)
	// QueryAccountData fetches the actual account data content.
	QueryAccountData(ctx context.Context, userID, roomID, dataType string) (data json.RawMessage, err error)
}

// SendToDeviceProvider reads send-to-device messages.
type SendToDeviceProvider interface {
	SendToDeviceUpdatesForSync(ctx context.Context, userID, deviceID string, from, to int64) (pos int64, events []SendToDeviceMsg, err error)
}

// DeviceListProvider provides device list change information.
type DeviceListProvider interface {
	// QueryKeyChanges returns user IDs with device key changes in the given range.
	QueryKeyChanges(ctx context.Context, fromOffset, toOffset int64) (changedUserIDs []string, latestOffset int64, err error)
	// QueryOneTimeKeysCount returns OTK counts for a device.
	QueryOneTimeKeysCount(ctx context.Context, userID, deviceID string) (otkCounts map[string]int, err error)
	// QueryUnusedFallbackKeyAlgorithms returns unused fallback key types.
	QueryUnusedFallbackKeyAlgorithms(ctx context.Context, userID, deviceID string) (algorithms []string, err error)
}

// PresenceProvider reads presence data.
type PresenceProvider interface {
	PresenceAfter(ctx context.Context, after int64) (presences []PresenceEvent, err error)
}

// ReceiptEvent is a simplified receipt event for extension processing.
type ReceiptEvent struct {
	RoomID    string
	EventID   string
	UserID    string
	Type      string // "m.read", "m.read.private"
	Timestamp int64
}

// SendToDeviceMsg is a simplified send-to-device event.
type SendToDeviceMsg struct {
	Sender  string
	Content json.RawMessage
	Type    string
}

// PresenceEvent is a simplified presence event.
type PresenceEvent struct {
	UserID          string
	Presence        string
	StatusMsg       *string
	LastActiveAgo   int64
	CurrentlyActive *bool
	StreamPos       int64
}

// ExtensionDeps holds the data providers needed by the extension dispatcher.
// Each field is an interface so callers can inject test doubles or nil-out
// providers for extensions that are not available.
type ExtensionDeps struct {
	Typing       TypingProvider
	Receipts     ReceiptProvider
	AccountData  AccountDataProvider
	SendToDevice SendToDeviceProvider
	DeviceList   DeviceListProvider
	Presence     PresenceProvider
}

// isExtensionEnabled reports whether an extension should be processed.
// Per MSC4186, nil Enabled means "use server default", which we treat as enabled.
func isExtensionEnabled(enabled *bool) bool {
	return enabled == nil || *enabled
}

// ProcessExtensions runs each enabled extension and returns a ResponseExtensions
// populated with data for this sync cycle. If req is nil or every extension is
// disabled, nil is returned.
//
// subscribedRoomIDs is the set of room IDs the client is currently watching
// (from lists + room_subscriptions). Extensions should only return data for
// rooms in this set.
//
// When isInitial is true the from-position for each extension is forced to 0
// regardless of what the ConnState holds (full snapshot delivery).
func ProcessExtensions(
	ctx context.Context,
	req *RequestExtensions,
	conn *ConnState,
	deps *ExtensionDeps,
	subscribedRoomIDs []string,
	isInitial bool,
) *ResponseExtensions {
	if req == nil {
		return nil
	}
	if req.E2EE == nil && req.ToDevice == nil && req.AccountData == nil &&
		req.Typing == nil && req.Receipts == nil && req.Presence == nil {
		return nil
	}
	if deps == nil {
		return nil
	}

	resp := &ResponseExtensions{}
	hasData := false

	if req.E2EE != nil && isExtensionEnabled(req.E2EE.Enabled) {
		r := processE2EE(ctx, req.E2EE, conn, deps, isInitial)
		if r != nil {
			resp.E2EE = r
			hasData = true
		}
	}

	if req.ToDevice != nil && isExtensionEnabled(req.ToDevice.Enabled) {
		r := processToDevice(ctx, req.ToDevice, conn, deps, isInitial)
		if r != nil {
			resp.ToDevice = r
			hasData = true
		}
	}

	if req.Typing != nil && isExtensionEnabled(req.Typing.Enabled) {
		r := processTyping(req.Typing, conn, deps, subscribedRoomIDs, isInitial)
		if r != nil {
			resp.Typing = r
			hasData = true
		}
	}

	if req.Receipts != nil && isExtensionEnabled(req.Receipts.Enabled) {
		r := processReceipts(ctx, req.Receipts, conn, deps, subscribedRoomIDs, isInitial)
		if r != nil {
			resp.Receipts = r
			hasData = true
		}
	}

	if req.AccountData != nil && isExtensionEnabled(req.AccountData.Enabled) {
		r := processAccountData(ctx, req.AccountData, conn, deps, subscribedRoomIDs, isInitial)
		if r != nil {
			resp.AccountData = r
			hasData = true
		}
	}

	if req.Presence != nil && isExtensionEnabled(req.Presence.Enabled) {
		r := processPresence(ctx, req.Presence, conn, deps, isInitial)
		if r != nil {
			resp.Presence = r
			hasData = true
		}
	}

	if !hasData {
		return nil
	}
	return resp
}

// processE2EE handles the E2EE extension: device list changes, OTK counts and
// unused fallback key types.
func processE2EE(
	ctx context.Context,
	_ *E2EEExtensionRequest,
	conn *ConnState,
	deps *ExtensionDeps,
	isInitial bool,
) *E2EEExtensionResponse {
	if deps.DeviceList == nil {
		return nil
	}

	fromPos := conn.LastDeviceListPos
	if isInitial {
		fromPos = 0
	}

	changedUserIDs, latestOffset, err := deps.DeviceList.QueryKeyChanges(ctx, fromPos, 0)
	if err != nil {
		log.WithError(err).Warn("sliding sync: E2EE extension: QueryKeyChanges failed")
	}

	otkCounts, err := deps.DeviceList.QueryOneTimeKeysCount(ctx, conn.UserID, conn.DeviceID)
	if err != nil {
		log.WithError(err).Warn("sliding sync: E2EE extension: QueryOneTimeKeysCount failed")
	}

	fallbackAlgos, err := deps.DeviceList.QueryUnusedFallbackKeyAlgorithms(ctx, conn.UserID, conn.DeviceID)
	if err != nil {
		log.WithError(err).Warn("sliding sync: E2EE extension: QueryUnusedFallbackKeyAlgorithms failed")
	}

	conn.LastDeviceListPos = latestOffset

	resp := &E2EEExtensionResponse{
		DeviceOneTimeKeysCount:       otkCounts,
		DeviceUnusedFallbackKeyTypes: fallbackAlgos,
	}
	if len(changedUserIDs) > 0 {
		resp.DeviceLists = &DeviceLists{Changed: changedUserIDs}
	}
	return resp
}

// processToDevice handles the to-device message extension.
func processToDevice(
	ctx context.Context,
	req *ToDeviceExtensionRequest,
	conn *ConnState,
	deps *ExtensionDeps,
	isInitial bool,
) *ToDeviceExtensionResponse {
	if deps.SendToDevice == nil {
		return nil
	}

	// Determine the from-position: prefer the since token from the request, but
	// fall back to the connection state (or 0 for an initial sync).
	var fromPos int64
	if isInitial {
		fromPos = 0
	} else if req.Since != "" {
		parsed, err := strconv.ParseInt(req.Since, 10, 64)
		if err != nil {
			log.WithError(err).Warn("sliding sync: to-device extension: failed to parse since token, using connection pos")
			fromPos = conn.LastToDevicePos
		} else {
			fromPos = parsed
		}
	} else {
		fromPos = conn.LastToDevicePos
	}

	newPos, msgs, err := deps.SendToDevice.SendToDeviceUpdatesForSync(ctx, conn.UserID, conn.DeviceID, fromPos, 0)
	if err != nil {
		log.WithError(err).Warn("sliding sync: to-device extension: SendToDeviceUpdatesForSync failed")
		return nil
	}

	conn.LastToDevicePos = newPos

	events := make([]json.RawMessage, 0, len(msgs))
	for _, msg := range msgs {
		raw, marshalErr := marshalToDeviceEvent(msg)
		if marshalErr != nil {
			log.WithError(marshalErr).Warn("sliding sync: to-device extension: failed to marshal event")
			continue
		}
		events = append(events, raw)
	}

	return &ToDeviceExtensionResponse{
		NextBatch: strconv.FormatInt(newPos, 10),
		Events:    events,
	}
}

// marshalToDeviceEvent converts a SendToDeviceMsg into the JSON format expected
// by MSC4186 clients: {"type": "...", "sender": "...", "content": {...}}.
func marshalToDeviceEvent(msg SendToDeviceMsg) (json.RawMessage, error) {
	ev := map[string]any{
		"type":    msg.Type,
		"sender":  msg.Sender,
		"content": msg.Content,
	}
	return json.Marshal(ev)
}

// processTyping handles the typing notification extension.
func processTyping(
	req *TypingExtensionRequest,
	conn *ConnState,
	deps *ExtensionDeps,
	subscribedRoomIDs []string,
	isInitial bool,
) *TypingExtensionResponse {
	if deps.Typing == nil {
		return nil
	}

	fromPos := conn.LastTypingPos
	if isInitial {
		fromPos = 0
	}

	rooms := make(map[string]json.RawMessage)
	for _, roomID := range subscribedRoomIDs {
		users, updated := deps.Typing.GetTypingUsersIfUpdatedAfter(roomID, fromPos)
		if !updated {
			continue
		}
		raw, err := json.Marshal(map[string]any{"user_ids": users})
		if err != nil {
			log.WithError(err).Warn("sliding sync: typing extension: failed to marshal typing users")
			continue
		}
		rooms[roomID] = raw
	}

	// Typing positions are per-room so we don't have a single new position to
	// record here; keep LastTypingPos unchanged (the provider tracks this itself).
	_ = req // req.Lists and req.Rooms would filter further; not yet implemented

	if len(rooms) == 0 {
		return nil
	}
	return &TypingExtensionResponse{Rooms: rooms}
}

// processReceipts handles the read-receipts extension.
func processReceipts(
	ctx context.Context,
	_ *ReceiptsExtensionRequest,
	conn *ConnState,
	deps *ExtensionDeps,
	subscribedRoomIDs []string,
	isInitial bool,
) *ReceiptsExtensionResponse {
	if deps.Receipts == nil {
		return nil
	}

	fromPos := conn.LastReceiptPos
	if isInitial {
		fromPos = 0
	}

	newPos, receipts, err := deps.Receipts.RoomReceiptsAfter(ctx, subscribedRoomIDs, fromPos)
	if err != nil {
		log.WithError(err).Warn("sliding sync: receipts extension: RoomReceiptsAfter failed")
		return nil
	}

	conn.LastReceiptPos = newPos

	// Build the receipt content grouped by room in MSC4186 format:
	//   { "<room_id>": { "<event_id>": { "<type>": { "<user_id>": { "ts": <ts> } } } } }
	type receiptEntry map[string]map[string]any // type -> userID -> {"ts": ...}
	byRoom := make(map[string]map[string]receiptEntry) // roomID -> eventID -> type -> ...

	for _, r := range receipts {
		// Filter private receipts that belong to other users.
		if r.Type == "m.read.private" && r.UserID != conn.UserID {
			continue
		}

		byEvent, ok := byRoom[r.RoomID]
		if !ok {
			byEvent = make(map[string]receiptEntry)
			byRoom[r.RoomID] = byEvent
		}
		byType, ok := byEvent[r.EventID]
		if !ok {
			byType = make(receiptEntry)
			byEvent[r.EventID] = byType
		}
		if byType[r.Type] == nil {
			byType[r.Type] = make(map[string]any)
		}
		byType[r.Type][r.UserID] = map[string]any{"ts": r.Timestamp}
	}

	if len(byRoom) == 0 {
		return nil
	}

	rooms := make(map[string]json.RawMessage, len(byRoom))
	for roomID, evts := range byRoom {
		raw, marshalErr := json.Marshal(evts)
		if marshalErr != nil {
			log.WithError(marshalErr).Warn("sliding sync: receipts extension: failed to marshal room receipts")
			continue
		}
		rooms[roomID] = raw
	}

	return &ReceiptsExtensionResponse{Rooms: rooms}
}

// processAccountData handles the account data extension.
func processAccountData(
	ctx context.Context,
	_ *AccountDataExtensionRequest,
	conn *ConnState,
	deps *ExtensionDeps,
	subscribedRoomIDs []string,
	isInitial bool,
) *AccountDataExtensionResponse {
	if deps.AccountData == nil {
		return nil
	}

	fromPos := conn.LastAccountDataPos
	if isInitial {
		fromPos = 0
	}

	dataTypes, newPos, err := deps.AccountData.GetAccountDataInRange(ctx, conn.UserID, fromPos, 0)
	if err != nil {
		log.WithError(err).Warn("sliding sync: account data extension: GetAccountDataInRange failed")
		return nil
	}

	conn.LastAccountDataPos = newPos

	if len(dataTypes) == 0 {
		return nil
	}

	// Build a set of subscribed rooms for O(1) lookup.
	subscribedSet := make(map[string]struct{}, len(subscribedRoomIDs))
	for _, id := range subscribedRoomIDs {
		subscribedSet[id] = struct{}{}
	}

	var global []json.RawMessage
	roomData := make(map[string][]json.RawMessage)

	for roomID, types := range dataTypes {
		for _, dataType := range types {
			data, queryErr := deps.AccountData.QueryAccountData(ctx, conn.UserID, roomID, dataType)
			if queryErr != nil {
				log.WithError(queryErr).Warn("sliding sync: account data extension: QueryAccountData failed")
				continue
			}
			if data == nil {
				continue
			}

			if roomID == "" {
				// Global account data.
				wrapped, wrapErr := wrapAccountDataEvent(dataType, data)
				if wrapErr != nil {
					log.WithError(wrapErr).Warn("sliding sync: account data extension: failed to wrap global event")
					continue
				}
				global = append(global, wrapped)
			} else {
				// Per-room account data: only include subscribed rooms.
				if _, ok := subscribedSet[roomID]; !ok {
					continue
				}
				wrapped, wrapErr := wrapAccountDataEvent(dataType, data)
				if wrapErr != nil {
					log.WithError(wrapErr).Warn("sliding sync: account data extension: failed to wrap room event")
					continue
				}
				roomData[roomID] = append(roomData[roomID], wrapped)
			}
		}
	}

	resp := &AccountDataExtensionResponse{}
	if len(global) > 0 {
		resp.Global = global
	}
	if len(roomData) > 0 {
		resp.Rooms = roomData
	}
	if resp.Global == nil && resp.Rooms == nil {
		return nil
	}
	return resp
}

// wrapAccountDataEvent wraps account data content in a Matrix event envelope:
// {"type": "<type>", "content": <content>}.
func wrapAccountDataEvent(dataType string, content json.RawMessage) (json.RawMessage, error) {
	ev := fmt.Sprintf(`{"type":%s,"content":%s}`,
		mustMarshalString(dataType),
		string(content),
	)
	return json.RawMessage(ev), nil
}

// mustMarshalString JSON-encodes a string. It panics only if the standard
// library json.Marshal would panic, which it never does for a plain string.
func mustMarshalString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// processPresence handles the presence extension.
func processPresence(
	ctx context.Context,
	_ *PresenceExtensionRequest,
	conn *ConnState,
	deps *ExtensionDeps,
	isInitial bool,
) *PresenceExtensionResponse {
	if deps.Presence == nil {
		return nil
	}

	fromPos := conn.LastPresencePos
	if isInitial {
		fromPos = 0
	}

	presences, err := deps.Presence.PresenceAfter(ctx, fromPos)
	if err != nil {
		log.WithError(err).Warn("sliding sync: presence extension: PresenceAfter failed")
		return nil
	}

	if len(presences) == 0 {
		return nil
	}

	events := make([]json.RawMessage, 0, len(presences))
	var maxPos int64
	for _, p := range presences {
		raw, marshalErr := marshalPresenceEvent(p)
		if marshalErr != nil {
			log.WithError(marshalErr).Warn("sliding sync: presence extension: failed to marshal presence event")
			continue
		}
		events = append(events, raw)
		if p.StreamPos > maxPos {
			maxPos = p.StreamPos
		}
	}

	if maxPos > conn.LastPresencePos {
		conn.LastPresencePos = maxPos
	}

	if len(events) == 0 {
		return nil
	}
	return &PresenceExtensionResponse{Events: events}
}

// marshalPresenceEvent converts a PresenceEvent into the Matrix event format:
// {"type": "m.presence", "sender": "<userID>", "content": {...}}.
func marshalPresenceEvent(p PresenceEvent) (json.RawMessage, error) {
	content := map[string]any{
		"presence":       p.Presence,
		"last_active_ago": p.LastActiveAgo,
	}
	if p.StatusMsg != nil {
		content["status_msg"] = *p.StatusMsg
	}
	if p.CurrentlyActive != nil {
		content["currently_active"] = *p.CurrentlyActive
	}
	ev := map[string]any{
		"type":    "m.presence",
		"sender":  p.UserID,
		"content": content,
	}
	return json.Marshal(ev)
}
