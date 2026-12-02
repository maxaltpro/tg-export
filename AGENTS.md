# AGENTS.md

Guidance for anyone (human or AI agent) working on tg-export.

## Project requirements (from the author)

1. **Connect to Telegram from the CLI.** Telegram offers no OAuth for user
   accounts, and the Bot API can't read a user's chats. Use MTProto with the
   user's own API ID and hash. Supported logins: phone code + 2FA, or QR code.
2. **Select chats and export them in exactly Telegram Desktop's export
   format.** Telegram Desktop is FOSS (github.com/telegramdesktop/tdesktop)
   and is the reference, mainly `export_output_json.cpp`, `export_api_wrap.cpp`
   and `export_data_types.cpp`. Match field names, field order, value
   formats, file naming and numbering, placeholder texts and indentation
   quirks byte for byte.
3. **Convert exports into a self-contained PDF.** Media is embedded, and
   exports from both tg-export and Telegram Desktop are accepted.
4. **Encrypted downloads.** All traffic goes through MTProto 2.0 (AES-256-IGE,
   DH auth key, RSA-pinned servers), with PFS enabled. Don't use CDN
   redirects.
5. **Self-contained.** A single static binary (`CGO_ENABLED=0`) with no
   runtime dependencies. Assets such as fonts are embedded with `go:embed`.
   The language is Go.
6. **CLI style.** Simple and Unix-pipe friendly; not an interactive TUI.
   - Data goes to stdout (one item per line, TSV for tables); messages,
     warnings and progress go to stderr.
   - Colors are welcome but restrained, and only on a TTY. Respect
     `NO_COLOR` and `--color`.
   - Exit codes: 0 ok, 1 error, 2 usage, 130 interrupted.
7. **Long chats** are handled the way Telegram Desktop handles them:
   - a takeout session (`account.initTakeoutSession`);
   - `messages.getSplitRanges` + `invokeWithMessagesRange`;
   - ascending `getHistory` slices of 100;
   - history migrated from a basic group, with IDs shifted by −1e9.

   On top of that, tg-export streams output and checkpoints after every
   slice, so `--resume` produces output byte-identical to an uninterrupted
   export.
8. **Code quality.** Clean, organized, structured and optimized, with the
   architecture built around the two features (export and PDF).
9. **Author / license.** Maxim Altoukhov <dev@maxalt.pro>, MIT license.
   Domain-based identifiers use `maxalt.pro` (Go module
   `maxalt.pro/tg-export`; reverse-DNS IDs `pro.maxalt.tg-export`).

## Constraints that follow from these

- **No GPL code or assets.** That's why the HTML export format isn't
  produced (tdesktop's HTML/CSS/JS/images are GPL). The JSON writer is a
  clean reimplementation. Bundled fonts must be OFL or a similarly
  permissive license.
- Memory must not grow with the chat size, either when exporting or when
  generating a PDF. `internal/pdf` is a custom streaming PDF writer for this
  reason.
- Be gentle with Telegram's API. Wait out `FLOOD_WAIT`, don't hammer it with
  retries, and use read-only operations only.

## Layout

```
cmd/tg-export      entry point
internal/cli       commands, flags, user-facing errors
internal/ui        stdout/stderr output, colors, progress, tty prompts
internal/config    config dir, API credentials, session file
internal/tgclient  MTProto client, login, retries/flood waits, dialogs
internal/export    takeout session, history slices, media, JSON writer, resume
internal/pdf       streaming PDF writer (TTF subsetting, images, attachments)
internal/chatpdf   export reader + chat-to-PDF renderer
internal/assets    embedded Noto fonts
docs/guide.md      user documentation and design notes
```

## Working on it

- Use Go 1.25+. `make` runs vet, tests and the build; `make release`
  cross-compiles the binaries.
- Use only `gofmt` formatting. Add tests next to the code; JSON output
  changes need golden tests that match Telegram Desktop.
- **Status:** the export engine has been tested against a fake `tg.Invoker`
  and an invalid-credentials round trip. A live export against a real
  account has not been verified yet. Suspect these first: takeout
  init/confirmation, file downloads via `FileDC` inside takeout, and
  migrated supergroup history.
