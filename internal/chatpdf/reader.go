package chatpdf

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
)

// ChatInfo is the header of an exported chat.
type ChatInfo struct {
	Name  string
	Type  string
	ID    int64
	Index int // position of the chat within the export (0-based)
}

// Entity is a piece of message text with its formatting.
type Entity struct {
	Type       string `json:"type"`
	Text       string `json:"text"`
	Href       string `json:"href"`
	Language   string `json:"language"`
	DocumentID string `json:"document_id"`
	UserID     int64  `json:"user_id"`
	Collapsed  bool   `json:"collapsed"`
}

// PollAnswer is a poll option.
type PollAnswer struct {
	Text   json.RawMessage `json:"text"`
	Voters int             `json:"voters"`
	Chosen bool            `json:"chosen"`
}

// Poll is a poll.
type Poll struct {
	Question    json.RawMessage `json:"question"`
	Closed      bool            `json:"closed"`
	TotalVoters int             `json:"total_voters"`
	Answers     []PollAnswer    `json:"answers"`
}

// Todo is a checklist.
type Todo struct {
	Title   json.RawMessage `json:"title"`
	Answers []struct {
		Text json.RawMessage `json:"text"`
		ID   int             `json:"id"`
	} `json:"answers"`
}

// Contact is a shared contact.
type Contact struct {
	FirstName   string `json:"first_name"`
	LastName    string `json:"last_name"`
	PhoneNumber string `json:"phone_number"`
}

// Location is a point.
type Location struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

// Button is an inline keyboard button.
type Button struct {
	Type string `json:"type"`
	Text string `json:"text"`
	Data string `json:"data"`
}

// Reaction is a message reaction.
type Reaction struct {
	Type       string `json:"type"`
	Count      int    `json:"count"`
	Emoji      string `json:"emoji"`
	DocumentID string `json:"document_id"`
}

// Message is a message of a Telegram Desktop JSON export. Only fields used
// for rendering are decoded; service action details stay in Raw.
type Message struct {
	ID               int64             `json:"id"`
	Type             string            `json:"type"`
	Date             string            `json:"date"`
	DateUnix         string            `json:"date_unixtime"`
	Edited           string            `json:"edited"`
	From             *string           `json:"from"`
	FromID           string            `json:"from_id"`
	Actor            *string           `json:"actor"`
	ActorID          string            `json:"actor_id"`
	Author           string            `json:"author"`
	ForwardedFrom    *string           `json:"forwarded_from"`
	SavedFrom        *string           `json:"saved_from"`
	ReplyToMessageID int64             `json:"reply_to_message_id"`
	ReplyToPeerID    string            `json:"reply_to_peer_id"`
	ViaBot           string            `json:"via_bot"`
	Action           string            `json:"action"`
	Photo            string            `json:"photo"`
	Width            int               `json:"width"`
	Height           int               `json:"height"`
	File             string            `json:"file"`
	FileName         string            `json:"file_name"`
	FileSize         int64             `json:"file_size"`
	Thumbnail        string            `json:"thumbnail"`
	MediaType        string            `json:"media_type"`
	MimeType         string            `json:"mime_type"`
	Duration         int               `json:"duration_seconds"`
	StickerEmoji     string            `json:"sticker_emoji"`
	Performer        string            `json:"performer"`
	Title            string            `json:"title"`
	SelfDestruct     int               `json:"self_destruct_period_seconds"`
	ContactInfo      *Contact          `json:"contact_information"`
	ContactVCard     string            `json:"contact_vcard"`
	LocationInfo     *Location         `json:"-"`
	PlaceName        string            `json:"place_name"`
	Address          string            `json:"address"`
	LivePeriod       int               `json:"live_location_period_seconds"`
	Poll             *Poll             `json:"poll"`
	TodoList         *Todo             `json:"todo_list"`
	GameTitle        string            `json:"game_title"`
	GameDescription  string            `json:"game_description"`
	GameLink         string            `json:"game_link"`
	Invoice          string            `json:"invoice_information"`
	PaidStars        int64             `json:"paid_stars_amount"`
	TextEntities     []Entity          `json:"text_entities"`
	Buttons          [][]Button        `json:"inline_bot_buttons"`
	Reactions        []Reaction        `json:"reactions"`
	Members          []*string         `json:"members"`
	rawText          json.RawMessage   // text (string or array)
	extra            map[string]string // other string/number fields, for service messages
}

// UnmarshalJSON decodes a message, keeping service action fields.
func (m *Message) UnmarshalJSON(data []byte) error {
	type plain Message
	if err := json.Unmarshal(data, (*plain)(m)); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if loc, ok := fields["location_information"]; ok && string(loc) != "null" {
		var l Location
		if json.Unmarshal(loc, &l) == nil {
			m.LocationInfo = &l
		}
	}
	m.rawText = fields["text"]
	if m.Type == "service" {
		m.extra = map[string]string{}
		for k, v := range fields {
			var s string
			if json.Unmarshal(v, &s) == nil {
				m.extra[k] = s
				continue
			}
			var n json.Number
			if json.Unmarshal(v, &n) == nil {
				m.extra[k] = n.String()
				continue
			}
			var b bool
			if json.Unmarshal(v, &b) == nil {
				m.extra[k] = strconv.FormatBool(b)
			}
		}
	}
	return nil
}

// Field returns a raw service field as a string.
func (m *Message) Field(key string) string { return m.extra[key] }

// Entities returns the formatted text of the message.
func (m *Message) Entities() []Entity {
	if len(m.TextEntities) > 0 || len(m.rawText) == 0 {
		return m.TextEntities
	}
	return parseMixedText(m.rawText)
}

