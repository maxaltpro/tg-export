package tgclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/telegram/auth/qrlogin"
	"github.com/gotd/td/tg"
	"rsc.io/qr"
)

// Prompter asks the user for input.
type Prompter interface {
	Line(label string) (string, error)
	Secret(label string) (string, error)
	Writer() io.Writer
}

// LoginPhone authorizes with a phone number and a login code sent by
// Telegram (to the app on another device, or by SMS), followed by the 2FA
// password when the account has one.
func LoginPhone(ctx context.Context, client *telegram.Client, p Prompter, phone string) (*tg.User, error) {
	flow := auth.NewFlow(phoneAuth{p: p, phone: phone}, auth.SendCodeOptions{})
	if err := client.Auth().IfNecessary(ctx, flow); err != nil {
		return nil, err
	}
	return RequireAuth(ctx, client)
}

type phoneAuth struct {
	p     Prompter
	phone string
}

func (a phoneAuth) Phone(context.Context) (string, error) {
	if a.phone != "" {
		return a.phone, nil
	}
	phone, err := a.p.Line("Phone number (international format, e.g. +15551234567): ")
	if err != nil {
		return "", err
	}
	if phone == "" {
		return "", errors.New("phone number is required")
	}
	return phone, nil
}

func (a phoneAuth) Password(context.Context) (string, error) {
	return a.p.Secret("Two-step verification password: ")
}

func (a phoneAuth) Code(_ context.Context, sent *tg.AuthSentCode) (string, error) {
	where := "Telegram"
	switch sent.Type.(type) {
	case *tg.AuthSentCodeTypeApp:
		where = "the Telegram app on your other device"
	case *tg.AuthSentCodeTypeSMS, *tg.AuthSentCodeTypeSMSWord, *tg.AuthSentCodeTypeSMSPhrase:
		where = "SMS"
	case *tg.AuthSentCodeTypeCall, *tg.AuthSentCodeTypeFlashCall, *tg.AuthSentCodeTypeMissedCall:
		where = "a phone call"
	case *tg.AuthSentCodeTypeEmailCode:
		where = "email"
	case *tg.AuthSentCodeTypeFragmentSMS:
		where = "Fragment"
	}
	code, err := a.p.Line(fmt.Sprintf("Login code (sent via %s): ", where))
	if err != nil {
		return "", err
	}
	return strings.ReplaceAll(code, " ", ""), nil
}

func (phoneAuth) AcceptTermsOfService(context.Context, tg.HelpTermsOfService) error {
	return errors.New("this phone number is not registered; sign up with an official app first")
}

func (phoneAuth) SignUp(context.Context) (auth.UserInfo, error) {
	return auth.UserInfo{}, errors.New("this phone number is not registered; sign up with an official app first")
}

// LoginQR authorizes by showing a QR code that is scanned in the Telegram app
// (Settings → Devices → Link Desktop Device). The dispatcher must be the
// client's update handler.
func LoginQR(ctx context.Context, client *telegram.Client, d tg.UpdateDispatcher, apiID int, apiHash string, p Prompter) (*tg.User, error) {
	loggedIn := qrlogin.OnLoginToken(d)
	q := qrlogin.NewQR(client.API(), apiID, apiHash, qrlogin.Options{
		Migrate: client.MigrateTo,
		Password: func(context.Context) (string, error) {
			return p.Secret("Two-step verification password: ")
		},
	})
	_, err := q.Auth(ctx, loggedIn, func(_ context.Context, token qrlogin.Token) error {
		w := p.Writer()
		fmt.Fprintln(w, "Scan this QR code in Telegram: Settings → Devices → Link Desktop Device")
		if err := writeQR(w, token.URL()); err != nil {
			return err
		}
		fmt.Fprintf(w, "Waiting for confirmation (code expires at %s)…\n", token.Expires().Local().Format("15:04:05"))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return RequireAuth(ctx, client)
}

// writeQR renders a QR code with Unicode half blocks: two modules per
// character cell, dark on light with a quiet zone, readable on both dark and
// light terminal themes.
func writeQR(w io.Writer, text string) error {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return fmt.Errorf("encode QR code: %w", err)
	}
	const quiet = 2
	size := code.Size
	dark := func(x, y int) bool {
		if x < 0 || y < 0 || x >= size || y >= size {
			return false
		}
		return code.Black(x, y)
	}
	var b strings.Builder
	for y := -quiet; y < size+quiet; y += 2 {
		b.WriteString("\x1b[47;30m") // black on white
		for x := -quiet; x < size+quiet; x++ {
			top, bottom := dark(x, y), dark(x, y+1)
			switch {
			case top && bottom:
				b.WriteRune('█')
			case top:
				b.WriteRune('▀')
			case bottom:
				b.WriteRune('▄')
			default:
				b.WriteRune(' ')
			}
		}
		b.WriteString("\x1b[0m\n")
	}
	_, err = io.WriteString(w, b.String())
	return err
}
