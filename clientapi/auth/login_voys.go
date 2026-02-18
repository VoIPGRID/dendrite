// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-Element-Commercial
// Please see LICENSE files in the repository root for full details.

package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/element-hq/dendrite/clientapi/auth/authtypes"
	"github.com/element-hq/dendrite/clientapi/httputil"
	"github.com/element-hq/dendrite/setup/config"
	uapi "github.com/element-hq/dendrite/userapi/api"
	"github.com/matrix-org/gomatrixserverlib"
	"github.com/matrix-org/gomatrixserverlib/spec"
	"github.com/matrix-org/util"
)

// VoysUserAPI is the subset of the user API needed for nl.voys.single_user login.
type VoysUserAPI interface {
	PerformAccountCreation(ctx context.Context, req *uapi.PerformAccountCreationRequest, res *uapi.PerformAccountCreationResponse) error
}

// LoginTypeVoysSingleUser implements the nl.voys.single_user login type.
// It validates a token against an external SSO endpoint and auto-provisions
// the user account if it does not already exist.
type LoginTypeVoysSingleUser struct {
	Config  *config.ClientAPI
	UserAPI VoysUserAPI
}

// Name implements Type.
func (t *LoginTypeVoysSingleUser) Name() string {
	return authtypes.LoginTypeVoysSingleUser
}

// voysSingleUserRequest holds the request parameters for nl.voys.single_user login.
type voysSingleUserRequest struct {
	Login
	Token string `json:"token"`
}

// voysSSOResponse is the expected response from the VoIPGrid SSO endpoint.
type voysSSOResponse struct {
	UserID string `json:"user_id"`
}

// LoginFromJSON implements Type.
func (t *LoginTypeVoysSingleUser) LoginFromJSON(ctx context.Context, reqBytes []byte) (*Login, LoginCleanupFunc, *util.JSONResponse) {
	var r voysSingleUserRequest
	if err := httputil.UnmarshalJSON(reqBytes, &r); err != nil {
		return nil, nil, err
	}

	if r.Token == "" {
		return nil, nil, &util.JSONResponse{
			Code: http.StatusBadRequest,
			JSON: spec.MissingParam("Missing 'token' field"),
		}
	}

	// Validate the token against the SSO endpoint.
	ssoReqBody, err := json.Marshal(map[string]string{"token": r.Token})
	if err != nil {
		return nil, nil, &util.JSONResponse{
			Code: http.StatusInternalServerError,
			JSON: spec.InternalServerError{},
		}
	}

	ssoReq, err := http.NewRequestWithContext(ctx, http.MethodPost, t.Config.VoysSSOURL, bytes.NewReader(ssoReqBody))
	if err != nil {
		return nil, nil, &util.JSONResponse{
			Code: http.StatusInternalServerError,
			JSON: spec.InternalServerError{},
		}
	}
	ssoReq.Header.Set("Content-Type", "application/json")

	ssoResp, err := http.DefaultClient.Do(ssoReq)
	if err != nil {
		util.GetLogger(ctx).WithError(err).Error("Failed to contact Voys SSO endpoint")
		return nil, nil, &util.JSONResponse{
			Code: http.StatusServiceUnavailable,
			JSON: spec.Unknown("SSO service unavailable"),
		}
	}
	defer ssoResp.Body.Close() // nolint:errcheck

	ssoBody, err := io.ReadAll(ssoResp.Body)
	if err != nil {
		return nil, nil, &util.JSONResponse{
			Code: http.StatusInternalServerError,
			JSON: spec.InternalServerError{},
		}
	}

	if ssoResp.StatusCode != http.StatusOK {
		util.GetLogger(ctx).WithField("status", ssoResp.StatusCode).Warn("Voys SSO rejected token")
		return nil, nil, &util.JSONResponse{
			Code: http.StatusForbidden,
			JSON: spec.Forbidden("SSO token validation failed"),
		}
	}

	var ssoResult voysSSOResponse
	if err := json.Unmarshal(ssoBody, &ssoResult); err != nil || ssoResult.UserID == "" {
		return nil, nil, &util.JSONResponse{
			Code: http.StatusForbidden,
			JSON: spec.Forbidden("Invalid SSO response"),
		}
	}

	// Extract localpart and server name from the user_id returned by SSO.
	localpart, serverName, err := gomatrixserverlib.SplitID('@', ssoResult.UserID)
	if err != nil {
		return nil, nil, &util.JSONResponse{
			Code: http.StatusForbidden,
			JSON: spec.Forbidden(fmt.Sprintf("Invalid user_id from SSO: %s", ssoResult.UserID)),
		}
	}

	// Auto-provision user if not exists (Synapse module does this on first login).
	var acctRes uapi.PerformAccountCreationResponse
	err = t.UserAPI.PerformAccountCreation(ctx, &uapi.PerformAccountCreationRequest{
		AccountType: uapi.AccountTypeUser,
		Localpart:   localpart,
		ServerName:  spec.ServerName(serverName),
		OnConflict:  uapi.ConflictUpdate,
	}, &acctRes)
	if err != nil {
		util.GetLogger(ctx).WithError(err).Error("Failed to auto-provision user account")
		return nil, nil, &util.JSONResponse{
			Code: http.StatusInternalServerError,
			JSON: spec.InternalServerError{},
		}
	}

	r.Login.Identifier.Type = "m.id.user"
	r.Login.Identifier.User = ssoResult.UserID

	cleanup := func(ctx context.Context, authRes *util.JSONResponse) {}
	return &r.Login, cleanup, nil
}
