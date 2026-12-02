package export

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gotd/td/tg"
)

func init() { time.Local = time.UTC }

func testPeers() Peers {
	return parsePeers([]tg.UserClass{
		&tg.User{ID: 10, FirstName: "Alice", LastName: "Smith"},
		&tg.User{ID: 20, FirstName: "Bob", Username: "bobby", Bot: true, BotInfoVersion: 1},
	}, []tg.ChatClass{
		&tg.Channel{ID: 30, Title: "News", Broadcast: true},
	})
}

func serialize(t *testing.T, raw tg.MessageClass, prepare func(*Message)) string {
	t.Helper()
	p := &parser{counters: &mediaCounters{}}
	peers := testPeers()
	m := p.parseMessage(raw, peers)
	if prepare != nil {
		prepare(&m)
	}
	return string(serializeMessage(&jsonCtx{depth: 2}, &m, peers, "https://t.me/"))
}

func check(t *testing.T, got, want string) {
	t.Helper()
	want = strings.TrimPrefix(want, "\n")
	if got != want {
		t.Errorf("mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestPlainMessage(t *testing.T) {
	m := &tg.Message{ID: 5, Date: 1700000000, FromID: &tg.PeerUser{UserID: 10}, PeerID: &tg.PeerUser{UserID: 10}, Message: "Hello, world"}
	m.SetFromID(&tg.PeerUser{UserID: 10})
	m.SetEditDate(1700000100)
	m.SetReplyTo(&tg.MessageReplyHeader{ReplyToMsgID: 3, Flags: 1 << 4})
	check(t, serialize(t, m, nil), `
{
   "id": 5,
   "type": "message",
   "date": "2023-11-14T22:13:20",
   "date_unixtime": "1700000000",
   "edited": "2023-11-14T22:15:00",
   "edited_unixtime": "1700000100",
   "from": "Alice Smith",
   "from_id": "user10",
   "reply_to_message_id": 3,
   "text": "Hello, world",
   "text_entities": [
    {
     "type": "plain",
     "text": "Hello, world"
    }
   ]
  }`)
}

func TestEntitiesAndUTF16(t *testing.T) {
	// "😀 bold link": the emoji takes two UTF-16 code units.
	m := &tg.Message{ID: 7, Date: 1700000000, PeerID: &tg.PeerChannel{ChannelID: 30}, Message: "😀 bold https://t.me"}
	m.SetEntities([]tg.MessageEntityClass{
		&tg.MessageEntityCustomEmoji{Offset: 0, Length: 2, DocumentID: 99},
		&tg.MessageEntityBold{Offset: 3, Length: 4},
		&tg.MessageEntityURL{Offset: 8, Length: 12},
	})
	m.SetPostAuthor("Editor")
	got := serialize(t, m, func(m *Message) { m.Text[0].Additional = "stickers/sticker.webp" })
	check(t, got, `
{
   "id": 7,
   "type": "message",
   "date": "2023-11-14T22:13:20",
   "date_unixtime": "1700000000",
   "from": "News",
   "from_id": "channel30",
   "author": "Editor",
   "text": [
    {
     "type": "custom_emoji",
     "text": "😀",
     "document_id": "stickers/sticker.webp"
    },
    " ",
    {
     "type": "bold",
     "text": "bold"
    },
    " ",
    {
     "type": "link",
     "text": "https://t.me"
    }
   ],
   "text_entities": [
    {
     "type": "custom_emoji",
     "text": "😀",
     "document_id": "stickers/sticker.webp"
    },
    {
     "type": "plain",
     "text": " "
    },
    {
     "type": "bold",
     "text": "bold"
    },
    {
     "type": "plain",
     "text": " "
    },
    {
     "type": "link",
     "text": "https://t.me"
    }
   ]
  }`)
}

func TestServiceCreateGroup(t *testing.T) {
	m := &tg.MessageService{ID: 1, Date: 1700000000, PeerID: &tg.PeerChat{ChatID: 5},
		Action: &tg.MessageActionChatCreate{Title: "Friends", Users: []int64{10, 20}}}
	m.SetFromID(&tg.PeerUser{UserID: 10})
	check(t, serialize(t, m, nil), `
{
   "id": 1,
   "type": "service",
   "date": "2023-11-14T22:13:20",
   "date_unixtime": "1700000000",
   "actor": "Alice Smith",
   "actor_id": "user10",
   "action": "create_group",
   "title": "Friends",
   "members": [
    "Alice Smith",
    "Bob"
   ],
   "text": "",
   "text_entities": []
  }`)
}

func TestVoiceMessageAndReactions(t *testing.T) {
	doc := &tg.Document{ID: 77, AccessHash: 1, DCID: 2, MimeType: "audio/ogg", Size: 12345,
		Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeAudio{Voice: true, Duration: 4}}}
	media := &tg.MessageMediaDocument{}
	media.SetDocument(doc)
	m := &tg.Message{ID: 9, Date: 1700000000, PeerID: &tg.PeerUser{UserID: 10}}
	m.SetFromID(&tg.PeerUser{UserID: 20})
	m.SetMedia(media)
	m.SetReactions(tg.MessageReactions{
		Results: []tg.ReactionCount{{Reaction: &tg.ReactionEmoji{Emoticon: "👍"}, Count: 2}},
		RecentReactions: []tg.MessagePeerReaction{
			{PeerID: &tg.PeerUser{UserID: 10}, Date: 1700000050, Reaction: &tg.ReactionEmoji{Emoticon: "👍"}},
		},
	})
	got := serialize(t, m, func(m *Message) {
		if m.Media.Document.File.SuggestedPath != "voice_messages/audio_1@14-11-2023_22-13-20.ogg" {
			t.Errorf("suggested path %q", m.Media.Document.File.SuggestedPath)
		}
		m.Media.Document.File.RelativePath = m.Media.Document.File.SuggestedPath
	})
	check(t, got, `
{
   "id": 9,
   "type": "message",
   "date": "2023-11-14T22:13:20",
   "date_unixtime": "1700000000",
   "from": "Bob",
   "from_id": "user20",
   "file": "voice_messages/audio_1@14-11-2023_22-13-20.ogg",
   "file_size": 12345,
   "media_type": "voice_message",
   "mime_type": "audio/ogg",
   "duration_seconds": 4,
   "text": "",
   "text_entities": [],
   "reactions": [
     {
      "type": "emoji",
      "count": 2,
      "emoji": "👍",
      "recent": [
       {
        "from": "Alice Smith",
        "from_id": "user10",
        "date": "2023-11-14T22:14:10"
       }
      ]
     }
    ]
  }`)
}

func TestSkippedPhoto(t *testing.T) {
	photo := &tg.Photo{ID: 1, AccessHash: 2, DCID: 2, Date: 1700000000, Sizes: []tg.PhotoSizeClass{
		&tg.PhotoSize{Type: "x", W: 800, H: 600, Size: 50000},
	}}
	media := &tg.MessageMediaPhoto{}
	media.SetPhoto(photo)
	m := &tg.Message{ID: 2, Date: 1700000000, PeerID: &tg.PeerUser{UserID: 10}, Message: "caption"}
	m.SetFromID(&tg.PeerUser{UserID: 10})
	m.SetMedia(media)
	got := serialize(t, m, func(m *Message) { m.Media.Photo.Image.File.Skip = SkipFileType })
	check(t, got, `
{
   "id": 2,
   "type": "message",
   "date": "2023-11-14T22:13:20",
   "date_unixtime": "1700000000",
   "from": "Alice Smith",
   "from_id": "user10",
   "photo": "(File not included. Change data exporting settings to download.)",
   "photo_file_size": 50000,
   "width": 800,
   "height": 600,
   "text": "caption",
   "text_entities": [
    {
     "type": "plain",
     "text": "caption"
    }
   ]
  }`)
}

func TestChatFileLayout(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, resultFileName)
	info := &DialogInfo{Kind: "personal_chat", Name: "Alice", PeerID: userPeer(10)}
	w, err := createChatWriter(path, info, "https://t.me/")
	if err != nil {
		t.Fatal(err)
	}
	p := &parser{counters: &mediaCounters{}}
	msgs := []Message{
		p.parseMessage(&tg.Message{ID: 1, Date: 1700000000, PeerID: &tg.PeerUser{UserID: 10}, Message: "a"}, testPeers()),
		p.parseMessage(&tg.Message{ID: 2, Date: 1700000001, PeerID: &tg.PeerUser{UserID: 10}, Message: "b"}, testPeers()),
	}
	if err := w.writeMessages(msgs[:1], testPeers()); err != nil {
		t.Fatal(err)
	}
	offset, _ := w.sync()
	if err := w.writeMessages(msgs[1:], testPeers()); err != nil {
		t.Fatal(err)
	}
	w.close()
	// Resume from the checkpoint after the first message: same result.
	w, err = resumeChatWriter(path, offset, true, "https://t.me/")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.writeMessages(msgs[1:], testPeers()); err != nil {
		t.Fatal(err)
	}
	if err := w.finish(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	check(t, string(data), `
{
 "name": "Alice",
 "type": "personal_chat",
 "id": 10,
 "messages": [
  {
   "id": 1,
   "type": "message",
   "date": "2023-11-14T22:13:20",
   "date_unixtime": "1700000000",
   "from": "Alice Smith",
   "from_id": "user10",
   "text": "a",
   "text_entities": [
    {
     "type": "plain",
     "text": "a"
    }
   ]
  },
  {
   "id": 2,
   "type": "message",
   "date": "2023-11-14T22:13:21",
   "date_unixtime": "1700000001",
   "from": "Alice Smith",
   "from_id": "user10",
   "text": "b",
   "text_entities": [
    {
     "type": "plain",
     "text": "b"
    }
   ]
  }
 ]
}`)
}

func TestFormatPhone(t *testing.T) {
	countries := []tg.HelpCountry{
		{ISO2: "US", CountryCodes: []tg.HelpCountryCode{{CountryCode: "1", Patterns: []string{"XXX XXX XXXX"}}}},
		{ISO2: "RU", CountryCodes: []tg.HelpCountryCode{{CountryCode: "7", Patterns: []string{"XXX XXX XXXX"}}}},
	}
	for in, want := range map[string]string{
		"15551234567": "+1 555 123 4567",
		"79123456789": "+7 912 345 6789",
		"4930123456":  "4930123456",
		"0123":        "0123",
	} {
		if got := formatPhone(in, countries); got != want {
			t.Errorf("formatPhone(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFormatAmount(t *testing.T) {
	for _, tc := range []struct {
		amount   int64
		currency string
		want     string
	}{
		{1999, "USD", "$19.99"},
		{123456, "EUR", "1 234,56 €"},
		{500, "JPY", "¥500"},
		{50, "XTR", "⭐50"},
	} {
		if got := formatAmount(tc.amount, tc.currency); got != tc.want {
			t.Errorf("formatAmount(%d, %s) = %q, want %q", tc.amount, tc.currency, got, tc.want)
		}
	}
}

func TestPrepareRelativePath(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "files"), 0o755)
	os.WriteFile(filepath.Join(dir, "files", "a.tar.gz"), nil, 0o644)
	if got := prepareRelativePath(dir, "files/a.tar.gz"); got != "files/a (1).tar.gz" {
		t.Errorf("got %q", got)
	}
	if got := prepareRelativePath(dir, "files/b.txt"); got != "files/b.txt" {
		t.Errorf("got %q", got)
	}
}
