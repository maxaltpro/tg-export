# tg-export guide

A command-line tool that exports Telegram chats **in exactly the format of
Telegram Desktop's JSON export** and converts exports into **self-contained
PDF documents**.

It is a single static binary with no runtime dependencies (fonts included).

```console
$ tg-export login
$ tg-export chats --type personal
123456789  personal_chat  Alice Smith  @alice
...
$ tg-export export 123456789 -o ~/backup/alice
/home/max/backup/alice
$ tg-export pdf ~/backup/alice
/home/max/backup/alice.pdf
```

## How it works

### Access to Telegram

Telegram offers no OAuth or HTTP API for user accounts (the Bot API cannot
read a user's chats). Like the official apps, tg-export talks **MTProto**,
Telegram's own protocol, through the pure-Go [gotd](https://github.com/gotd/td)
library. You log in once, with a login code (sent to your other Telegram
apps or by SMS) plus your two-step verification password if set, or by
scanning a QR code from the Telegram app.

Every MTProto client must identify itself with an **API ID and hash**.
Create your own at <https://my.telegram.org/apps> ("API development tools")
and pass them on first login. They are stored in the configuration
directory, or can be given as `$TG_API_ID` / `$TG_API_HASH`.

### Encryption

All traffic, including media downloads, is encrypted by MTProto 2.0:
AES-256-IGE with keys derived from an authorization key negotiated by
Diffie–Hellman, with the server identity verified against Telegram's
pinned RSA keys. tg-export also enables **Perfect Forward Secrecy**: data is
encrypted with temporary keys bound to the permanent one, so a leaked
session key cannot decrypt recorded traffic. Media is fetched from
Telegram's own data centers over the same protocol (CDN redirects are not
used).

The session (authorization key) and API credentials are stored with 0600
permissions in `~/.config/tg-export` (override with `--config` or
`$TG_EXPORT_CONFIG_DIR`). Anyone holding the session file can access your
account; `tg-export logout` terminates it. Active sessions are also listed
in Telegram under Settings → Devices.

### Long chats

Telegram Desktop doesn't export long chats instantly; it uses a dedicated
strategy that tg-export follows:

* **Takeout session.** Exports run inside a Telegram *takeout* session
  (`account.initTakeoutSession`), Telegram's mechanism for data exports, with
  relaxed rate limits. For security, Telegram may require confirming it: a
  message about a data export request arrives in your Telegram apps, and
  without confirmation the export is only allowed after a delay (typically
  24 hours). tg-export explains this and waits.
* **Slices.** History is requested in ascending slices of 100 messages,
  split into server-defined message ranges (`messages.getSplitRanges`,
  `invokeWithMessagesRange`), and media are downloaded in message order.
  A supergroup's history includes the basic group it was upgraded from.
* **Streaming.** Each slice is written to `result.json` as soon as its media
  are downloaded, so memory use doesn't grow with the chat size.
* **Rate limits.** `FLOOD_WAIT` responses are waited out automatically
  (shown as warnings), transient server errors are retried.

On top of that, tg-export **checkpoints after every slice**. If an export is
interrupted (Ctrl+C, network loss, reboot), continue it with
`tg-export export --resume DIR`: the partial `result.json` is truncated to the
last checkpoint, files downloaded after it are removed and fetched again, and
the result is identical to an uninterrupted export. The takeout session is
deliberately left open on interruption so resuming needs no new
confirmation; it is finished when the export completes.

### Export format

Each chat goes into its own directory, laid out exactly like Telegram
Desktop's *Export chat history → Machine-readable JSON*:

```
ChatExport_2026-12-01/
├── result.json
├── photos/photo_1@01-03-2024_10-00-00.jpg
├── files/report.pdf
├── video_files/  voice_messages/  round_video_messages/
├── stickers/     animations/      contacts/
```

`result.json` follows Telegram Desktop's writer exactly: same field names
and order, value formats, file naming and numbering, placeholder texts for
skipped files, even its indentation quirks. The serializer is a Go
reimplementation of Telegram Desktop's export code (message, media and
service action types of the current API layer, text entities, inline
buttons, reactions, custom emoji files); see Limitations for the few
differences.

Like Telegram Desktop, the export directory is the output directory itself
when it is empty, otherwise a new `ChatExport_YYYY-MM-DD` (or
`ChatExport_YYYY-MM-DD (N)`) subdirectory.

### PDF conversion

`tg-export pdf` turns an export (made by tg-export **or by Telegram
Desktop**, single-chat or full account export) into one PDF per chat:

