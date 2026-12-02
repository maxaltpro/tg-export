package chatpdf

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const singleChat = `{
 "name": "Alice",
 "type": "personal_chat",
 "id": 42,
 "messages": [
  {"id": 1, "type": "message", "date": "2024-01-01T10:00:00", "date_unixtime": "1", "from": "Alice", "from_id": "user42",
   "text": "Hello", "text_entities": [{"type": "plain", "text": "Hello"}]},
  {"id": 2, "type": "message", "date": "2024-01-01T10:01:00", "date_unixtime": "2", "from": "Me", "from_id": "user1",
   "reply_to_message_id": 1, "text": ["Hi ", {"type": "bold", "text": "Alice"}]},
  {"id": 3, "type": "service", "date": "2024-01-02T09:00:00", "date_unixtime": "3", "actor": "Me", "actor_id": "user1",
   "action": "phone_call", "duration_seconds": 75, "discard_reason": "hangup", "text": "", "text_entities": []},
  {"id": 4, "type": "message", "date": "2024-01-02T09:05:00", "date_unixtime": "4", "from": "Alice", "from_id": "user42",
   "location_information": {"latitude": 1.5, "longitude": 2.5}, "text": "", "text_entities": []}
 ]
}`

func TestWalkSingleChat(t *testing.T) {
	var got []string
	err := Walk(strings.NewReader(singleChat), func(info ChatInfo, msgs *MessageReader) error {
		if info.Name != "Alice" || info.Type != "personal_chat" || info.ID != 42 {
			t.Errorf("info = %+v", info)
		}
		for {
			m, err := msgs.Next()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			got = append(got, plainText(m.Entities()))
			if m.ID == 3 && serviceText(m) != "Me · Call · 1:15" {
				t.Errorf("service text = %q", serviceText(m))
			}
			if m.ID == 4 && (m.LocationInfo == nil || m.LocationInfo.Latitude != 1.5) {
				t.Errorf("location = %+v", m.LocationInfo)
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, "|") != "Hello|Hi Alice||" {
		t.Errorf("texts = %q", got)
	}
}

func TestWalkFullExport(t *testing.T) {
	data := `{"about": "x", "personal_information": {"user_id": 1}, "chats": {"about": "y", "list": [
	  {"name": "A", "type": "personal_chat", "id": 2, "messages": [{"id": 1, "type": "message", "date": "2024-01-01T00:00:00", "text": "a"}]},
	  {"type": "saved_messages", "id": 1, "messages": []}
	]}, "left_chats": {"about": "z", "list": [{"name": "C", "type": "public_channel", "id": 3, "messages": []}]}}`
	var names []string
	err := Walk(strings.NewReader(data), func(info ChatInfo, msgs *MessageReader) error {
		names = append(names, info.Type)
		return nil // messages are skipped automatically
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(names, ",") != "personal_chat,saved_messages,public_channel" {
		t.Errorf("chats = %v", names)
	}
}

func TestConvert(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "result.json"), []byte(singleChat), 0o644); err != nil {
		t.Fatal(err)
	}
	chats, err := Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 1 || chats[0].Messages != 4 || !chats[0].replyTargets[1] {
		t.Fatalf("summary = %+v", chats[0])
	}
	out := filepath.Join(dir, "out.pdf")
	if err := Convert(dir, chats[0], out, Options{Attach: true}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte("%PDF-1.7")) || !bytes.HasSuffix(data, []byte("%%EOF\n")) {
		t.Error("not a complete PDF")
	}
	for _, want := range []string{"/Type/Catalog", "/Outlines", "/Dests", "/FontFile2", "/ToUnicode"} {
		if !bytes.Contains(data, []byte(want)) {
			t.Errorf("PDF lacks %s", want)
		}
	}
}
