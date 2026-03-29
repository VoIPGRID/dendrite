// Copyright 2024 New Vector Ltd.
//
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

package slidingsync

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/matrix-org/util"
	log "github.com/sirupsen/logrus"

	"github.com/element-hq/dendrite/setup/config"
	userapi "github.com/element-hq/dendrite/userapi/api"
)

// maxRequestBodyBytes is the maximum number of bytes accepted from a sliding
// sync request body (10 MiB).
const maxRequestBodyBytes = 10 * 1024 * 1024

// Handler handles incoming MSC4186 Simplified Sliding Sync requests.
type Handler struct {
	ConnMgr *ConnManager
	Cfg     *config.SlidingSync
}

// NewHandler creates a new sliding sync handler.
func NewHandler(connMgr *ConnManager, cfg *config.SlidingSync) *Handler {
	return &Handler{
		ConnMgr: connMgr,
		Cfg:     cfg,
	}
}

// OnSlidingSync handles POST /_matrix/client/unstable/org.matrix.simplified_msc3575/sync
func (h *Handler) OnSlidingSync(req *http.Request, device *userapi.Device) util.JSONResponse {
	if !h.Cfg.Enabled {
		return util.JSONResponse{
			Code: http.StatusNotFound,
			JSON: map[string]any{
				"errcode": "M_NOT_FOUND",
				"error":   "Sliding sync is not enabled on this server",
			},
		}
	}

	ctx := req.Context()
	logger := log.WithFields(log.Fields{
		"user_id":   device.UserID,
		"device_id": device.ID,
	})

	// Parse the request body. An empty body is treated as an empty Request.
	var ssReq Request
	if req.Body != nil {
		defer req.Body.Close() // nolint:errcheck
		body, err := io.ReadAll(io.LimitReader(req.Body, maxRequestBodyBytes))
		if err != nil {
			logger.WithError(err).Error("sliding sync: failed to read request body")
			return util.JSONResponse{
				Code: http.StatusBadRequest,
				JSON: map[string]any{
					"errcode": "M_BAD_JSON",
					"error":   "Failed to read request body: " + err.Error(),
				},
			}
		}
		if len(body) > 0 {
			if err = json.Unmarshal(body, &ssReq); err != nil {
				logger.WithError(err).Debug("sliding sync: failed to decode request body")
				return util.JSONResponse{
					Code: http.StatusBadRequest,
					JSON: map[string]any{
						"errcode": "M_BAD_JSON",
						"error":   "Request body could not be decoded as JSON: " + err.Error(),
					},
				}
			}
		}
	}

	// Get or create a connection for this user/device/conn_id tuple.
	conn, isInitial, err := h.ConnMgr.GetOrCreateConnection(ctx, device.UserID, device.ID, ssReq.ConnID, ssReq.Pos)
	if err != nil {
		if errors.Is(err, ErrUnknownPos) {
			return util.JSONResponse{
				Code: http.StatusBadRequest,
				JSON: map[string]any{
					"errcode": "M_UNKNOWN_POS",
					"error":   "Connection position unknown; please restart with initial sync",
				},
			}
		}
		logger.WithError(err).Error("sliding sync: failed to get or create connection")
		return util.JSONResponse{
			Code: http.StatusInternalServerError,
			JSON: map[string]any{
				"errcode": "M_UNKNOWN",
				"error":   "Internal server error",
			},
		}
	}

	// Update connection state with the new request (merges list and room subscriptions).
	conn.ProcessRequest(&ssReq)

	// Compute the new position token.
	nextPos := conn.NextPos()

	// Build the response. For the MVP handler we produce the correct structure
	// with accurate count/ops for each list but without live room data —
	// room data integration is handled in a subsequent phase.
	responseLists := make(map[string]ResponseList, len(conn.Lists))
	for listKey, list := range conn.Lists {
		// For the MVP we supply an empty room-ID slice as the current room
		// list. GenerateListOps will return a SYNC op with an empty RoomIDs
		// slice for the initial request and no ops for incremental requests,
		// which is a valid MSC4186 response.
		var prevRoomIDs []string
		currRoomIDs := []string{}

		ops, count := GenerateListOps(prevRoomIDs, currRoomIDs, list.Ranges, isInitial)
		responseLists[listKey] = ResponseList{
			Count: count,
			Ops:   ops,
		}
	}

	// Persist the updated connection state to the database.
	if persistErr := h.ConnMgr.PersistConnection(ctx, conn); persistErr != nil {
		// Log but do not fail the request; the client gets a valid response
		// and can continue. The worst case is that a server restart forces a
		// fresh initial sync.
		logger.WithError(persistErr).Warn("sliding sync: failed to persist connection state")
	}

	resp := Response{
		Pos:   strconv.FormatInt(nextPos, 10),
		Lists: responseLists,
	}
	if ssReq.TxnID != "" {
		resp.TxnID = ssReq.TxnID
	}

	logger.WithFields(log.Fields{
		"conn_id":    ssReq.ConnID,
		"next_pos":   nextPos,
		"is_initial": isInitial,
		"list_count": len(responseLists),
	}).Debug("sliding sync: request processed")

	return util.JSONResponse{
		Code: http.StatusOK,
		JSON: resp,
	}
}
