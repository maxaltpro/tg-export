package tgclient

import (
	"context"
	"errors"
	"testing"

	"github.com/gotd/td/tg"
)

func TestResolveByID(t *testing.T) {
	var dialogs []Dialog
	for _, e := range []any{
		&tg.User{ID: 100, FirstName: "Alice"},
		&tg.User{ID: 7, FirstName: "Me", Self: true},
		&tg.Channel{ID: 100, Title: "Same ID channel", Broadcast: true},
		&tg.Chat{ID: 55, Title: "Group"},
		&tg.Channel{ID: 66, Title: "Super", Megagroup: true, Username: "super"},
	} {
		d, ok := DialogFromEntity(e)
		if !ok {
			t.Fatalf("unsupported %T", e)
		}
		dialogs = append(dialogs, d)
	}
	ctx := context.Background()
	cases := map[string]string{
		"user100":    "user100",
		"channel100": "channel100",
		"-100100":    "channel100",
		"55":         "chat55",
		"-55":        "chat55",
		"66":         "channel66",
		"me":         "user7",
	}
	for sel, want := range cases {
		d, err := Resolve(ctx, nil, sel, dialogs)
		if err != nil || d.Key() != want {
			t.Errorf("Resolve(%q) = %s, %v; want %s", sel, d.Key(), err, want)
		}
	}
	if _, err := Resolve(ctx, nil, "100", dialogs); !errors.Is(err, ErrAmbiguous) {
		t.Errorf("expected ambiguity error, got %v", err)
	}
	if d, _ := DialogFromEntity(dialogs[4].Entity); d.Kind != KindPublicSupergroup {
		t.Errorf("kind = %s", d.Kind)
	}
}

func TestUsernameOf(t *testing.T) {
	for in, want := range map[string]string{"@durov": "durov", "https://t.me/durov": "durov", "t.me/s/x?y": "s"} {
		if got := usernameOf(in); got != want {
			t.Errorf("usernameOf(%q) = %q, want %q", in, got, want)
		}
	}
}
