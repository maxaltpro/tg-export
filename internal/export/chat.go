package export

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"maxalt.pro/tg-export/internal/tgclient"
)

const messagesSliceLimit = 100

// chatExport is the export process of one chat.
type chatExport struct {
	s     *Session
	info  *DialogInfo
	dir   string
	state *State
	p     *parser
	out   *chatWriter
	log   *filesLog

	onlyMine  bool                 // only own messages (left/private channels)
	fileCache map[string]string    // location key → relative path
	emoji     map[int64]*Document  // resolved custom emoji documents
	emojiDone map[int64]emojiState // emoji files from a resumed state
	total     int
}

// ExportChat exports one chat into dir (which must exist). When resume is
// not nil, the export continues from that checkpoint.
func (s *Session) ExportChat(ctx context.Context, d tgclient.Dialog, dir string, resume *State) error {
	info, err := s.DialogInfo(ctx, d)
	if err != nil {
		return err
	}
	c := &chatExport{
		s:         s,
		info:      info,
		dir:       dir,
		fileCache: map[string]string{},
		emoji:     map[int64]*Document{},
		emojiDone: map[int64]emojiState{},
	}
	if err := c.open(ctx, d, resume); err != nil {
		return err
	}
	if err := c.run(ctx); err != nil {
		c.out.close()
		c.log.close()
		return err
	}
	if err := c.out.finish(); err != nil {
		c.log.close()
		return err
	}
	c.log.close()
	removeState(dir)
	return nil
}

func (c *chatExport) open(ctx context.Context, d tgclient.Dialog, resume *State) error {
	if resume != nil {
		c.state = resume
		for id, st := range resume.Emoji {
			if n, err := strconv.ParseInt(id, 10, 64); err == nil {
				c.emojiDone[n] = st
			}
		}
		if err := rollbackFiles(c.dir, resume.FilesLogOffset); err != nil {
			return fmt.Errorf("roll back partial files: %w", err)
		}
		out, err := resumeChatWriter(filepath.Join(c.dir, resultFileName), resume.ResultOffset, resume.HadItem, c.s.domain)
		if err != nil {
			return err
		}
		c.out = out
	} else {
		c.state = &State{
			Version:          stateVersion,
			Chat:             d.Key(),
			Username:         d.Username,
			Media:            c.s.opts.Media,
			SizeLimit:        c.s.opts.SizeLimit,
			From:             c.s.opts.From,
			Till:             c.s.opts.Till,
			Takeout:          c.s.opts.Takeout,
			LargestIDPlusOne: 1,
		}
		out, err := createChatWriter(filepath.Join(c.dir, resultFileName), c.info, c.s.domain)
		if err != nil {
			return err
		}
		c.out = out
	}
	log, err := openFilesLog(c.dir, c.state.FilesLogOffset)
	if err != nil {
		c.out.close()
		return err
	}
	c.log = log
	c.p = &parser{
		counters: &c.state.Counters,
		selfID:   c.s.self.ID,
		phone:    c.s.formatPhone,
	}
	return nil
}

// splitAPI returns the API client and peer for a local split index.
func (c *chatExport) splitAPI(local int) (*tg.Client, tg.InputPeerClass) {
	split := c.info.Splits[local]
	peer := c.info.Input
	if split < 0 {
		peer = c.info.MigratedIn
		split += len(c.s.ranges)
	}
	inv := c.s.main
	if c.s.takeout != nil {
		inv = rangeInvoker{next: c.s.main, r: c.s.ranges[split]}
	}
	return tg.NewClient(inv), peer
}

func (c *chatExport) requestMessages(ctx context.Context, local, offsetID, offsetDate, addOffset, limit int) (tg.MessagesMessagesClass, error) {
	api, peer := c.splitAPI(local)
	for {
		if c.onlyMine {
			return api.MessagesSearch(ctx, &tg.MessagesSearchRequest{
				Peer:      peer,
				FromID:    &tg.InputPeerSelf{},
				Filter:    &tg.InputMessagesFilterEmpty{},
				OffsetID:  offsetID,
				AddOffset: addOffset,
				Limit:     limit,
			})
		}
		req := &tg.MessagesGetHistoryRequest{
			Peer:       peer,
			OffsetID:   offsetID,
			OffsetDate: offsetDate,
			AddOffset:  addOffset,
			Limit:      limit,
		}
		if offsetDate != 0 {
			req.OffsetID = 0
		}
		res, err := api.MessagesGetHistory(ctx, req)
		if err != nil && tgerr.Is(err, "CHANNEL_PRIVATE") {
			if _, ok := peer.(*tg.InputPeerChannel); ok {
				// We left or were removed: only our own messages are available.
				c.onlyMine = true
				c.s.rep.Warn("no access to the full history of %q, exporting only your own messages", c.info.Name)
				continue
			}
		}
		return res, err
	}
}

