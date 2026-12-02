package tgclient

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gotd/td/tg"
)

// Kind is the kind of a dialog, in Telegram Desktop export terms.
type Kind string

// Dialog kinds. The values are the "type" strings of Telegram Desktop exports.
const (
	KindSaved             Kind = "saved_messages"
	KindReplies           Kind = "replies"
	KindVerifyCodes       Kind = "verification_codes"
	KindPersonal          Kind = "personal_chat"
	KindBot               Kind = "bot_chat"
	KindPrivateGroup      Kind = "private_group"
	KindPrivateSupergroup Kind = "private_supergroup"
	KindPublicSupergroup  Kind = "public_supergroup"
	KindPrivateChannel    Kind = "private_channel"
	KindPublicChannel     Kind = "public_channel"
)

// Well-known service user IDs.
const (
	RepliesUserID     = 1271266957
	VerifyCodesUserID = 489000
)

// Dialog is a chat of the account.
type Dialog struct {
	Peer     tg.InputPeerClass
	PeerKind string // "user", "chat" or "channel"
	ID       int64  // bare ID, as in exports
	Kind     Kind
	Name     string
	Username string
	Date     time.Time // date of the last message
	Entity   any       // *tg.User, *tg.Chat, *tg.ChatForbidden, *tg.Channel, *tg.ChannelForbidden
}

// Key returns a unique key of the dialog peer.
func (d Dialog) Key() string { return d.PeerKind + strconv.FormatInt(d.ID, 10) }

// KindOfUser returns the dialog kind of a private chat with u.
func KindOfUser(u *tg.User) Kind {
	switch {
	case u.Self:
		return KindSaved
	case u.ID == RepliesUserID:
		return KindReplies
	case u.ID == VerifyCodesUserID:
		return KindVerifyCodes
	case u.Bot || u.BotInfoVersion != 0:
		return KindBot
	}
	return KindPersonal
}

// KindOfChannel returns the dialog kind of a channel or supergroup.
func KindOfChannel(c *tg.Channel) Kind {
	if c.Monoforum {
		return KindPersonal
	}
	public := c.Username != ""
	switch {
	case c.Broadcast && public:
		return KindPublicChannel
	case c.Broadcast:
		return KindPrivateChannel
	case public:
		return KindPublicSupergroup
	}
	return KindPrivateSupergroup
}

// DialogFromEntity builds a Dialog from a user or chat object.
func DialogFromEntity(entity any) (Dialog, bool) {
	switch e := entity.(type) {
	case *tg.User:
		name := strings.TrimSpace(e.FirstName + " " + e.LastName)
		if e.Self {
			name = "Saved Messages"
		}
		return Dialog{
			Peer:     &tg.InputPeerUser{UserID: e.ID, AccessHash: e.AccessHash},
			PeerKind: "user", ID: e.ID, Kind: KindOfUser(e),
			Name: name, Username: e.Username, Entity: e,
		}, true
	case *tg.Chat:
		return Dialog{
			Peer:     &tg.InputPeerChat{ChatID: e.ID},
			PeerKind: "chat", ID: e.ID, Kind: KindPrivateGroup,
			Name: e.Title, Entity: e,
		}, true
	case *tg.ChatForbidden:
		return Dialog{
			Peer:     &tg.InputPeerChat{ChatID: e.ID},
			PeerKind: "chat", ID: e.ID, Kind: KindPrivateGroup,
			Name: e.Title, Entity: e,
		}, true
	case *tg.Channel:
		return Dialog{
			Peer:     &tg.InputPeerChannel{ChannelID: e.ID, AccessHash: e.AccessHash},
			PeerKind: "channel", ID: e.ID, Kind: KindOfChannel(e),
			Name: e.Title, Username: e.Username, Entity: e,
		}, true
	case *tg.ChannelForbidden:
		kind := KindPrivateSupergroup
		if e.Broadcast {
			kind = KindPrivateChannel
		}
		return Dialog{
			Peer:     &tg.InputPeerChannel{ChannelID: e.ID, AccessHash: e.AccessHash},
			PeerKind: "channel", ID: e.ID, Kind: kind,
			Name: e.Title, Entity: e,
		}, true
	}
	return Dialog{}, false
}