* chat bubbles (your messages on the right in personal chats), sender
  names in Telegram's colors, date separators, service messages;
* formatting: bold, italic, code and code blocks, quotes, strikethrough,
  spoilers, clickable links and mentions;
* photos and stickers drawn inline, video previews, polls, locations
  (linked to OpenStreetMap), contacts, reactions, inline buttons;
* replies are clickable and jump to the quoted message;
* videos, voice messages, music and documents are **embedded as PDF
  attachments** (download icon next to each file, and the viewer's
  attachments panel), so the PDF alone preserves the whole chat;
* an outline (bookmarks) by year and month; searchable, copyable text.

The PDF is written as a stream: JPEGs and attachments are copied from disk
without being loaded into memory, and fonts are subset to the glyphs used. A
text-only chat of 100,000 messages (11,000 pages) converts in about 25
seconds using under 50 MB of memory.

Text uses the embedded Noto Sans fonts (Latin, Cyrillic, Greek), with Noto
symbol and monochrome emoji fonts as fallbacks. For other scripts (CJK,
Arabic, Hebrew, Indic…), add a TrueType font with `--font`, e.g.
`--font NotoSansSC-Regular.ttf`.

## Usage

```
tg-export login [--phone NUMBER | --qr] [--api-id ID --api-hash HASH]
tg-export logout
tg-export whoami
tg-export chats [--type personal,bot,group,supergroup,channel,saved] [--json]
tg-export export [flags] CHAT...
tg-export export --resume EXPORT_DIR...
tg-export pdf [flags] EXPORT_DIR...
```

`CHAT` is an ID from `tg-export chats`, `user123`/`chat123`/`channel123`,
`@username`, a `t.me` link, or `me` for Saved Messages; `-` reads chats from
stdin. Run `tg-export <command> -h` for all flags. The main ones:

| `export` flag | |
|---|---|
| `-o DIR` | output directory |
| `--media TYPES` | `photo,video,voice,round,sticker,gif,file`, `all` (default) or `none` |
| `--max-size SIZE` | skip larger files, e.g. `50M` |
| `--from DATE`, `--till DATE` | date range (`YYYY-MM-DD`, inclusive) |
| `--pdf` | also convert each export to PDF |
| `--no-takeout` | regular requests (no confirmation, stricter limits) |

| `pdf` flag | |
|---|---|
| `-o PATH` | output file, or directory for several chats |
| `--page a4\|letter` | page size |
| `--no-attachments`, `--max-attachment-size SIZE` | limit embedded media |
| `--font FILE` | extra fallback font (repeatable) |
| `--self ID` | your user ID, to right-align your messages in groups |

### Scripting

Data goes to **stdout**, one item per line (chat lists as tab-separated
fields, produced directories and files); messages, warnings and progress go
to **stderr**. Colors and the progress line appear only when stderr is a
terminal (and never with `NO_COLOR` set or `--color never`). Exit status is
0 on success, 1 on errors, 2 on usage errors, 130 when interrupted.

```sh
# Back up all personal chats and convert them to PDF
tg-export chats --type personal | tg-export export -o ~/backup --pdf -

# Export one month of a group without media
tg-export export @mygroup --media none --from 2024-03-01 --till 2024-03-31
```

## Building

Requires Go 1.25 or newer.

```sh
make            # vet, test, build bin/tg-export
make install    # copy to ~/.local/bin
make release    # static binaries for Linux, macOS and Windows in dist/
```

## Limitations

* Only the JSON export format is produced. Telegram Desktop's HTML format
  depends on its stylesheet, scripts and images, which are GPL-licensed and
  cannot be bundled in this MIT-licensed tool; the PDF converter covers the
  human-readable use case.
* Messages using Telegram's new *rich message* layout are exported with
  their plain text (Telegram Desktop writes a `rich_message` structure
  instead).
* The PDF renderer does not shape complex scripts (Arabic joining, Indic
  conjuncts) or right-to-left text, and draws emoji in monochrome.
* Unnamed documents get their extension from a built-in table of common
  MIME types; rare types end up as `.unknown`, where Telegram Desktop
  consults the operating system's full MIME database.
* Phone numbers are formatted with the country patterns Telegram provides;
  amounts of gifts use common currency conventions.

## License

MIT © 2026 Maxim Altoukhov <dev@maxalt.pro>. See [LICENSE](../LICENSE).
Bundled Noto fonts: SIL Open Font License 1.1.
