package export

import (
	"bytes"
	"strconv"
)

// The JSON serialization mirrors Telegram Desktop's hand-written writer
// byte for byte: one space of indentation per nesting level, keys with empty
// values are omitted, and nested values are indented by the nesting depth at
// the time they are produced (which is not always the depth they end up at;
// that quirk is reproduced too).

// jsonCtx tracks the current nesting depth.
type jsonCtx struct {
	depth int
}

func (c *jsonCtx) push() { c.depth++ }
func (c *jsonCtx) pop()  { c.depth-- }

// kv is a key with a serialized value; empty values are skipped.
type kv struct {
	key   string
	value []byte
}

func jsonString(s string) []byte {
	b := make([]byte, 0, len(s)+2)
	b = append(b, '"')
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch == '\n':
			b = append(b, '\\', 'n')
		case ch == '\r':
			b = append(b, '\\', 'r')
		case ch == '\t':
			b = append(b, '\\', 't')
		case ch == '"':
			b = append(b, '\\', '"')
		case ch == '\\':
			b = append(b, '\\', '\\')
		case ch < 32:
			const hex = "0123456789ABCDEF"
			b = append(b, '\\', 'u', '0', '0', '0'+(ch>>4), hex[ch&0x0F])
		case ch == 0xE2 && i+2 < len(s) && s[i+1] == 0x80 && s[i+2] == 0xA8:
			b = append(b, ` `...)
			i += 2
		case ch == 0xE2 && i+2 < len(s) && s[i+1] == 0x80 && s[i+2] == 0xA9:
			b = append(b, ` `...)
			i += 2
		default:
			b = append(b, ch)
		}
	}
	return append(b, '"')
}

func jsonDate(unix int) []byte    { return jsonString(isoDate(unix)) }
func jsonDateRaw(unix int) []byte { return jsonString(strconv.Itoa(unix)) }
func jsonInt(v int64) []byte      { return []byte(strconv.FormatInt(v, 10)) }
func jsonUint(v uint64) []byte    { return []byte(strconv.FormatUint(v, 10)) }

func jsonBool(v bool) []byte {
	if v {
		return []byte("true")
	}
	return []byte("false")
}

// stringAllowNull returns null for an empty string.
func stringAllowNull(s string) []byte {
	if s == "" {
		return []byte("null")
	}
	return jsonString(s)
}

func indentation(n int) []byte { return bytes.Repeat([]byte{' '}, n) }

// serializeObject writes an object whose closing brace is indented by the
// current depth and whose keys are indented one level deeper.
func serializeObject(ctx *jsonCtx, values []kv) []byte {
	indent := indentation(ctx.depth)
	next := append([]byte{'\n'}, indentation(ctx.depth+1)...)
	var b bytes.Buffer
	b.WriteByte('{')
	first := true
	for _, v := range values {
		if len(v.value) == 0 {
			continue
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		b.Write(next)
		b.Write(jsonString(v.key))
		b.WriteString(": ")
		b.Write(v.value)
	}
	b.WriteByte('\n')
	b.Write(indent)
	b.WriteByte('}')
	return b.Bytes()
}

// serializeArray writes an array (always multi-line, even when empty).
func serializeArray(ctx *jsonCtx, values [][]byte) []byte {
	indent := indentation(ctx.depth)
	next := append([]byte{'\n'}, indentation(ctx.depth+1)...)
	var b bytes.Buffer
	b.WriteByte('[')
	for i, v := range values {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(next)
		b.Write(v)
	}
	b.WriteByte('\n')
	b.Write(indent)
	b.WriteByte(']')
	return b.Bytes()
}

var textTypeNames = map[TextType]string{
	TextUnknown:     "unknown",
	TextMention:     "mention",
	TextHashtag:     "hashtag",
	TextBotCommand:  "bot_command",
	TextURL:         "link",
	TextEmail:       "email",
	TextBold:        "bold",
	TextItalic:      "italic",
	TextCode:        "code",
	TextPre:         "pre",
	TextPlain:       "plain",
	TextTextURL:     "text_link",
	TextMentionName: "mention_name",
	TextPhone:       "phone",
	TextCashtag:     "cashtag",
	TextUnderline:   "underline",
	TextStrike:      "strikethrough",
	TextBlockquote:  "blockquote",
	TextBankCard:    "bank_card",
	TextTonAddress:  "ton_address",
	TextSpoiler:     "spoiler",
	TextCustomEmoji: "custom_emoji",
}

// serializeText writes message text either as the mixed "text" value (a
// string, or an array of strings and entity objects) or, with toObjects, as
// the "text_entities" array of objects.
func serializeText(ctx *jsonCtx, parts []TextPart, toObjects bool) []byte {
	if len(parts) == 0 {
		if toObjects {
			return []byte("[]")
		}
		return jsonString("")
	}
	ctx.push()
	values := make([][]byte, 0, len(parts))
	for _, part := range parts {
		if part.Type == TextPlain && !toObjects {
			values = append(values, jsonString(part.Text))
			continue
		}
		additional := kv{key: "none"}
		switch part.Type {
		case TextMentionName:
			additional = kv{"user_id", []byte(part.Additional)}
		case TextCustomEmoji:
			additional = kv{"document_id", jsonString(part.Additional)}
		case TextPre:
			additional = kv{"language", jsonString(part.Additional)}
		case TextTextURL:
			additional = kv{"href", jsonString(part.Additional)}
		case TextBlockquote:
			additional = kv{"collapsed", jsonBool(part.Additional != "")}
		}
		values = append(values, serializeObject(ctx, []kv{
			{"type", jsonString(textTypeNames[part.Type])},
			{"text", jsonString(part.Text)},
			additional,
		}))
	}
	ctx.pop()
	if !toObjects && len(parts) == 1 && parts[0].Type == TextPlain {
		return values[0]
	}
	return serializeArray(ctx, values)
}
