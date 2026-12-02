package cli

import (
	"flag"
	"io"
	"reflect"
	"testing"
	"time"

	"maxalt.pro/tg-export/internal/export"
)

func TestParseInterspersed(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	out := fs.String("o", "", "")
	v := fs.Bool("v", false, "")
	args, err := parseInterspersed(fs, []string{"a", "-o", "dir", "b", "-v", "-", "--", "-c"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(args, []string{"a", "b", "-", "-c"}) || *out != "dir" || !*v {
		t.Errorf("args=%v o=%q v=%v", args, *out, *v)
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{"100": 100, "1K": 1024, "1.5M": 1572864, "2G": 2 << 30, "50MB": 50 << 20, "4MiB": 4 << 20} {
		if got, err := parseSize(in); err != nil || got != want {
			t.Errorf("parseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	if _, err := parseSize("lots"); err == nil {
		t.Error("expected error")
	}
}

func TestParseMedia(t *testing.T) {
	m, err := parseMedia("photos,voice,round")
	if err != nil || m != export.MediaPhoto|export.MediaVoice|export.MediaVideoMessage {
		t.Errorf("got %v, %v", m, err)
	}
	if m, _ := parseMedia("none"); m != 0 {
		t.Errorf("none = %v", m)
	}
	if _, err := parseMedia("holograms"); err == nil {
		t.Error("expected error")
	}
}

func TestParseDate(t *testing.T) {
	from, _ := parseDate("2024-03-01", false)
	till, _ := parseDate("2024-03-01", true)
	if till.Sub(from) != 24*time.Hour || from.Hour() != 0 {
		t.Errorf("from=%v till=%v", from, till)
	}
	if _, err := parseDate("01.03.2024", false); err == nil {
		t.Error("expected error")
	}
}

func TestParseKinds(t *testing.T) {
	k, err := parseKinds("channels,bot")
	if err != nil || len(k) != 3 {
		t.Errorf("got %v, %v", k, err)
	}
}
