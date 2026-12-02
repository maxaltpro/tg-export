package export

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
)

// chatWriter streams a single-chat result.json, in the layout Telegram
// Desktop produces for "Export chat history":
//
//	{
//	 "name": "…",
//	 "type": "personal_chat",
//	 "id": 123,
//	 "messages": [
//	  { … },
//	  …
//	 ]
//	}
//
// The file is written incrementally; Offset reports how many bytes are
// durably written, so an interrupted export can truncate the file to the
// last checkpoint and continue.
type chatWriter struct {
	f       *os.File
	w       *bufio.Writer
	offset  int64
	hadItem bool // whether the messages array already has an item
	domain  string
}

const resultFileName = "result.json"

// createChatWriter starts a new result.json.
func createChatWriter(path string, info *DialogInfo, domain string) (*chatWriter, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	cw := &chatWriter{f: f, w: bufio.NewWriterSize(f, 1<<20), domain: domain}
	if err := cw.write(dialogHeader(info)); err != nil {
		f.Close()
		return nil, err
	}
	return cw, nil
}

// resumeChatWriter reopens result.json, truncating it to offset.
func resumeChatWriter(path string, offset int64, hadItem bool, domain string) (*chatWriter, error) {
	f, err := os.OpenFile(path, os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if st.Size() < offset {
		f.Close()
		return nil, fmt.Errorf("%s is shorter than the checkpoint (%d < %d bytes)", path, st.Size(), offset)
	}
	if err := f.Truncate(offset); err != nil {
		f.Close()
		return nil, err
	}
	if _, err := f.Seek(offset, 0); err != nil {
		f.Close()
		return nil, err
	}
	return &chatWriter{f: f, w: bufio.NewWriterSize(f, 1<<20), offset: offset, hadItem: hadItem, domain: domain}, nil
}

func dialogHeader(info *DialogInfo) []byte {
	var b []byte
	b = append(b, '{')
	itemStart := func(first bool, key string) {
		if !first {
			b = append(b, ',')
		}
		b = append(b, '\n', ' ')
		b = append(b, jsonString(key)...)
		b = append(b, ':', ' ')
	}
	first := true
	switch info.Kind {
	case "saved_messages", "replies", "verification_codes":
	default:
		itemStart(first, "name")
		b = append(b, stringAllowNull(info.Name)...)
		first = false
	}
	itemStart(first, "type")
	b = append(b, stringAllowNull(info.Kind)...)
	itemStart(false, "id")
	b = append(b, strconv.FormatInt(info.PeerID.ID, 10)...)
	itemStart(false, "messages")
	b = append(b, '[')
	return b
}

func (cw *chatWriter) write(b []byte) error {
	n, err := cw.w.Write(b)
	cw.offset += int64(n)
	return err
}

// writeMessages appends serialized messages.
func (cw *chatWriter) writeMessages(list []Message, peers Peers) error {
	ctx := &jsonCtx{depth: 2}
	for i := range list {
		var prefix []byte
		if cw.hadItem {
			prefix = []byte(",\n  ")
		} else {
			prefix = []byte("\n  ")
		}
		cw.hadItem = true
		if err := cw.write(prefix); err != nil {
			return err
		}
		if err := cw.write(serializeMessage(ctx, &list[i], peers, cw.domain)); err != nil {
			return err
		}
	}
	return nil
}

// sync flushes buffered data to disk and returns the durable offset.
func (cw *chatWriter) sync() (int64, error) {
	if err := cw.w.Flush(); err != nil {
		return 0, err
	}
	if err := cw.f.Sync(); err != nil {
		return 0, err
	}
	return cw.offset, nil
}

// finish closes the JSON document and the file.
func (cw *chatWriter) finish() error {
	if err := cw.write([]byte("\n ]\n}")); err != nil {
		cw.f.Close()
		return err
	}
	if _, err := cw.sync(); err != nil {
		cw.f.Close()
		return err
	}
	return cw.f.Close()
}

// close closes the file without finishing the document.
func (cw *chatWriter) close() error {
	flushErr := cw.w.Flush()
	closeErr := cw.f.Close()
	if flushErr != nil {
		return flushErr
	}
	return closeErr
}
