// Package tgclient connects to Telegram over MTProto and implements the
// account-level operations of tg-export: authorization, listing dialogs and
// resolving chat selectors.
//
// Telegram does not offer OAuth or any other HTTP API for user accounts; the
// only way to read a user's message history is the MTProto API, the same
// protocol the official apps use. All traffic is encrypted by MTProto 2.0
// (AES-256-IGE with keys derived from a Diffie-Hellman exchanged
// authorization key, server identity pinned by RSA keys). tg-export
// additionally enables Perfect Forward Secrecy: traffic is encrypted with
// short-lived temporary keys bound to the permanent one.
package tgclient

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// Options configure the client.
type Options struct {
	APIID       int
	APIHash     string
	SessionPath string
	AppVersion  string

	// UpdateHandler receives updates; when nil, updates are disabled.
	UpdateHandler telegram.UpdateHandler

	// OnFloodWait is called before waiting out a FLOOD_WAIT error.
	OnFloodWait func(method string, wait time.Duration)

	// MaxFloodWait is the longest FLOOD_WAIT that is waited out
	// automatically; longer ones are returned as errors. Zero means 1 hour.
	MaxFloodWait time.Duration
}

// New creates a Telegram client. Call Run on it to connect.
func New(opts Options) *telegram.Client {
	maxWait := opts.MaxFloodWait
	if maxWait <= 0 {
		maxWait = time.Hour
	}
	return telegram.NewClient(opts.APIID, opts.APIHash, telegram.Options{
		SessionStorage: &session.FileStorage{Path: opts.SessionPath},
		UpdateHandler:  opts.UpdateHandler,
		NoUpdates:      opts.UpdateHandler == nil,
		EnablePFS:      true,
		Device: telegram.DeviceConfig{
			DeviceModel:    "tg-export",
			SystemVersion:  runtime.GOOS + "/" + runtime.GOARCH,
			AppVersion:     opts.AppVersion,
			SystemLangCode: "en",
			LangCode:       "en",
		},
		Middlewares: []telegram.Middleware{
			retryMiddleware{maxWait: maxWait, notify: opts.OnFloodWait},
		},
	})
}

// retryMiddleware waits out FLOOD_WAIT errors and retries transient server
// failures, so that long exports survive rate limiting.
type retryMiddleware struct {
	maxWait time.Duration
	notify  func(method string, wait time.Duration)
}

const (
	maxTransientRetries = 5
	transientBaseDelay  = time.Second
)

func (m retryMiddleware) Handle(next tg.Invoker) telegram.InvokeFunc {
	return func(ctx context.Context, input bin.Encoder, output bin.Decoder) error {
		transient := 0
		for {
			err := next.Invoke(ctx, input, output)
			if err == nil {
				return nil
			}
			var wait time.Duration
			if d, ok := floodWait(err); ok {
				if d > m.maxWait {
					return err
				}
				wait = d + time.Second
				if m.notify != nil {
					m.notify(methodName(input), wait)
				}
			} else if isTransient(err) && transient < maxTransientRetries {
				wait = transientBaseDelay << transient
				transient++
			} else {
				return err
			}
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
}

func floodWait(err error) (time.Duration, bool) {
	if d, ok := tgerr.AsFloodWait(err); ok {
		return d, true
	}
	if rpc, ok := tgerr.AsType(err, "FLOOD_PREMIUM_WAIT"); ok {
		return time.Duration(rpc.Argument) * time.Second, true
	}
	return 0, false
}

func isTransient(err error) bool {
	rpc, ok := tgerr.As(err)
	if !ok {
		return false
	}
	if rpc.Code >= 500 {
		return true
	}
	switch rpc.Type {
	case "RPC_CALL_FAIL", "RPC_MCGET_FAIL", "TIMEOUT", "MSG_WAIT_FAILED", "MSG_WAIT_TIMEOUT":
		return true
	}
	return false
}

// methodName returns a readable name of the request, unwrapping invokeWith*
// containers.
func methodName(input bin.Encoder) string {
	for {
		switch v := input.(type) {
		case *tg.InvokeWithTakeoutRequest:
			input = v.Query
			continue
		case *tg.InvokeWithMessagesRangeRequest:
			input = v.Query
			continue
		}
		break
	}
	name := fmt.Sprintf("%T", input)
	name = strings.TrimPrefix(name, "*tg.")
	return strings.TrimSuffix(name, "Request")
}

// ErrNotAuthorized means that the session is missing or revoked.
var ErrNotAuthorized = errors.New("not logged in (run: tg-export login)")

// RequireAuth checks that the client is authorized and returns the current
// user.
func RequireAuth(ctx context.Context, client *telegram.Client) (*tg.User, error) {
	status, err := client.Auth().Status(ctx)
	if err != nil {
		return nil, fmt.Errorf("check authorization: %w", err)
	}
	if !status.Authorized || status.User == nil {
		return nil, ErrNotAuthorized
	}
	return status.User, nil
}

// DisplayName returns "First Last" of a user, or a placeholder.
func DisplayName(u *tg.User) string {
	name := strings.TrimSpace(u.FirstName + " " + u.LastName)
	if name == "" {
		name = "Deleted Account"
	}
	return name
}