func singleMessageDate(res tg.MessagesMessagesClass) int {
	messages, _, _ := unpackMessages(res)
	if len(messages) == 0 {
		return 0
	}
	if m, ok := messages[0].(interface{ GetDate() int }); ok {
		return m.GetDate()
	}
	return 0
}

func messagesCount(res tg.MessagesMessagesClass) int {
	switch r := res.(type) {
	case *tg.MessagesMessages:
		return len(r.Messages)
	case *tg.MessagesMessagesSlice:
		return r.Count
	case *tg.MessagesChannelMessages:
		return r.Count
	}
	return -1
}

// countMessages computes the number of messages of each split, applying the
// date filter the same way Telegram Desktop does.
func (c *chatExport) countMessages(ctx context.Context) error {
	opts := c.s.opts
	counts := make([]int, len(c.info.Splits))
	for i := range c.info.Splits {
		res, err := c.requestMessages(ctx, i, 0, 0, 0, 1)
		if err != nil {
			return fmt.Errorf("count messages: %w", err)
		}
		count := messagesCount(res)
		if count < 0 {
			return errNotModified
		}
		if date := singleMessageDate(res); !(date > 0 && date > opts.From) {
			continue // No messages in the requested range.
		}
		if opts.From > 0 && !c.onlyMine {
			res, err := c.requestMessages(ctx, i, 0, opts.From-1, 0, 1)
			if err != nil {
				return fmt.Errorf("count messages: %w", err)
			}
			switch r := res.(type) {
			case *tg.MessagesMessagesSlice:
				if v, ok := r.GetOffsetIDOffset(); ok {
					count = v
				}
			case *tg.MessagesChannelMessages:
				if v, ok := r.GetOffsetIDOffset(); ok {
					count = v
				}
			}
		}
		if opts.Till > 0 {
			res, err := c.requestMessages(ctx, i, 1, 0, -1, 1)
			if err != nil {
				return fmt.Errorf("count messages: %w", err)
			}
			if date := singleMessageDate(res); !(date > 0 && date < opts.Till) {
				continue
			}
		}
		counts[i] = count
	}
	c.state.Counts = counts
	return nil
}

func (c *chatExport) skipByDate(m *Message) bool {
	opts := c.s.opts
	return (opts.From > 0 && m.Date < opts.From) || (opts.Till > 0 && m.Date >= opts.Till)
}

func (c *chatExport) run(ctx context.Context) error {
	resumed := c.state.Counts != nil
	if !resumed {
		if err := c.countMessages(ctx); err != nil {
			return err
		}
		if err := c.checkpoint(); err != nil {
			return err
		}
	}
	for _, n := range c.state.Counts {
		c.total += n
	}
	c.s.rep.ChatStarted(c.info, c.dir, c.total, resumed)
	c.s.rep.Messages(c.state.MessagesDone, c.total)

	for c.state.SplitIndex < len(c.info.Splits) {
		local := c.state.SplitIndex
		last := c.state.Counts[local] == 0
		if !last {
			offsetDate := 0
			if c.state.LargestIDPlusOne == 1 && c.s.opts.From > 0 {
				offsetDate = c.s.opts.From - 1
			}
			res, err := c.requestMessages(ctx, local, c.state.LargestIDPlusOne, offsetDate, -messagesSliceLimit, messagesSliceLimit)
			if err != nil {
				return fmt.Errorf("get messages: %w", err)
			}
			raw, peers, complete := unpackMessages(res)
			if raw == nil && complete {
				if _, ok := res.(*tg.MessagesMessagesNotModified); ok {
					return errNotModified
				}
			}
			last = complete || len(raw) == 0
			if len(raw) > 0 {
				if err := c.processSlice(ctx, local, raw, peers); err != nil {
					return err
				}
				// Stop early once past the end of the date range.
				if c.s.opts.Till > 0 && c.sliceReachedTill(raw) {
					last = true
				}
			}
		}
		if last {
			c.state.SplitIndex++
			c.state.LargestIDPlusOne = 1
		}
		if err := c.checkpoint(); err != nil {
			return err
		}
	}
	return nil
}

