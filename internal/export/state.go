package export

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Checkpointing: after every slice of messages, the exporter flushes
// result.json and records in a state file how far it got. Files downloaded
// since the last checkpoint are listed in an append-only log, so that on
// resume they can be removed (they will be downloaded again under the same
// names, keeping the export identical to an uninterrupted one).
//
// Both files live in the export directory and are removed when the export
// completes.

const (
	stateFileName    = ".tg-export-state.json"
	filesLogFileName = ".tg-export-files.log"
	stateVersion     = 1
)

// ErrNoState means the directory has no resumable export.
var ErrNoState = errors.New("no unfinished export in this directory")

// State is the checkpoint of an unfinished export.
type State struct {
	Version int `json:"version"`

	// Chat is the peer selector, e.g. "user123" or "channel123"; Username
	// is a fallback for public chats that are not among the dialogs.
	Chat     string `json:"chat"`
	Username string `json:"username,omitempty"`

	Media     MediaType `json:"media"`
	SizeLimit int64     `json:"size_limit"`
	From      int       `json:"from,omitempty"`
	Till      int       `json:"till,omitempty"`
	Takeout   bool      `json:"takeout"`
	TakeoutID int64     `json:"takeout_id,omitempty"`

	Counts           []int         `json:"counts"`
	SplitIndex       int           `json:"split_index"`
	LargestIDPlusOne int           `json:"largest_id_plus_one"`
	Counters         mediaCounters `json:"counters"`
	MessagesDone     int           `json:"messages_done"`

	ResultOffset   int64 `json:"result_offset"`
	HadItem        bool  `json:"had_item"`
	FilesLogOffset int64 `json:"files_log_offset"`

	// Emoji caches resolved custom emoji files: document ID → relative path,
	// or "" with EmojiSkip set.
	Emoji map[string]emojiState `json:"emoji,omitempty"`
}

type emojiState struct {
	Path string     `json:"path,omitempty"`
	Skip SkipReason `json:"skip,omitempty"`
}

// LoadState reads the checkpoint of an export directory.
func LoadState(dir string) (*State, error) {
	data, err := os.ReadFile(filepath.Join(dir, stateFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoState
	}
	if err != nil {
		return nil, err
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("parse export state: %w", err)
	}
	if st.Version != stateVersion {
		return nil, fmt.Errorf("export state version %d is not supported", st.Version)
	}
	return &st, nil
}

func saveState(dir string, st *State) error {
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, stateFileName+".tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, stateFileName))
}

func removeState(dir string) {
	_ = os.Remove(filepath.Join(dir, stateFileName))
	_ = os.Remove(filepath.Join(dir, filesLogFileName))
}

// filesLog is the append-only list of files created by the export.
type filesLog struct {
	f      *os.File
	offset int64
}

func openFilesLog(dir string, truncateTo int64) (*filesLog, error) {
	path := filepath.Join(dir, filesLogFileName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Truncate(truncateTo); err != nil {
		f.Close()
		return nil, err
	}
	if _, err := f.Seek(truncateTo, io.SeekStart); err != nil {
		f.Close()
		return nil, err
	}
	return &filesLog{f: f, offset: truncateTo}, nil
}

func (l *filesLog) add(relativePath string) error {
	n, err := l.f.WriteString(relativePath + "\n")
	l.offset += int64(n)
	return err
}

func (l *filesLog) sync() (int64, error) { return l.offset, l.f.Sync() }

func (l *filesLog) close() error { return l.f.Close() }

// rollbackFiles deletes files logged after offset (downloaded after the
// last checkpoint).
func rollbackFiles(dir string, offset int64) error {
	f, err := os.Open(filepath.Join(dir, filesLogFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		rel := strings.TrimSpace(sc.Text())
		if rel == "" || strings.Contains(rel, "..") {
			continue
		}
		if err := os.Remove(filepath.Join(dir, filepath.FromSlash(rel))); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return sc.Err()
}