// parseMixedText decodes the legacy "text" value: a string, or an array of
// strings and entity objects.
func parseMixedText(raw json.RawMessage) []Entity {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if s == "" {
			return nil
		}
		return []Entity{{Type: "plain", Text: s}}
	}
	var parts []json.RawMessage
	if json.Unmarshal(raw, &parts) != nil {
		return nil
	}
	var out []Entity
	for _, p := range parts {
		var s string
		if json.Unmarshal(p, &s) == nil {
			out = append(out, Entity{Type: "plain", Text: s})
			continue
		}
		var e Entity
		if json.Unmarshal(p, &e) == nil {
			out = append(out, e)
		}
	}
	return out
}

func strOr(p *string, def string) string {
	if p == nil {
		return def
	}
	return *p
}

// MessageReader iterates messages of one chat.
type MessageReader struct {
	dec  *json.Decoder
	done bool
}

// Next returns the next message, or io.EOF at the end of the chat.
func (r *MessageReader) Next() (*Message, error) {
	if r.done {
		return nil, io.EOF
	}
	if !r.dec.More() {
		r.done = true
		if _, err := r.dec.Token(); err != nil { // closing ']'
			return nil, err
		}
		return nil, io.EOF
	}
	var m Message
	if err := r.dec.Decode(&m); err != nil {
		return nil, err
	}
	return &m, nil
}

func (r *MessageReader) drain() error {
	for {
		if _, err := r.Next(); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// ChatFunc is called for each chat of an export. It may stop reading
// messages early; the rest are skipped.
type ChatFunc func(info ChatInfo, messages *MessageReader) error

// WalkFile reads an export's result.json, calling fn for each chat.
func WalkFile(path string, fn ChatFunc) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return Walk(bufio.NewReaderSize(f, 1<<20), fn)
}

// Walk reads an export: either a single chat (as produced by "Export chat
// history") or a full account export with "chats" and "left_chats" lists.
func Walk(r io.Reader, fn ChatFunc) error {
	dec := json.NewDecoder(r)
	dec.UseNumber()
	if err := expectDelim(dec, '{'); err != nil {
		return fmt.Errorf("not a Telegram export: %w", err)
	}
	index := 0
	found := false
	err := walkObject(dec, func(key string) error {
		switch key {
		case "chats", "left_chats":
			if err := expectDelim(dec, '{'); err != nil {
				return err
			}
			return walkObject(dec, func(key string) error {
				if key != "list" {
					return skipValue(dec)
				}
				if err := expectDelim(dec, '['); err != nil {
					return err
				}
				for dec.More() {
					if err := expectDelim(dec, '{'); err != nil {
						return err
					}
					if err := walkChat(dec, index, fn); err != nil {
						return err
					}
					found = true
					index++
				}
				_, err := dec.Token()
				return err
			})
		}
		return errSkip
	}, func(header map[string]json.RawMessage) (bool, error) {
		// Single-chat export: the root object is the chat.
		if _, ok := header["type"]; !ok {
			return false, nil
		}
		found = true
		return true, readChatMessages(dec, chatInfoFrom(header, index), fn)
	})
	if err != nil {
		return err
	}
	if !found {
		return errors.New("no chats found in the export")
	}
	return nil
}

var errSkip = errors.New("skip")

// walkObject iterates keys of the current object. onKey handles known
// container keys (returning errSkip to defer); scalar header fields are
// collected, and onMessages is called when a "messages" array starts.
func walkObject(dec *json.Decoder, onKey func(key string) error, onMessages ...func(map[string]json.RawMessage) (bool, error)) error {
	header := map[string]json.RawMessage{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := tok.(string)
		if !ok {
			return fmt.Errorf("unexpected token %v", tok)
		}
		if key == "messages" && len(onMessages) > 0 {
			handled, err := onMessages[0](header)
			if err != nil {
				return err
			}
			if handled {
				continue
			}
		}
		err = onKey(key)
		if errors.Is(err, errSkip) {
			var raw json.RawMessage
			if err := dec.Decode(&raw); err != nil {
				return err
			}
			if len(raw) > 0 && raw[0] != '{' && raw[0] != '[' {
				header[key] = raw
			}
			continue
		}
		if err != nil {
			return err
		}
	}
	_, err := dec.Token() // closing '}'
	return err
}

func walkChat(dec *json.Decoder, index int, fn ChatFunc) error {
	header := map[string]json.RawMessage{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		key, _ := tok.(string)
		if key == "messages" {
			if err := readChatMessages(dec, chatInfoFrom(header, index), fn); err != nil {
				return err
			}
			continue
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return err
		}
		header[key] = raw
	}
	_, err := dec.Token()
	return err
}

func readChatMessages(dec *json.Decoder, info ChatInfo, fn ChatFunc) error {
	if err := expectDelim(dec, '['); err != nil {
		return err
	}
	mr := &MessageReader{dec: dec}
	if err := fn(info, mr); err != nil {
		return err
	}
	return mr.drain()
}

func chatInfoFrom(header map[string]json.RawMessage, index int) ChatInfo {
	info := ChatInfo{Index: index}
	_ = json.Unmarshal(header["name"], &info.Name)
	_ = json.Unmarshal(header["type"], &info.Type)
	if raw, ok := header["id"]; ok {
		info.ID, _ = strconv.ParseInt(string(raw), 10, 64)
	}
	return info
}

func expectDelim(dec *json.Decoder, d json.Delim) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok != d {
		return fmt.Errorf("expected %q, got %v", d, tok)
	}
	return nil
}

func skipValue(dec *json.Decoder) error {
	var raw json.RawMessage
	return dec.Decode(&raw)
}
