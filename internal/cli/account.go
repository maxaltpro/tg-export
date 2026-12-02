package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"

	"maxalt.pro/tg-export/internal/config"
	"maxalt.pro/tg-export/internal/tgclient"
	"maxalt.pro/tg-export/internal/ui"
)

// connect runs fn with a connected client. With dispatcher set, updates are
// enabled and routed to it.
func connect(e *env, dispatcher *tg.UpdateDispatcher, fn func(ctx context.Context, client *telegram.Client) error) error {
	creds, err := e.store.Credentials()
	if errors.Is(err, config.ErrNoCredentials) {
		return fmt.Errorf("%w (run: tg-export login)", err)
	}
	if err != nil {
		return err
	}
	if err := e.store.EnsureDir(); err != nil {
		return err
	}
	opts := tgclient.Options{
		APIID:       creds.APIID,
		APIHash:     creds.APIHash,
		SessionPath: e.store.SessionPath(),
		AppVersion:  Version,
		OnFloodWait: func(method string, wait time.Duration) {
			if wait >= 5*time.Second {
				e.ui.Warn("Telegram rate limit on %s: waiting %s", method, ui.FormatDuration(wait))
			} else {
				e.ui.Debug("rate limit on %s: waiting %s", method, wait)
			}
		},
	}
	if dispatcher != nil {
		opts.UpdateHandler = dispatcher
	}
	client := tgclient.New(opts)
	e.ui.Debug("connecting to Telegram (MTProto 2.0, PFS enabled)")
	return client.Run(e.ctx, func(ctx context.Context) error { return fn(ctx, client) })
}

// connectAuthorized runs fn with an authorized client.
func connectAuthorized(e *env, fn func(ctx context.Context, client *telegram.Client, self *tg.User) error) error {
	if !e.store.HasSession() {
		return tgclient.ErrNotAuthorized
	}
	return connect(e, nil, func(ctx context.Context, client *telegram.Client) error {
		self, err := tgclient.RequireAuth(ctx, client)
		if err != nil {
			return err
		}
		return fn(ctx, client, self)
	})
}

func describeUser(u *tg.User) string {
	s := tgclient.DisplayName(u)
	if u.Username != "" {
		s += " (@" + u.Username + ")"
	}
	return s
}

var loginCommand = command{
	name:    "login",
	summary: "Authorize your Telegram account",
	usage: `
Usage: tg-export login [--phone NUMBER | --qr] [--api-id ID --api-hash HASH]

Authorizes tg-export to access your Telegram account and stores the session
in the configuration directory (file permissions 0600).

Telegram requires every API client to identify itself with an API ID and
hash. Create yours at https://my.telegram.org/apps ("API development tools")
and pass them once with --api-id/--api-hash (or $TG_API_ID/$TG_API_HASH);
they are saved in the configuration directory.

Flags:
  --phone NUMBER    phone number in international format (prompted if omitted)
  --qr              log in by scanning a QR code with the Telegram app
                    (Settings → Devices → Link Desktop Device)
  --api-id ID       API ID from my.telegram.org
  --api-hash HASH   API hash from my.telegram.org
`,
	flags: func(fs *flag.FlagSet) func(*env, []string) error {
		phone := fs.String("phone", "", "")
		qr := fs.Bool("qr", false, "")
		apiID := fs.Int("api-id", 0, "")
		apiHash := fs.String("api-hash", "", "")
		return func(e *env, args []string) error {
			if len(args) > 0 {
				return usageError("unexpected argument %q", args[0])
			}
			if *qr && *phone != "" {
				return usageError("--qr and --phone are mutually exclusive")
			}
			p := e.ui.NewPrompter()
			defer p.Close()
			if err := ensureCredentials(e, p, *apiID, *apiHash); err != nil {
				return err
			}
			var dispatcher *tg.UpdateDispatcher
			if *qr {
				d := tg.NewUpdateDispatcher()
				dispatcher = &d
			}
			return connect(e, dispatcher, func(ctx context.Context, client *telegram.Client) error {
				if self, err := tgclient.RequireAuth(ctx, client); err == nil {
					e.ui.Success("already logged in as %s", describeUser(self))
					return nil
				}
				var (
					self *tg.User
					err  error
				)
				if *qr {
					creds, _ := e.store.Credentials()
					self, err = tgclient.LoginQR(ctx, client, *dispatcher, creds.APIID, creds.APIHash, p)
				} else {
					self, err = tgclient.LoginPhone(ctx, client, p, *phone)
				}
				if err != nil {
					return fmt.Errorf("login failed: %w", err)
				}
				e.ui.Success("logged in as %s", describeUser(self))
				return nil
			})
		}
	},
}

