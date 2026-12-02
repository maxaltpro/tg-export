package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"maxalt.pro/tg-export/internal/tgclient"
)

// fakeServer serves a chat history of n messages with IDs 1..n.
type fakeServer struct {
	n         int
	failAfter int // fail history requests after this many (0 = never)
	requests  int
}

var errFakeNetwork = errors.New("fake network failure")

func (f *fakeServer) message(id int) tg.MessageClass {
	m := &tg.Message{ID: id, Date: 1700000000 + id*60, PeerID: &tg.PeerUser{UserID: 10}, Message: fmt.Sprintf("message %d", id)}
	if id%2 == 0 {
		m.SetFromID(&tg.PeerUser{UserID: 1})
		m.Out = true
	}
	return m
}

func (f *fakeServer) Invoke(_ context.Context, input bin.Encoder, output bin.Decoder) error {
	req, ok := input.(*tg.MessagesGetHistoryRequest)
	if !ok {
		return fmt.Errorf("unexpected request %T", input)
	}
	f.requests++
	if f.failAfter > 0 && f.requests > f.failAfter {
		return errFakeNetwork
	}
	var ids []int
	if req.OffsetID == 0 && req.AddOffset == 0 {
		ids = []int{f.n} // newest message, for counting
	} else {
		from := req.OffsetID - (req.AddOffset + req.Limit) // add_offset = -limit
		for id := from + req.Limit - 1; id >= from; id-- {
			if id >= 1 && id <= f.n {
				ids = append(ids, id) // newest first, like Telegram
			}
		}
	}
	res := &tg.MessagesMessagesSlice{Count: f.n, Users: []tg.UserClass{
		&tg.User{ID: 10, FirstName: "Alice"},
		&tg.User{ID: 1, FirstName: "Me", Self: true},
	}}
	for _, id := range ids {
		res.Messages = append(res.Messages, f.message(id))
	}
	output.(*tg.MessagesMessagesBox).Messages = res
	return nil
}

type nopReporter struct{}

func (nopReporter) ChatStarted(*DialogInfo, string, int, bool) {}
func (nopReporter) Messages(int, int)                           {}
func (nopReporter) File(string, int64, int64)                   {}
func (nopReporter) Warn(string, ...any)                         {}
func (nopReporter) Debug(string, ...any)                        {}
func (nopReporter) TakeoutConfirmation(time.Duration)           {}

func testSession(inv tg.Invoker) *Session {
	return &Session{
		raw: inv, main: inv,
		opts:   Options{SizeLimit: MaxFileSize, Threads: 1},
		rep:    nopReporter{},
		self:   &tg.User{ID: 1},
		ranges: []tg.MessageRange{{MinID: 1, MaxID: math.MaxInt32}},
		domain: "https://t.me/",
	}
}

func testDialog() tgclient.Dialog {
	d, _ := tgclient.DialogFromEntity(&tg.User{ID: 10, FirstName: "Alice", AccessHash: 5})
	return d
}

func readMessages(t *testing.T, dir string) ([]int, []byte) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, resultFileName))
	if err != nil {
		t.Fatal(err)
	}
	var chat struct {
		Name     string `json:"name"`
		Messages []struct {
			ID int `json:"id"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(data, &chat); err != nil {
		t.Fatalf("result.json is not valid JSON: %v", err)
	}
	var ids []int
	for _, m := range chat.Messages {
		ids = append(ids, m.ID)
	}
	return ids, data
}

func TestExportSlices(t *testing.T) {
	dir := t.TempDir()
	srv := &fakeServer{n: 250}
	if err := testSession(srv).ExportChat(context.Background(), testDialog(), dir, nil); err != nil {
		t.Fatal(err)
	}
	ids, _ := readMessages(t, dir)
	if len(ids) != 250 {
		t.Fatalf("exported %d messages, want 250", len(ids))
	}
	for i, id := range ids {
		if id != i+1 {
			t.Fatalf("message %d has ID %d: wrong order", i, id)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, stateFileName)); !os.IsNotExist(err) {
		t.Error("state file left after a complete export")
	}
}

func TestExportResume(t *testing.T) {
	full := t.TempDir()
	if err := testSession(&fakeServer{n: 250}).ExportChat(context.Background(), testDialog(), full, nil); err != nil {
		t.Fatal(err)
	}
	_, want := readMessages(t, full)

	dir := t.TempDir()
	// Count request + 2 slices succeed, then the network "fails".
	err := testSession(&fakeServer{n: 250, failAfter: 3}).ExportChat(context.Background(), testDialog(), dir, nil)
	if !errors.Is(err, errFakeNetwork) {
		t.Fatalf("expected interruption, got %v", err)
	}
	st, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if st.MessagesDone != 200 || st.LargestIDPlusOne != 201 {
		t.Fatalf("checkpoint at %d messages, next ID %d", st.MessagesDone, st.LargestIDPlusOne)
	}
	if err := testSession(&fakeServer{n: 250}).ExportChat(context.Background(), testDialog(), dir, st); err != nil {
		t.Fatal(err)
	}
	ids, got := readMessages(t, dir)
	if len(ids) != 250 {
		t.Fatalf("resumed export has %d messages", len(ids))
	}
	if string(got) != string(want) {
		t.Error("resumed export differs from an uninterrupted one")
	}
}
