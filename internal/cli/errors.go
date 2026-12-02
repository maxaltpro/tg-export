package cli

import (
	"fmt"
	"strings"

	"github.com/gotd/td/tgerr"
)

// friendlyErrors maps Telegram RPC error types to explanations.
var friendlyErrors = map[string]string{
	"API_ID_INVALID":                      "Telegram rejected the API ID/hash; check them at https://my.telegram.org/apps and run: tg-export login --api-id ID --api-hash HASH",
	"API_ID_PUBLISHED_FLOOD":              "this API ID was published and is blocked by Telegram; create your own at https://my.telegram.org/apps",
	"PHONE_NUMBER_INVALID":                "invalid phone number; use the international format, e.g. +15551234567",
	"PHONE_NUMBER_BANNED":                 "this phone number is banned by Telegram",
	"PHONE_CODE_INVALID":                  "wrong login code",
	"PHONE_CODE_EXPIRED":                  "the login code expired; run tg-export login again",
	"PASSWORD_HASH_INVALID":               "wrong two-step verification password",
	"AUTH_KEY_UNREGISTERED":               "the session is no longer valid (logged out elsewhere?); run: tg-export login",
	"SESSION_REVOKED":                     "the session was terminated from another device; run: tg-export login",
	"USER_DEACTIVATED":                    "this account is deactivated",
	"TAKEOUT_INIT_DELAY":                  "Telegram delays data exports from new sessions; confirm the export in another Telegram app, or try later",
	"CHANNEL_PRIVATE":                     "no access to this channel",
	"CHAT_ADMIN_REQUIRED":                 "admin rights are required for this chat",
	"USERNAME_NOT_OCCUPIED":               "no such username",
	"USERNAME_INVALID":                    "invalid username",
	"FRESH_RESET_AUTHORISATION_FORBIDDEN": "this session is too new for this operation",
}

// humanize rewrites Telegram RPC errors into readable messages, keeping the
// original error code for reference.
func humanize(err error) error {
	rpc, ok := tgerr.As(err)
	if !ok {
		return err
	}
	if msg, ok := friendlyErrors[rpc.Type]; ok {
		return fmt.Errorf("%s (%s)", msg, rpc.Type)
	}
	if d, ok := tgerr.AsFloodWait(err); ok {
		return fmt.Errorf("Telegram rate limit: retry in %s (%s)", d, rpc.Type)
	}
	return fmt.Errorf("%s (Telegram error %d %s)", strings.TrimPrefix(contextOf(err), "callback: "), rpc.Code, rpc.Type)
}

// contextOf returns the error message without the RPC error suffix.
func contextOf(err error) string {
	msg := err.Error()
	if i := strings.Index(msg, ": rpcDoRequest"); i >= 0 {
		msg = msg[:i]
	} else if i := strings.Index(msg, ": rpc error"); i >= 0 {
		msg = msg[:i]
	}
	return msg
}