func ensureCredentials(e *env, p *ui.Prompter, id int, hash string) error {
	cfg, err := e.store.Load()
	if err != nil {
		return err
	}
	changed := false
	if id != 0 {
		cfg.APIID, changed = id, true
	}
	if hash != "" {
		cfg.APIHash, changed = strings.TrimSpace(hash), true
	}
	if _, err := e.store.Credentials(); err == nil && !changed {
		return nil
	}
	if cfg.APIID == 0 || cfg.APIHash == "" {
		e.ui.Info("Telegram API credentials are needed (one time).")
		e.ui.Info("Create them at %s → API development tools.", e.ui.Accent("https://my.telegram.org/apps"))
	}
	if cfg.APIID == 0 {
		v, err := p.Line("API ID: ")
		if err != nil {
			return err
		}
		if cfg.APIID, err = strconv.Atoi(strings.TrimSpace(v)); err != nil || cfg.APIID <= 0 {
			return fmt.Errorf("invalid API ID %q", v)
		}
		changed = true
	}
	if cfg.APIHash == "" {
		v, err := p.Line("API hash: ")
		if err != nil {
			return err
		}
		if cfg.APIHash = strings.TrimSpace(v); len(cfg.APIHash) != 32 {
			return fmt.Errorf("invalid API hash (expected 32 hexadecimal characters)")
		}
		changed = true
	}
	if changed {
		if err := e.store.Save(cfg); err != nil {
			return err
		}
		e.ui.Debug("saved API credentials to %s", e.store.Dir)
	}
	return nil
}

var logoutCommand = command{
	name:    "logout",
	summary: "Log out",
	usage: `
Usage: tg-export logout

Terminates the session on Telegram's side and deletes the local session file.
API credentials are kept.
`,
	flags: func(fs *flag.FlagSet) func(*env, []string) error {
		return func(e *env, args []string) error {
			if len(args) > 0 {
				return usageError("unexpected argument %q", args[0])
			}
			if !e.store.HasSession() {
				e.ui.Info("not logged in")
				return nil
			}
			err := connect(e, nil, func(ctx context.Context, client *telegram.Client) error {
				_, err := client.API().AuthLogOut(ctx)
				return err
			})
			if err != nil {
				e.ui.Warn("could not terminate the session on the server: %v", err)
			}
			if err := e.store.RemoveSession(); err != nil {
				return err
			}
			e.ui.Success("logged out")
			return nil
		}
	},
}

var whoamiCommand = command{
	name:    "whoami",
	summary: "Show the logged in account",
	usage: `
Usage: tg-export whoami

Prints the logged in account as tab-separated fields: ID, name, username,
phone number.
`,
	flags: func(fs *flag.FlagSet) func(*env, []string) error {
		return func(e *env, args []string) error {
			return connectAuthorized(e, func(_ context.Context, _ *telegram.Client, self *tg.User) error {
				username := ""
				if self.Username != "" {
					username = "@" + self.Username
				}
				phone := ""
				if self.Phone != "" {
					phone = "+" + self.Phone
				}
				e.ui.Data("%d\t%s\t%s\t%s", self.ID, tgclient.DisplayName(self), username, phone)
				return nil
			})
		}
	},
}

var versionCommand = command{
	name:    "version",
	summary: "Show version information",
	usage: `
Usage: tg-export version
`,
	flags: func(fs *flag.FlagSet) func(*env, []string) error {
		return func(e *env, args []string) error {
			e.ui.Data("tg-export %s", Version)
			e.ui.Data("Copyright (c) 2026 Maxim Altoukhov <dev@maxalt.pro>, MIT License")
			e.ui.Data("Bundled fonts: Noto (SIL Open Font License 1.1)")
			return nil
		}
	},
}