type entities struct {
	users map[int64]*tg.User
	chats map[int64]tg.ChatClass
}

func newEntities() *entities {
	return &entities{users: map[int64]*tg.User{}, chats: map[int64]tg.ChatClass{}}
}

func (e *entities) add(users []tg.UserClass, chats []tg.ChatClass) {
	for _, u := range users {
		if u, ok := u.(*tg.User); ok {
			e.users[u.ID] = u
		}
	}
	for _, c := range chats {
		e.chats[c.GetID()] = c
	}
}

func (e *entities) lookup(peer tg.PeerClass) (any, bool) {
	switch p := peer.(type) {
	case *tg.PeerUser:
		u, ok := e.users[p.UserID]
		return u, ok
	case *tg.PeerChat:
		c, ok := e.chats[p.ChatID]
		return c, ok
	case *tg.PeerChannel:
		c, ok := e.chats[p.ChannelID]
		return c, ok
	}
	return nil, false
}

// ListDialogs returns all dialogs of the account, including archived ones,
// most recent first.
func ListDialogs(ctx context.Context, api *tg.Client) ([]Dialog, error) {
	const pageSize = 100
	var (
		result     []Dialog
		seen       = map[string]bool{}
		offsetDate int
		offsetID   int
		offsetPeer tg.InputPeerClass = &tg.InputPeerEmpty{}
	)
	for {
		res, err := api.MessagesGetDialogs(ctx, &tg.MessagesGetDialogsRequest{
			OffsetDate: offsetDate,
			OffsetID:   offsetID,
			OffsetPeer: offsetPeer,
			Limit:      pageSize,
		})
		if err != nil {
			return nil, fmt.Errorf("get dialogs: %w", err)
		}
		var (
			dialogs  []tg.DialogClass
			messages []tg.MessageClass
			ents     = newEntities()
			last     bool
		)
		switch r := res.(type) {
		case *tg.MessagesDialogs:
			dialogs, messages, last = r.Dialogs, r.Messages, true
			ents.add(r.Users, r.Chats)
		case *tg.MessagesDialogsSlice:
			dialogs, messages = r.Dialogs, r.Messages
			ents.add(r.Users, r.Chats)
		default:
			return result, nil
		}
		dates := map[string]int{}
		for _, m := range messages {
			if msg, ok := m.(interface {
				GetPeerID() tg.PeerClass
				GetDate() int
			}); ok {
				dates[peerKey(msg.GetPeerID())+"/"+strconv.Itoa(m.GetID())] = msg.GetDate()
			}
		}
		added := 0
		var lastDialog *tg.Dialog
		for _, dc := range dialogs {
			dlg, ok := dc.(*tg.Dialog)
			if !ok {
				continue
			}
			lastDialog = dlg
			entity, ok := ents.lookup(dlg.Peer)
			if !ok {
				continue
			}
			d, ok := DialogFromEntity(entity)
			if !ok || seen[d.Key()] {
				continue
			}
			seen[d.Key()] = true
			if date, ok := dates[peerKey(dlg.Peer)+"/"+strconv.Itoa(dlg.TopMessage)]; ok {
				d.Date = time.Unix(int64(date), 0)
			}
			result = append(result, d)
			added++
		}
		if last || len(dialogs) < pageSize || lastDialog == nil || added == 0 {
			return result, nil
		}
		offsetID = lastDialog.TopMessage
		offsetDate = dates[peerKey(lastDialog.Peer)+"/"+strconv.Itoa(lastDialog.TopMessage)]
		entity, _ := ents.lookup(lastDialog.Peer)
		if d, ok := DialogFromEntity(entity); ok {
			offsetPeer = d.Peer
		} else {
			return result, nil
		}
	}
}

