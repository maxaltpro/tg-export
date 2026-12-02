package export

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/takeout"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"maxalt.pro/tg-export/internal/tgclient"
)

// MaxFileSize is the largest file size Telegram allows to export (4000 MB).
const MaxFileSize int64 = 4000 * 1024 * 1024

// Options control what is exported.
type Options struct {
	Media     MediaType // media types to download
	SizeLimit int64     // files larger than this are skipped
	From      int       // export messages sent at or after (Unix time), 0 = no limit
	Till      int       // export messages sent before (Unix time), 0 = no limit
	Takeout   bool      // use a takeout session (recommended)
	Threads   int       // parallel connections per large file
}

// Reporter receives progress events. Implementations must be safe to call
// from the exporting goroutine only.
type Reporter interface {
	ChatStarted(info *DialogInfo, dir string, total int, resumed bool)
	Messages(done, total int)
	File(path string, done, total int64)
	Warn(format string, args ...any)
	Debug(format string, args ...any)
	TakeoutConfirmation(wait time.Duration)
}

// Session is an export session for one or more chats. With takeout
// enabled it wraps a Telegram takeout session: Telegram's mechanism for
// bulk data export, with relaxed rate limits, which may require the user to
// confirm the export from another device.
type Session struct {
	client *telegram.Client
	raw    tg.Invoker
	main   tg.Invoker // raw, or takeout-wrapped
	opts   Options
	rep    Reporter

	self      *tg.User
	takeout   *takeout.Client
	ranges    []tg.MessageRange
	domain    string
	countries []tg.HelpCountry
}

// Begin starts an export session for chats of the given kinds. A non-zero
// takeoutID tries to continue an earlier takeout session (when resuming).
func Begin(ctx context.Context, client *telegram.Client, self *tg.User, opts Options,
	rep Reporter, kinds []tgclient.Kind, takeoutID int64) (*Session, error) {
	if opts.SizeLimit <= 0 || opts.SizeLimit > MaxFileSize {
		opts.SizeLimit = MaxFileSize
	}
	if opts.Threads <= 0 {
		opts.Threads = 1
	}
	s := &Session{client: client, raw: client, main: client, opts: opts, rep: rep, self: self, domain: "https://t.me/"}

	if cfg, err := tg.NewClient(client).HelpGetConfig(ctx); err == nil && cfg.MeURLPrefix != "" {
		s.domain = cfg.MeURLPrefix
	}
	if res, err := tg.NewClient(client).HelpGetCountriesList(ctx, &tg.HelpGetCountriesListRequest{LangCode: "en"}); err == nil {
		if list, ok := res.(*tg.HelpCountriesList); ok {
			s.countries = list.Countries
		}
	} else {
		rep.Debug("country list unavailable, phone numbers will not be formatted: %v", err)
	}

	if opts.Takeout {
		if err := s.startTakeout(ctx, kinds, takeoutID); err != nil {
			return nil, err
		}
		ranges, err := tg.NewClient(s.main).MessagesGetSplitRanges(ctx)
		if err != nil {
			return nil, fmt.Errorf("get split ranges: %w", err)
		}
		s.ranges = ranges
	}
	if len(s.ranges) == 0 {
		s.ranges = []tg.MessageRange{{MinID: 1, MaxID: math.MaxInt32}}
	}
	return s, nil
}

func (s *Session) startTakeout(ctx context.Context, kinds []tgclient.Kind, resumeID int64) error {
	if resumeID != 0 {
		client := takeout.NewClient(resumeID, s.raw)
		if _, err := tg.NewClient(client).MessagesGetSplitRanges(ctx); err == nil {
			s.takeout, s.main = client, client
			s.rep.Debug("continuing takeout session %d", resumeID)
			return nil
		} else if !tgerr.Is(err, "TAKEOUT_INVALID", "TAKEOUT_REQUIRED") {
			return fmt.Errorf("check takeout session: %w", err)
		}
	}
	cfg := takeout.Config{
		Files: s.opts.Media != 0,
		OnInitDelay: func(_ context.Context, d time.Duration) error {
			s.rep.TakeoutConfirmation(d)
			return nil
		},
	}
	if cfg.Files && s.opts.SizeLimit < MaxFileSize {
		cfg.FileMaxSize = s.opts.SizeLimit
	}
	for _, k := range kinds {
		switch k {
		case tgclient.KindPersonal, tgclient.KindBot, tgclient.KindSaved, tgclient.KindReplies, tgclient.KindVerifyCodes:
			cfg.MessageUsers = true
		case tgclient.KindPrivateGroup, tgclient.KindPrivateSupergroup:
			cfg.MessageChats = true
			cfg.MessageMegagroups = true
		case tgclient.KindPublicSupergroup:
			cfg.MessageMegagroups = true
		case tgclient.KindPrivateChannel, tgclient.KindPublicChannel:
			cfg.MessageChannels = true
		}
	}
	client, err := takeout.Init(ctx, s.raw, cfg)
	if err != nil {
		return fmt.Errorf("start takeout session: %w", err)
	}
	s.takeout, s.main = client, client
	return nil
}

// TakeoutID returns the takeout session ID (0 without takeout).
func (s *Session) TakeoutID() int64 {
	if s.takeout == nil {
		return 0
	}
	return s.takeout.ID()
}

