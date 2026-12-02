package export

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/telegram/takeout"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

var timeNow = time.Now

const (
	maxEmojiPerRequest = 100
	parallelMinSize    = 1 << 20 // files smaller than this use one connection
)

// filePolicy decides whether and how a file is downloaded.
type filePolicy struct {
	typ             MediaType
	controllingSize int64
	refresh         downloader.RefreshFunc
}

// resolveCustomEmoji fetches the documents of custom emoji used in the slice.
func (c *chatExport) resolveCustomEmoji(ctx context.Context, list []Message) error {
	unresolved := map[int64]bool{}
	collect := func(s string) {
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil || id == 0 {
			return
		}
		if _, ok := c.emoji[id]; ok {
			return
		}
		if _, ok := c.emojiDone[id]; ok {
			return
		}
		unresolved[id] = true
	}
	for i := range list {
		m := &list[i]
		if c.skipByDate(m) {
			continue
		}
		for _, part := range m.Text {
			if part.Type == TextCustomEmoji {
				collect(part.Additional)
			}
		}
		for _, r := range m.Reactions {
			if r.Type == ReactionCustomEmoji {
				collect(r.DocumentID)
			}
		}
	}
	ids := sortedKeys(unresolved)
	api := tg.NewClient(c.s.main)
	for len(ids) > 0 {
		n := min(len(ids), maxEmojiPerRequest)
		batch := ids[len(ids)-n:]
		ids = ids[:len(ids)-n]
		docs, err := api.MessagesGetCustomEmojiDocuments(ctx, batch)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			c.s.rep.Warn("could not resolve custom emoji: %v", err)
		}
		for _, d := range docs {
			doc := c.p.parseDocument(d, 0)
			c.emoji[doc.ID] = doc
		}
		for _, id := range batch {
			if _, ok := c.emoji[id]; !ok {
				c.emoji[id] = &Document{ID: id, File: File{Skip: SkipUnavailable}}
			}
		}
	}
	return nil
}

// emojiValue downloads a custom emoji file and returns the value written in
// place of its document ID.
func (c *chatExport) emojiValue(ctx context.Context, data string) (string, error) {
	id, err := strconv.ParseInt(data, 10, 64)
	if err != nil || id == 0 {
		return data, nil
	}
	if st, ok := c.emojiDone[id]; ok {
		return emojiResult(st.Path, st.Skip), nil
	}
	doc, ok := c.emoji[id]
	if !ok {
		return unavailableEmoji, nil
	}
	pol := filePolicy{
		typ:             doc.MediaType(),
		controllingSize: doc.File.Size,
		refresh:         c.emojiRefresher(id, doc.File.Location),
	}
	if err := c.loadFile(ctx, &doc.File, pol); err != nil {
		return "", err
	}
	return emojiResult(doc.File.RelativePath, doc.File.Skip), nil
}

func emojiResult(path string, skip SkipReason) string {
	switch skip {
	case SkipUnavailable:
		return unavailableEmoji
	case SkipFileType, SkipFileSize:
		return ""
	}
	return path
}

func (c *chatExport) loadMessageEmoji(ctx context.Context, m *Message) error {
	for i := range m.Text {
		if m.Text[i].Type == TextCustomEmoji {
			v, err := c.emojiValue(ctx, m.Text[i].Additional)
			if err != nil {
				return err
			}
			m.Text[i].Additional = v
		}
	}
	for i := range m.Reactions {
		if m.Reactions[i].Type == ReactionCustomEmoji {
			v, err := c.emojiValue(ctx, m.Reactions[i].DocumentID)
			if err != nil {
				return err
			}
			m.Reactions[i].DocumentID = v
		}
	}
	return nil
}

// loadMessageFiles downloads the files of a message: the main file (photo,
// document, vCard or service action photo), then the document thumbnail.
func (c *chatExport) loadMessageFiles(ctx context.Context, local int, m *Message) error {
	var (
		main    *File
		mainTyp = MediaPhoto
	)
	if m.Action != nil && m.Action.Photo != nil {
		main = &m.Action.Photo.Image.File
	} else if main = m.Media.mainFile(); main != nil && m.Media.Document != nil {
		mainTyp = m.Media.Document.MediaType()
	}
	if main == nil {
		return nil
	}
	api, peer := c.splitAPI(local)
	mainSize := main.Size
	if err := c.loadFile(ctx, main, filePolicy{
		typ:             mainTyp,
		controllingSize: mainSize,
		refresh:         c.messageRefresher(api, peer, m.ID, main.Location),
	}); err != nil {
		return err
	}
	if d := m.Media.Document; d != nil && d.Thumb.Width > 0 {
		if err := c.loadFile(ctx, &d.Thumb.File, filePolicy{
			typ:             d.MediaType(),
			controllingSize: mainSize,
			refresh:         c.messageRefresher(api, peer, m.ID, d.Thumb.File.Location),
		}); err != nil {
			return err
		}
	}
	return nil
}

