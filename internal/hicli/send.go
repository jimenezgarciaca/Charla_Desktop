// Copyright (c) 2024 Tulir Asokan
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package hicli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/util/jsontime"
	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli/database"
	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli/jsoncmd"
)

// SendMessage envía un mensaje ya construido. A diferencia del original, no
// recibe texto libre ni interpreta órdenes que empiecen por "/": en hicli, una de
// ellas ("/unencrypted") enviaba sin cifrar en una sala cifrada. antes recibe el
// identificador del envío justo antes de que empiece.
func (h *HiClient) SendMessage(
	ctx context.Context,
	roomID id.RoomID,
	content event.MessageEventContent,
	relatesTo *event.RelatesTo,
	antes func(txnID string),
) (*database.Event, error) {
	if content.Mentions == nil {
		content.Mentions = &event.Mentions{}
	}
	if relatesTo != nil {
		if relatesTo.Type == event.RelReplace {
			newContent := content
			content = event.MessageEventContent{
				// Texto para clientes que no entienden las ediciones (lo pide la especificación).
				Body:       "* " + newContent.Body,
				MsgType:    newContent.MsgType,
				URL:        newContent.URL,
				NewContent: &newContent,
				RelatesTo:  relatesTo,
			}
			if newContent.File != nil {
				content.URL = newContent.File.URL
			}
		} else {
			content.RelatesTo = relatesTo
		}
	}
	return h.send(ctx, roomID, event.EventMessage, &event.Content{Parsed: &content}, antes)
}

func (h *HiClient) MarkRead(ctx context.Context, roomID id.RoomID, eventID id.EventID, receiptType event.ReceiptType, threadID string) error {
	room, err := h.DB.Room.Get(ctx, roomID)
	if err != nil {
		return fmt.Errorf("failed to get room metadata: %w", err)
	} else if room == nil {
		return fmt.Errorf("unknown room")
	}
	if threadID != "" {
		return h.Client.SendReceipt(ctx, roomID, eventID, receiptType, map[string]string{
			"thread_id": threadID,
		})
	}
	content := &mautrix.ReqSetReadMarkers{
		FullyRead: eventID,
	}
	if receiptType == event.ReceiptTypeRead {
		content.Read = eventID
	} else if receiptType == event.ReceiptTypeReadPrivate {
		content.ReadPrivate = eventID
	} else {
		return fmt.Errorf("invalid receipt type: %v", receiptType)
	}
	err = h.Client.SetReadMarkers(ctx, roomID, content)
	if err != nil {
		return fmt.Errorf("failed to mark event as read: %w", err)
	}
	if ptr.Val(room.MarkedUnread) {
		err = h.Client.SetRoomAccountData(ctx, roomID, event.AccountDataMarkedUnread.Type, &event.MarkedUnreadEventContent{Unread: false})
		if err != nil {
			return fmt.Errorf("failed to mark room as read: %w", err)
		}
	}
	return nil
}

func (h *HiClient) SetTyping(ctx context.Context, roomID id.RoomID, timeout time.Duration) error {
	_, err := h.Client.UserTyping(ctx, roomID, timeout > 0, timeout)
	return err
}

func (h *HiClient) SetState(
	ctx context.Context,
	roomID id.RoomID,
	evtType event.Type,
	stateKey string,
	content any,
	extra ...mautrix.ReqSendEvent,
) (id.EventID, error) {
	room, err := h.DB.Room.Get(ctx, roomID)
	if err != nil {
		return "", fmt.Errorf("failed to get room metadata: %w", err)
	} else if room == nil {
		return "", fmt.Errorf("unknown room")
	}
	resp, err := h.Client.SendStateEvent(ctx, room.ID, evtType, stateKey, content, extra...)
	if err != nil {
		return "", err
	}
	if resp.UnstableDelayID != "" {
		// Mildly hacky, but it's fine'
		return id.EventID(resp.UnstableDelayID), nil
	}
	return resp.EventID, nil
}

// ErrRoomNowEncrypted indica que el mensaje pendiente es anterior al cifrado de la sala.
var ErrRoomNowEncrypted = errors.New("room was encrypted after the message was written")