func (c *chatExport) sliceReachedTill(raw []tg.MessageClass) bool {
	for _, m := range raw {
		if d, ok := m.(interface{ GetDate() int }); ok && d.GetDate() >= c.s.opts.Till {
			return true
		}
	}
	return false
}

// processSlice parses, downloads files of and writes one slice. raw is in
// server order (newest first).
func (c *chatExport) processSlice(ctx context.Context, local int, raw []tg.MessageClass, peers Peers) error {
	list := make([]Message, 0, len(raw))
	for i := len(raw) - 1; i >= 0; i-- {
		list = append(list, c.p.parseMessage(raw[i], peers))
	}
	if err := c.resolveCustomEmoji(ctx, list); err != nil {
		return err
	}
	for i := range list {
		m := &list[i]
		if c.skipByDate(m) {
			continue
		}
		if err := c.loadMessageEmoji(ctx, m); err != nil {
			return err
		}
		if err := c.loadMessageFiles(ctx, local, m); err != nil {
			return err
		}
	}
	c.state.LargestIDPlusOne = list[len(list)-1].ID + 1

	migrated := c.info.Splits[local] < 0
	written := list[:0]
	for i := range list {
		m := list[i]
		if c.skipByDate(&m) {
			continue
		}
		if migrated {
			m.ID += migratedIDShift
			if m.ReplyToMsgID != 0 && m.ReplyToPeerID.IsZero() {
				m.ReplyToMsgID += migratedIDShift
			}
		}
		written = append(written, m)
	}
	if err := c.out.writeMessages(written, peers); err != nil {
		return err
	}
	c.state.MessagesDone += len(written)
	c.s.rep.Messages(c.state.MessagesDone, max(c.total, c.state.MessagesDone))
	return nil
}

// checkpoint makes all progress so far durable.
func (c *chatExport) checkpoint() error {
	offset, err := c.out.sync()
	if err != nil {
		return err
	}
	logOffset, err := c.log.sync()
	if err != nil {
		return err
	}
	c.state.ResultOffset = offset
	c.state.HadItem = c.out.hadItem
	c.state.FilesLogOffset = logOffset
	c.state.TakeoutID = c.s.TakeoutID()
	c.state.Emoji = map[string]emojiState{}
	for id, st := range c.emojiDone {
		c.state.Emoji[strconv.FormatInt(id, 10)] = st
	}
	for id, doc := range c.emoji {
		if doc.File.RelativePath != "" || doc.File.Skip != SkipNone {
			c.state.Emoji[strconv.FormatInt(id, 10)] = emojiState{Path: doc.File.RelativePath, Skip: doc.File.Skip}
		}
	}
	return saveState(c.dir, c.state)
}

// PrepareDir chooses the export directory like Telegram Desktop: base
// itself when it does not exist or is empty, otherwise a new
// "ChatExport_YYYY-MM-DD" subdirectory (with " (N)" appended if taken).
// With forceSub, a subdirectory is always created.
func PrepareDir(base string, forceSub bool) (string, error) {
	abs, err := filepath.Abs(base)
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(abs)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	dir := abs
	if forceSub || len(entries) > 0 {
		name := "ChatExport_" + timeNow().Format("2006-01-02")
		dir = filepath.Join(abs, name)
		for i := 1; ; i++ {
			if _, err := os.Stat(dir); os.IsNotExist(err) {
				break
			}
			dir = filepath.Join(abs, name+" ("+strconv.Itoa(i)+")")
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// prepareRelativePath returns suggested, or "name (N).ext" when a file with
// that name already exists in dir.
func prepareRelativePath(dir, suggested string) string {
	exists := func(rel string) bool {
		_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
		return err == nil
	}
	if !exists(suggested) {
		return suggested
	}
	// Split at the first dot of the file name, so "a.tar.xz" → "a (1).tar.xz".
	slash := strings.LastIndex(suggested, "/") + 1
	base, ext := suggested, ""
	if dot := strings.Index(suggested[slash:], "."); dot >= 0 {
		base, ext = suggested[:slash+dot], suggested[slash+dot:]
	}
	for i := 1; ; i++ {
		candidate := base + " (" + strconv.Itoa(i) + ")" + ext
		if !exists(candidate) {
			return candidate
		}
	}
}

// sortedKeys returns map keys in ascending order.
func sortedKeys(m map[int64]bool) []int64 {
	keys := make([]int64, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	return keys
}