func peerKey(p tg.PeerClass) string {
	switch p := p.(type) {
	case *tg.PeerUser:
		return "user" + strconv.FormatInt(p.UserID, 10)
	case *tg.PeerChat:
		return "chat" + strconv.FormatInt(p.ChatID, 10)
	case *tg.PeerChannel:
		return "channel" + strconv.FormatInt(p.ChannelID, 10)
	}
	return ""
}

// ErrAmbiguous is returned when a selector matches several dialogs.
var ErrAmbiguous = errors.New("ambiguous chat selector")

// Resolve finds the dialog for a selector:
//
//	me, saved           Saved Messages
//	123456789           bare ID as shown by "tg-export chats" (and in exports)
//	user123, chat123,   ID with an explicit peer type
//	channel123
//	-100123, -123       Bot API style IDs (channel, basic group)
//	@username, t.me/x   public username
func Resolve(ctx context.Context, api *tg.Client, selector string, dialogs []Dialog) (Dialog, error) {
	s := strings.TrimSpace(selector)
	lower := strings.ToLower(s)
	switch lower {
	case "me", "self", "saved", "saved_messages":
		for _, d := range dialogs {
			if d.Kind == KindSaved {
				return d, nil
			}
		}
		users, err := api.UsersGetUsers(ctx, []tg.InputUserClass{&tg.InputUserSelf{}})
		if err != nil || len(users) == 0 {
			return Dialog{}, fmt.Errorf("resolve saved messages: %w", err)
		}
		if d, ok := DialogFromEntity(users[0]); ok {
			return d, nil
		}
		return Dialog{}, errors.New("resolve saved messages: unexpected user type")
	}

	if strings.HasPrefix(lower, "@") || strings.Contains(lower, "t.me/") || strings.Contains(lower, "telegram.me/") {
		return resolveUsername(ctx, api, usernameOf(s))
	}

	kind, idText := "", s
	for _, prefix := range []string{"user", "chat", "channel"} {
		if strings.HasPrefix(lower, prefix) {
			kind, idText = prefix, s[len(prefix):]
			break
		}
	}
	if strings.HasPrefix(idText, "-100") && kind == "" {
		kind, idText = "channel", idText[4:]
	} else if strings.HasPrefix(idText, "-") && kind == "" {
		kind, idText = "chat", idText[1:]
	}
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil {
		// Not an ID: treat as a username without "@".
		return resolveUsername(ctx, api, s)
	}
	var found []Dialog
	for _, d := range dialogs {
		if d.ID == id && (kind == "" || d.PeerKind == kind) {
			found = append(found, d)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return Dialog{}, fmt.Errorf("no chat with ID %s among your dialogs", s)
	}
	return Dialog{}, fmt.Errorf("%w %q: matches several chats, prefix the ID with user, chat or channel", ErrAmbiguous, s)
}

func usernameOf(s string) string {
	s = strings.TrimPrefix(s, "@")
	if i := strings.Index(strings.ToLower(s), "t.me/"); i >= 0 {
		s = s[i+len("t.me/"):]
	} else if i := strings.Index(strings.ToLower(s), "telegram.me/"); i >= 0 {
		s = s[i+len("telegram.me/"):]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	return s
}

func resolveUsername(ctx context.Context, api *tg.Client, username string) (Dialog, error) {
	res, err := api.ContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{Username: username})
	if err != nil {
		return Dialog{}, fmt.Errorf("resolve @%s: %w", username, err)
	}
	ents := newEntities()
	ents.add(res.Users, res.Chats)
	entity, ok := ents.lookup(res.Peer)
	if !ok {
		return Dialog{}, fmt.Errorf("resolve @%s: peer not returned", username)
	}
	d, ok := DialogFromEntity(entity)
	if !ok {
		return Dialog{}, fmt.Errorf("resolve @%s: unsupported peer", username)
	}
	return d, nil
}