func (h *HiClient) Resend(ctx context.Context, txnID string) (*database.Event, error) {
	dbEvt, err := h.DB.Event.GetByTransactionID(ctx, txnID)
	if err != nil {
		return nil, fmt.Errorf("failed to get event by transaction ID: %w", err)
	} else if dbEvt == nil {
		return nil, fmt.Errorf("unknown transaction ID")
	} else if dbEvt.ID != "" && !strings.HasPrefix(dbEvt.ID.String(), "~") {
		return nil, fmt.Errorf("event was already sent successfully")
	}
	room, err := h.DB.Room.Get(ctx, dbEvt.RoomID)
	if err != nil {
		return nil, fmt.Errorf("failed to get room metadata: %w", err)
	} else if room == nil {
		return nil, fmt.Errorf("unknown room")
	}
	if room.EncryptionEvent != nil && dbEvt.Decrypted == nil && dbEvt.Type != event.EventReaction.Type {
		// Se escribió antes de que la sala se cifrara: reenviarlo lo mandaría en claro.
		return nil, ErrRoomNowEncrypted
	}
	dbEvt.SendError = ""
	go h.actuallySend(context.WithoutCancel(ctx), room, dbEvt)
	return dbEvt, nil
}

// send guarda el mensaje y lo envía en segundo plano. No hay forma de pedir que
// vaya sin cifrar: si la sala está cifrada, se cifra o falla.
func (h *HiClient) send(
	ctx context.Context,
	roomID id.RoomID,
	evtType event.Type,
	content any,
	antes func(txnID string),
) (*database.Event, error) {
	room, err := h.DB.Room.Get(ctx, roomID)
	if err != nil {
		return nil, fmt.Errorf("failed to get room metadata: %w", err)
	} else if room == nil {
		return nil, fmt.Errorf("unknown room")
	}
	txnID := "hicli-" + h.Client.TxnID()
	dbEvt := &database.Event{
		RoomID:          room.ID,
		ID:              id.EventID(fmt.Sprintf("~%s", txnID)),
		Sender:          h.Account.UserID,
		Timestamp:       jsontime.UnixMilliNow(),
		Unsigned:        []byte("{}"),
		TransactionID:   txnID,
		DecryptionError: "",
		SendError:       "not sent",
		Reactions:       map[string]int{},
	}
	if room.EncryptionEvent != nil && evtType != event.EventReaction {
		dbEvt.Type = event.EventEncrypted.Type
		dbEvt.DecryptedType = evtType.Type
		dbEvt.Decrypted, err = json.Marshal(content)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal event content: %w", err)
		}
		dbEvt.Content = json.RawMessage("{}")
		dbEvt.RelatesTo, dbEvt.RelationType = database.GetRelatesToFromBytes(dbEvt.Decrypted)
	} else {
		dbEvt.Type = evtType.Type
		dbEvt.Content, err = json.Marshal(content)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal event content: %w", err)
		}
		dbEvt.RelatesTo, dbEvt.RelationType = database.GetRelatesToFromBytes(dbEvt.Content)
	}
	var inlineImages []id.ContentURI
	mautrixEvt := dbEvt.AsRawMautrix()
	dbEvt.LocalContent, inlineImages = h.calculateLocalContent(ctx, dbEvt, mautrixEvt)
	_, err = h.DB.Event.Insert(ctx, dbEvt)
	if err != nil {
		return nil, fmt.Errorf("failed to insert event into database: %w", err)
	}
	h.cacheMedia(ctx, mautrixEvt, dbEvt.RowID)
	for _, uri := range inlineImages {
		h.addMediaCache(ctx, dbEvt.RowID, uri.CUString(), nil, nil, "")
	}
	ctx = context.WithoutCancel(ctx)
	go func() {
		err := h.SetTyping(ctx, room.ID, 0)
		if err != nil {
			zerolog.Ctx(ctx).Err(err).Msg("Failed to stop typing while sending message")
		}
	}()
	if antes != nil {
		antes(txnID)
	}
	go h.actuallySend(ctx, room, dbEvt)
	return dbEvt, nil
}

func (h *HiClient) getSendLock(roomID id.RoomID) *sync.Mutex {
	h.sendLockLock.Lock()
	defer h.sendLockLock.Unlock()
	l, ok := h.sendLock[roomID]
	if !ok {
		l = &sync.Mutex{}
		h.sendLock[roomID] = l
	}
	return l
}

