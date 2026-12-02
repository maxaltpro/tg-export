// Package assets embeds the fonts used to render PDFs, so that the binary
// is self-contained.
//
// The fonts are Noto fonts by Google and The Noto Project Authors, licensed
// under the SIL Open Font License 1.1 (see fonts/OFL.txt).
package assets

import (
	"embed"
)

//go:embed fonts/*.ttf fonts/OFL.txt
var fonts embed.FS

func mustRead(name string) []byte {
	b, err := fonts.ReadFile("fonts/" + name)
	if err != nil {
		panic(err)
	}
	return b
}

// Font files.
var (
	SansRegular    = func() []byte { return mustRead("NotoSans-Regular.ttf") }
	SansBold       = func() []byte { return mustRead("NotoSans-Bold.ttf") }
	SansItalic     = func() []byte { return mustRead("NotoSans-Italic.ttf") }
	SansBoldItalic = func() []byte { return mustRead("NotoSans-BoldItalic.ttf") }
	Mono           = func() []byte { return mustRead("NotoSansMono-Regular.ttf") }
	Symbols        = func() []byte { return mustRead("NotoSansSymbols-Regular.ttf") }
	Symbols2       = func() []byte { return mustRead("NotoSansSymbols2-Regular.ttf") }
	Emoji          = func() []byte { return mustRead("NotoEmoji-Regular.ttf") }
)

// FontLicense returns the license of the embedded fonts.
func FontLicense() string { return string(mustRead("OFL.txt")) }