// Finish ends the takeout session. Unfinished sessions are kept open on
// purpose when an export is interrupted, so that it can be resumed without
// another confirmation.
func (s *Session) Finish(ctx context.Context) error {
	if s.takeout == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	err := s.takeout.Finish(ctx, true)
	s.takeout = nil
	return err
}

func (s *Session) formatPhone(phone string) string { return formatPhone(phone, s.countries) }

// rangeInvoker wraps requests into invokeWithMessagesRange.
type rangeInvoker struct {
	next tg.Invoker
	r    tg.MessageRange
}

func (i rangeInvoker) Invoke(ctx context.Context, input bin.Encoder, output bin.Decoder) error {
	obj, ok := input.(bin.Object)
	if !ok {
		return fmt.Errorf("request %T is not a bin.Object", input)
	}
	return i.next.Invoke(ctx, &tg.InvokeWithMessagesRangeRequest{Range: i.r, Query: obj}, output)
}

// DialogInfo builds the export description of a dialog, finding the basic
// group a supergroup was migrated from, so that its history is exported too.
func (s *Session) DialogInfo(ctx context.Context, d tgclient.Dialog) (*DialogInfo, error) {
	info := &DialogInfo{Kind: string(d.Kind), Name: d.Name, Input: d.Peer}
	n := len(s.ranges)
	all := func() []int {
		splits := make([]int, n)
		for i := range splits {
			splits[i] = i
		}
		return splits
	}
	switch e := d.Entity.(type) {
	case *tg.User:
		info.Name = e.FirstName
		info.PeerID = userPeer(e.ID)
		info.Splits = all()
	case *tg.Chat, *tg.ChatForbidden:
		info.PeerID = PeerID{PeerChat, d.ID}
		info.Splits = all()
	case *tg.Channel:
		info.PeerID = PeerID{PeerChannel, e.ID}
		info.Splits = []int{n - 1}
		if e.Megagroup && !e.Monoforum {
			if chat := s.migratedFrom(ctx, e); chat != nil {
				info.MigratedIn = chat
				splits := make([]int, 0, n+1)
				for i := 0; i < n; i++ {
					splits = append(splits, i-n)
				}
				info.Splits = append(splits, n-1)
			}
		}
	case *tg.ChannelForbidden:
		info.PeerID = PeerID{PeerChannel, e.ID}
		info.Splits = []int{n - 1}
	default:
		return nil, fmt.Errorf("unsupported chat type %s", debugString(d.Entity))
	}
	return info, nil
}

// migratedFrom returns the basic group a supergroup was upgraded from.
func (s *Session) migratedFrom(ctx context.Context, ch *tg.Channel) tg.InputPeerClass {
	api := tg.NewClient(s.main)
	full, err := api.ChannelsGetFullChannel(ctx, &tg.InputChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash})
	if err == nil {
		if cf, ok := full.FullChat.(*tg.ChannelFull); ok {
			if id, ok := cf.GetMigratedFromChatID(); ok && id != 0 {
				return &tg.InputPeerChat{ChatID: id}
			}
		}
	}
	// Fall back to the service message at the start of the history.
	peer := &tg.InputPeerChannel{ChannelID: ch.ID, AccessHash: ch.AccessHash}
	last := s.ranges[len(s.ranges)-1]
	var inv tg.Invoker = s.main
	if s.takeout != nil {
		inv = rangeInvoker{next: s.main, r: last}
	}
	res, err := tg.NewClient(inv).MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{
		Peer: peer, OffsetID: 1, AddOffset: -1, Limit: 1,
	})
	if err != nil {
		return nil
	}
	messages, _, _ := unpackMessages(res)
	for _, m := range messages {
		svc, ok := m.(*tg.MessageService)
		if !ok {
			continue
		}
		if from, ok := svc.Action.(*tg.MessageActionChannelMigrateFrom); ok {
			chats, err := api.MessagesGetChats(ctx, []int64{from.ChatID})
			if err != nil {
				return nil
			}
			for _, c := range chats.GetChats() {
				if chat, ok := c.(*tg.Chat); ok && chat.ID == from.ChatID {
					if to, ok := chat.GetMigratedTo(); ok {
						if in, ok := to.(*tg.InputChannel); ok && in.ChannelID == ch.ID {
							return &tg.InputPeerChat{ChatID: chat.ID}
						}
					}
				}
			}
		}
	}
	return nil
}

// unpackMessages extracts messages and peers from a history response. last
// reports a complete (non-sliced) response.
func unpackMessages(res tg.MessagesMessagesClass) (messages []tg.MessageClass, peers Peers, last bool) {
	switch r := res.(type) {
	case *tg.MessagesMessages:
		return r.Messages, parsePeers(r.Users, r.Chats), true
	case *tg.MessagesMessagesSlice:
		return r.Messages, parsePeers(r.Users, r.Chats), false
	case *tg.MessagesChannelMessages:
		return r.Messages, parsePeers(r.Users, r.Chats), false
	}
	return nil, nil, true
}

// errNotModified is returned for unexpected messagesNotModified responses.
var errNotModified = errors.New("unexpected messages.messagesNotModified")