func (h *HiClient) actuallySend(
	ctx context.Context,
	room *database.Room,
	dbEvt *database.Event,
) {
	l := h.getSendLock(room.ID)
	l.Lock()
	defer l.Unlock()
	var err error
	defer func() {
		if dbEvt.SendError != "" {
			err2 := h.DB.Event.UpdateSendError(ctx, dbEvt.RowID, dbEvt.SendError)
			if err2 != nil {
				zerolog.Ctx(ctx).Err(err2).AnErr("send_error", err).
					Msg("Failed to update send error in database after sending failed")
			}
		}
		h.EventHandler(&jsoncmd.SendComplete{
			Event: dbEvt,
			Error: err,
		})
	}()
	var sendContent json.RawMessage
	if dbEvt.Decrypted != nil && len(dbEvt.Content) <= 2 {
		var encryptedContent *event.EncryptedEventContent
		// El tipo que se cifra es el del mensaje original. El de fuera ya es
		// m.room.encrypted, y con él los demás clientes no muestran el mensaje.
		encryptedContent, err = h.Encrypt(ctx, room, event.Type{Type: dbEvt.DecryptedType, Class: event.MessageEventType}, dbEvt.Decrypted)
		if err != nil {
			dbEvt.SendError = fmt.Sprintf("failed to encrypt: %v", err)
			zerolog.Ctx(ctx).Err(err).Msg("Failed to encrypt event")
			return
		}
		dbEvt.MegolmSessionID = encryptedContent.SessionID
		dbEvt.Content, err = json.Marshal(encryptedContent)
		if err != nil {
			dbEvt.SendError = fmt.Sprintf("failed to marshal encrypted content: %v", err)
			zerolog.Ctx(ctx).Err(err).Msg("Failed to marshal encrypted content")
			return
		}
		sendContent = dbEvt.Content
		err = h.DB.Event.UpdateEncryptedContent(ctx, dbEvt)
		if err != nil {
			dbEvt.SendError = fmt.Sprintf("failed to save event after encryption: %v", err)
			zerolog.Ctx(ctx).Err(err).Msg("Failed to save event after encryption")
			return
		}
	} else {
		sendContent = dbEvt.Content
	}
	var resp *mautrix.RespSendEvent
	req := mautrix.ReqSendEvent{
		TransactionID: dbEvt.TransactionID,
		DontEncrypt:   true,
	}
	evtType := event.Type{Type: dbEvt.Type, Class: event.MessageEventType}
	resp, err = h.Client.SendMessageEvent(ctx, room.ID, evtType, sendContent, req)
	if err != nil {
		dbEvt.SendError = err.Error()
		err = fmt.Errorf("failed to send event: %w", err)
		return
	}
	dbEvt.ID = resp.EventID
	err = h.DB.Event.UpdateID(ctx, dbEvt.RowID, dbEvt.ID)
	if err != nil {
		err = fmt.Errorf("failed to update event ID in database: %w", err)
	}
}

func (h *HiClient) Encrypt(ctx context.Context, room *database.Room, evtType event.Type, content any) (encrypted *event.EncryptedEventContent, err error) {
	h.encryptLock.Lock()
	defer h.encryptLock.Unlock()
	encrypted, err = h.Crypto.EncryptMegolmEvent(ctx, room.ID, evtType, content)
	if errors.Is(err, crypto.ErrSessionExpired) || errors.Is(err, crypto.ErrNoGroupSession) || errors.Is(err, crypto.ErrSessionNotShared) {
		if err = h.shareGroupSession(ctx, room); err != nil {
			err = fmt.Errorf("failed to share group session: %w", err)
		} else if encrypted, err = h.Crypto.EncryptMegolmEvent(ctx, room.ID, evtType, content); err != nil {
			err = fmt.Errorf("failed to encrypt event after re-sharing group session: %w", err)
		}
	}
	return
}