// loadFile applies the download policy and downloads or writes the file.
func (c *chatExport) loadFile(ctx context.Context, f *File, pol filePolicy) error {
	switch {
	case f.RelativePath != "" || f.Skip != SkipNone:
		return nil
	case f.Location == nil && len(f.Content) == 0:
		f.Skip = SkipUnavailable
		return nil
	case c.s.opts.Media&pol.typ != pol.typ:
		f.Skip = SkipFileType
		return nil
	case pol.controllingSize > c.s.opts.SizeLimit:
		f.Skip = SkipFileSize
		return nil
	}
	if f.Location != nil {
		if rel, ok := c.fileCache[f.Location.Key]; ok {
			f.RelativePath = rel
			return nil
		}
	}
	var (
		rel string
		err error
	)
	if len(f.Content) > 0 {
		rel, err = c.writeContent(f)
	} else {
		rel, err = c.download(ctx, f, pol)
	}
	if err != nil {
		return err
	}
	if rel == "" {
		f.Skip = SkipUnavailable
		return nil
	}
	f.RelativePath = rel
	if f.Location != nil {
		c.fileCache[f.Location.Key] = rel
	}
	return nil
}

func (c *chatExport) target(f *File) (rel, abs string, err error) {
	rel = prepareRelativePath(c.dir, f.SuggestedPath)
	abs = filepath.Join(c.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", "", err
	}
	return rel, abs, nil
}

func (c *chatExport) writeContent(f *File) (string, error) {
	rel, abs, err := c.target(f)
	if err != nil {
		return "", err
	}
	if err := c.log.add(rel); err != nil {
		return "", err
	}
	if err := os.WriteFile(abs, f.Content, 0o644); err != nil {
		return "", err
	}
	return rel, nil
}

// download fetches a file from its data center. It returns "" when the
// file is unavailable on the server.
func (c *chatExport) download(ctx context.Context, f *File, pol filePolicy) (string, error) {
	rel, abs, err := c.target(f)
	if err != nil {
		return "", err
	}
	inv, err := c.s.client.FileDC(ctx, f.Location.DC)
	if err != nil {
		return "", fmt.Errorf("connect to DC %d: %w", f.Location.DC, err)
	}
	if c.s.takeout != nil {
		inv = takeout.NewClient(c.s.takeout.ID(), inv)
	}
	threads := 1
	if f.Size >= parallelMinSize {
		threads = c.s.opts.Threads
	}
	builder := c.s.client.DownloadVia(inv, f.Location.Location).
		WithSize(f.Size).
		WithThreads(threads).
		WithProgress(func(done, total int64) { c.s.rep.File(rel, done, total) })
	if pol.refresh != nil {
		builder = builder.WithRefresh(pol.refresh)
	}
	c.s.rep.File(rel, 0, f.Size)
	part := abs + ".part"
	if _, err := builder.ToPath(ctx, part); err != nil {
		_ = os.Remove(part)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if rpc, ok := tgerr.As(err); ok {
			if _, flood := tgerr.AsFloodWait(err); !flood {
				c.s.rep.Warn("file %s is unavailable: %s", rel, rpc.Type)
				return "", nil
			}
		}
		return "", fmt.Errorf("download %s: %w", rel, err)
	}
	if err := c.log.add(rel); err != nil {
		return "", err
	}
	if err := os.Rename(part, abs); err != nil {
		return "", err
	}
	return rel, nil
}

// messageRefresher re-fetches a message to obtain a fresh file reference.
func (c *chatExport) messageRefresher(api *tg.Client, peer tg.InputPeerClass, msgID int, loc *FileLocation) downloader.RefreshFunc {
	if loc == nil {
		return nil
	}
	key := loc.Key
	return func(ctx context.Context) (tg.InputFileLocationClass, error) {
		ids := []tg.InputMessageClass{&tg.InputMessageID{ID: msgID}}
		var (
			res tg.MessagesMessagesClass
			err error
		)
		if ch, ok := peer.(*tg.InputPeerChannel); ok {
			res, err = api.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{
				Channel: &tg.InputChannel{ChannelID: ch.ChannelID, AccessHash: ch.AccessHash},
				ID:      ids,
			})
		} else {
			res, err = api.MessagesGetMessages(ctx, ids)
		}
		if err != nil {
			return nil, err
		}
		messages, peers, _ := unpackMessages(res)
		scratch := &parser{counters: &mediaCounters{}}
		for _, raw := range messages {
			if raw.GetID() != msgID {
				continue
			}
			m := scratch.parseMessage(raw, peers)
			for _, f := range m.files() {
				if f.Location != nil && f.Location.Key == key {
					return f.Location.Location, nil
				}
			}
		}
		return nil, errors.New("file is no longer attached to the message")
	}
}

// emojiRefresher re-fetches a custom emoji document.
func (c *chatExport) emojiRefresher(id int64, loc *FileLocation) downloader.RefreshFunc {
	if loc == nil {
		return nil
	}
	key := loc.Key
	return func(ctx context.Context) (tg.InputFileLocationClass, error) {
		docs, err := tg.NewClient(c.s.main).MessagesGetCustomEmojiDocuments(ctx, []int64{id})
		if err != nil {
			return nil, err
		}
		scratch := &parser{counters: &mediaCounters{}}
		for _, d := range docs {
			doc := scratch.parseDocument(d, 0)
			if doc.File.Location != nil && doc.File.Location.Key == key {
				return doc.File.Location.Location, nil
			}
		}
		return nil, errors.New("custom emoji document not found")
	}
}
