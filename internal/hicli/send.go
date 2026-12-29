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

	"github.com/rs/zerolog"
	"github.com/tidwall/gjson"
	"go.mau.fi/util/jsontime"
	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/jimenezgarciaca/Charla_Desktop/internal/hicli/database"
)

// SendMessage envía un mensaje ya construido. A diferencia del original, no
// recibe texto libre ni interpreta órdenes que empiecen por "/": en hicli, una de
// ellas ("/unencrypted") enviaba sin cifrar en una sala cifrada. El mensaje queda
// guardado como pendiente y lo envía SendPending. antes recibe su identificador justo
// antes de guardarlo.
func (h *HiClient) SendMessage(
	ctx context.Context,
	roomID id.RoomID,
	content event.MessageEventContent,
	antes func(txnID string),
) (*database.Event, error) {
	if content.Mentions == nil {
		content.Mentions = &event.Mentions{}
	}
	return h.send(ctx, roomID, event.EventMessage, &event.Content{Parsed: &content}, antes)
}

// SendEvent guarda como pendiente un evento que no es un mensaje: una reacción o su
// retirada. Van sin cifrar también en una sala cifrada, como en los demás clientes.
func (h *HiClient) SendEvent(ctx context.Context, roomID id.RoomID, evtType event.Type, content any, antes func(txnID string)) (*database.Event, error) {
	if !plaintextType(evtType.Type) {
		return nil, fmt.Errorf("unsupported event type %s", evtType.Type)
	}
	return h.send(ctx, roomID, evtType, &event.Content{Parsed: content}, antes)
}

// plaintextType indica los tipos que nunca se cifran.
func plaintextType(t string) bool {
	return t == event.EventReaction.Type || t == event.EventRedaction.Type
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

// SendErrorPending marca los mensajes que esperan a que se envíen. Cualquier otro texto
// es el motivo por el que no se han podido enviar.
const SendErrorPending = "pending"

// ErrRoomNowEncrypted indica que el mensaje pendiente es anterior al cifrado de la sala.
var ErrRoomNowEncrypted = errors.New("room was encrypted after the message was written")

// SendPending hace un intento de enviar un mensaje guardado. Si falla sigue pendiente:
// quien llama decide si se repite.
func (h *HiClient) SendPending(ctx context.Context, dbEvt *database.Event) error {
	room, err := h.DB.Room.Get(ctx, dbEvt.RoomID)
	if err != nil {
		return fmt.Errorf("failed to get room metadata: %w", err)
	} else if room == nil {
		return fmt.Errorf("unknown room")
	}
	if room.EncryptionEvent != nil && dbEvt.Decrypted == nil && !plaintextType(dbEvt.Type) {
		// Se escribió antes de que la sala se cifrara: enviarlo lo mandaría en claro.
		return ErrRoomNowEncrypted
	}
	return h.actuallySend(ctx, room, dbEvt)
}

// send guarda el mensaje como pendiente. No hay forma de pedir que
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
		SendError:       SendErrorPending,
		Reactions:       map[string]int{},
	}
	if room.EncryptionEvent != nil && !plaintextType(evtType.Type) {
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
	if antes != nil {
		antes(txnID)
	}
	_, err = h.DB.Event.Insert(ctx, dbEvt)
	if err != nil {
		return nil, fmt.Errorf("failed to insert event into database: %w", err)
	}
	h.cacheMedia(ctx, mautrixEvt, dbEvt.RowID)
	for _, uri := range inlineImages {
		h.addMediaCache(ctx, dbEvt.RowID, uri.CUString(), nil, nil, "")
	}
	return dbEvt, nil
}

func (h *HiClient) actuallySend(ctx context.Context, room *database.Room, dbEvt *database.Event) error {
	if dbEvt.Decrypted != nil && len(dbEvt.Content) <= 2 {
		// El tipo que se cifra es el del mensaje original. El de fuera ya es
		// m.room.encrypted, y con él los demás clientes no muestran el mensaje.
		encryptedContent, err := h.Encrypt(ctx, room, event.Type{Type: dbEvt.DecryptedType, Class: event.MessageEventType}, dbEvt.Decrypted)
		if err != nil {
			return fmt.Errorf("failed to encrypt: %w", err)
		}
		dbEvt.MegolmSessionID = encryptedContent.SessionID
		dbEvt.Content, err = json.Marshal(encryptedContent)
		if err != nil {
			return fmt.Errorf("failed to marshal encrypted content: %w", err)
		}
		err = h.DB.Event.UpdateEncryptedContent(ctx, dbEvt)
		if err != nil {
			return fmt.Errorf("failed to save event after encryption: %w", err)
		}
	}
	var resp *mautrix.RespSendEvent
	var err error
	if dbEvt.Type == event.EventRedaction.Type {
		// Los borrados tienen su propia dirección en el servidor.
		resp, err = h.Client.RedactEvent(ctx, room.ID, id.EventID(gjson.GetBytes(dbEvt.Content, "redacts").Str), mautrix.ReqRedact{TxnID: dbEvt.TransactionID})
	} else {
		resp, err = h.Client.SendMessageEvent(ctx, room.ID, event.Type{Type: dbEvt.Type, Class: event.MessageEventType}, dbEvt.Content, mautrix.ReqSendEvent{
			TransactionID: dbEvt.TransactionID,
			DontEncrypt:   true,
		})
	}
	if err != nil {
		return fmt.Errorf("failed to send event: %w", err)
	}
	dbEvt.ID = resp.EventID
	// El servidor ya lo tiene: se anota aunque entre tanto se haya cancelado.
	err = h.DB.Event.UpdateID(context.WithoutCancel(ctx), dbEvt.RowID, dbEvt.ID)
	if err != nil {
		return fmt.Errorf("failed to update event ID in database: %w", err)
	}
	return nil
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

// LoadMembers pide la lista completa de miembros si no se tiene. Devuelve true si ha
// habido que pedirla.
func (h *HiClient) LoadMembers(ctx context.Context, roomID id.RoomID) (bool, error) {
	h.encryptLock.Lock() // al repartir la clave de sala se pide lo mismo
	defer h.encryptLock.Unlock()
	room, err := h.DB.Room.Get(ctx, roomID)
	if err != nil || room == nil || room.HasMemberList {
		return false, err
	}
	return true, h.loadMembers(ctx, room)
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