func (h *HiClient) EnsureGroupSessionShared(ctx context.Context, roomID id.RoomID) error {
	h.encryptLock.Lock()
	defer h.encryptLock.Unlock()
	if session, err := h.CryptoStore.GetOutboundGroupSession(ctx, roomID); err != nil {
		return fmt.Errorf("failed to get previous outbound group session: %w", err)
	} else if session != nil && session.Shared && !session.Expired() {
		return nil
	} else if roomMeta, err := h.DB.Room.Get(ctx, roomID); err != nil {
		return fmt.Errorf("failed to get room metadata: %w", err)
	} else if roomMeta == nil {
		return fmt.Errorf("unknown room")
	} else {
		return h.shareGroupSession(ctx, roomMeta)
	}
}

func (h *HiClient) SendToDevice(ctx context.Context, evtType event.Type, content *mautrix.ReqSendToDevice, encrypt bool) (*mautrix.RespSendToDevice, error) {
	if encrypt {
		var err error
		content, err = h.Crypto.EncryptToDevices(ctx, evtType, content)
		if err != nil {
			return nil, fmt.Errorf("failed to encrypt: %w", err)
		}
		evtType = event.ToDeviceEncrypted
	}
	return h.Client.SendToDevice(ctx, evtType, content)
}

func (h *HiClient) loadMembers(ctx context.Context, room *database.Room) error {
	if room.HasMemberList {
		return nil
	}
	resp, err := h.Client.Members(ctx, room.ID)
	if err != nil {
		return fmt.Errorf("failed to get room member list: %w", err)
	}
	err = h.DB.DoTxn(ctx, nil, func(ctx context.Context) error {
		entries := make([]*database.CurrentStateEntry, len(resp.Chunk))
		for i, evt := range resp.Chunk {
			dbEvt, err := h.processEvent(ctx, evt, nil, nil, true)
			if err != nil {
				return err
			}
			entries[i] = &database.CurrentStateEntry{
				EventType:  evt.Type,
				StateKey:   *evt.StateKey,
				EventRowID: dbEvt.RowID,
				Membership: event.Membership(evt.Content.Raw["membership"].(string)),
			}
		}
		err := h.DB.CurrentState.AddMany(ctx, room.ID, false, entries)
		if err != nil {
			return err
		}
		return h.DB.Room.Update(ctx, &database.Room{
			ID:            room.ID,
			HasMemberList: true,
		})
	})
	if err != nil {
		return fmt.Errorf("failed to process room member list: %w", err)
	}
	return nil
}

func (h *HiClient) shareGroupSession(ctx context.Context, room *database.Room) error {
	err := h.loadMembers(ctx, room)
	if err != nil {
		return err
	}
	shareToInvited := h.shouldShareKeysToInvitedUsers(ctx, room.ID)
	var users []id.UserID
	if shareToInvited {
		users, err = h.ClientStore.GetRoomJoinedOrInvitedMembers(ctx, room.ID)
	} else {
		users, err = h.ClientStore.GetRoomJoinedMembers(ctx, room.ID)
	}
	if err != nil {
		return fmt.Errorf("failed to get room member list: %w", err)
	} else if err = h.Crypto.ShareGroupSession(ctx, room.ID, users); err != nil {
		return fmt.Errorf("failed to share group session: %w", err)
	}
	return nil
}

func (h *HiClient) shouldShareKeysToInvitedUsers(ctx context.Context, roomID id.RoomID) bool {
	historyVisibility, err := h.DB.CurrentState.Get(ctx, roomID, event.StateHistoryVisibility, "")
	if err != nil {
		zerolog.Ctx(ctx).Err(err).Msg("Failed to get history visibility event")
		return false
	} else if historyVisibility == nil {
		zerolog.Ctx(ctx).Warn().Msg("History visibility event not found")
		return false
	}
	mautrixEvt := historyVisibility.AsRawMautrix()
	err = mautrixEvt.Content.ParseRaw(mautrixEvt.Type)
	if err != nil && !errors.Is(err, event.ErrContentAlreadyParsed) {
		zerolog.Ctx(ctx).Err(err).Msg("Failed to parse history visibility event")
		return false
	}
	hv, ok := mautrixEvt.Content.Parsed.(*event.HistoryVisibilityEventContent)
	if !ok {
		zerolog.Ctx(ctx).Warn().Msg("Unexpected parsed content type for history visibility event")
		return false
	}
	return hv.HistoryVisibility == event.HistoryVisibilityInvited ||
		hv.HistoryVisibility == event.HistoryVisibilityShared ||
		hv.HistoryVisibility == event.HistoryVisibilityWorldReadable
}
