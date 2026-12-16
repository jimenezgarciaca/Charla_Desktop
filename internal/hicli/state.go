// Copyright (c) 2024 Tulir Asokan
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package hicli

import (
	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli/jsoncmd"
)

func (h *HiClient) State() *jsoncmd.ClientState {
	state := &jsoncmd.ClientState{
		Initialized: h.Initialized.IsSet(),
	}
	if acc := h.Account; acc != nil {
		state.IsLoggedIn = true
		state.UserID = acc.UserID
		state.DeviceID = acc.DeviceID
		state.HomeserverURL = acc.HomeserverURL
		state.IsVerified = h.VerificationState.IsVerified
		state.VerificationState = h.VerificationState
		state.Displayname = acc.DisplayName
		state.AvatarURL = acc.AvatarURL.CUString()
	}
	return state
}

func (h *HiClient) dispatchCurrentState() {
	h.EventHandler(h.State())
}
