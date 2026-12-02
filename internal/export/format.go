package export

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gotd/td/tg"
)

// isoDate formats a Unix time like Qt's QDateTime::toString(Qt::ISODate) in
// local time, as Telegram Desktop does.
func isoDate(unix int) string {
	return time.Unix(int64(unix), 0).Format("2006-01-02T15:04:05")
}

// fileNameDatePart returns "@dd-MM-yyyy_HH-mm-ss" for auto-named files.
func fileNameDatePart(unix int) string {
	if unix == 0 {
		return ""
	}
	return "@" + time.Unix(int64(unix), 0).Format("02-01-2006_15-04-05")
}

// floatString formats like std::to_string(double) ("%f").
func floatString(v float64) string { return strconv.FormatFloat(v, 'f', 6, 64) }

// sanitizeFileName makes a user-provided file name safe to use on disk.
func sanitizeFileName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r < 32 || r == 127:
			b.WriteRune('_')
		case strings.ContainsRune(`/\:*?"<>|`, r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	s := strings.TrimRightFunc(strings.TrimSpace(b.String()), func(r rune) bool { return r == '.' || unicode.IsSpace(r) })
	switch s {
	case "", ".", "..":
		return "file"
	}
	return s
}

// mimeExtensions maps MIME types to the extension of their first glob
// pattern in the freedesktop.org shared MIME database (which Qt, and so
// Telegram Desktop, uses to name files without a file name).
var mimeExtensions = map[string]string{
	"video/mp4": ".mp4", "video/quicktime": ".qt", "video/x-matroska": ".mkv",
	"video/webm": ".webm", "video/x-msvideo": ".avi", "video/3gpp": ".3gp",
	"video/mpeg": ".mpeg", "video/ogg": ".ogv", "video/x-flv": ".flv",
	"audio/mpeg": ".mp3", "audio/mp3": ".mp3", "audio/ogg": ".oga",
	"audio/x-wav": ".wav", "audio/wav": ".wav", "audio/flac": ".flac",
	"audio/mp4": ".m4a", "audio/x-m4a": ".m4a", "audio/aac": ".aac",
	"audio/x-opus+ogg": ".opus", "audio/x-ms-wma": ".wma",
	"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif",
	"image/webp": ".webp", "image/bmp": ".bmp", "image/tiff": ".tif",
	"image/heic": ".heic", "image/svg+xml": ".svg", "image/x-icon": ".ico",
	"image/avif":      ".avif",
	"application/pdf": ".pdf", "application/zip": ".zip",
	"application/x-rar-compressed": ".rar", "application/vnd.rar": ".rar",
	"application/x-7z-compressed": ".7z", "application/gzip": ".gz",
	"application/x-gzip": ".gz", "application/x-tar": ".tar",
	"application/x-bzip2": ".bz2", "application/x-xz": ".xz",
	"application/msword": ".doc",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document": ".docx",
	"application/vnd.ms-excel": ".xls",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         ".xlsx",
	"application/vnd.ms-powerpoint":                                             ".ppz",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": ".pptx",
	"application/vnd.oasis.opendocument.text":                                   ".odt",
	"application/vnd.oasis.opendocument.spreadsheet":                            ".ods",
	"application/rtf": ".rtf", "application/epub+zip": ".epub",
	"application/x-fictionbook+xml": ".fb2", "application/json": ".json",
	"application/xml": ".xml", "application/vnd.android.package-archive": ".apk",
	"application/x-msdownload": ".exe", "application/x-ms-dos-executable": ".exe",
	"application/x-iso9660-image": ".iso", "application/x-apple-diskimage": ".dmg",
	"application/x-debian-package": ".deb", "application/javascript": ".js",
	"application/x-shellscript": ".sh", "application/sql": ".sql",
	"application/x-sqlite3": ".sqlite3", "application/vnd.sqlite3": ".sqlite3",
	"application/x-bittorrent": ".torrent", "application/x-tgsticker": ".tgs",
	"text/plain": ".txt", "text/html": ".html", "text/csv": ".csv",
	"text/markdown": ".md", "text/x-python": ".py", "text/x-csrc": ".c",
	"text/css": ".css", "text/xml": ".xml", "text/vcard": ".vcard",
	"text/x-vcard": ".vcard", "text/calendar": ".vcs",
	"font/ttf": ".ttf", "font/otf": ".otf", "application/x-font-ttf": ".ttf",
}

func mimeExtension(mime string) string {
	return mimeExtensions[strings.ToLower(strings.TrimSpace(mime))]
}

// formatPhone formats a phone number like Telegram Desktop, using the
// country patterns provided by the server (help.getCountriesList).
func formatPhone(phone string, countries []tg.HelpCountry) string {
	if phone == "" {
		return ""
	}
	if phone[0] == '0' {
		return phone
	}
	phone = strings.ReplaceAll(phone, " ", "")
	phone = strings.TrimPrefix(phone, "+")

	var (
		bestCode   *tg.HelpCountryCode
		bestLength int
	)
	for i := range countries {
		for j := range countries[i].CountryCodes {
			code := &countries[i].CountryCodes[j]
			if !strings.HasPrefix(phone, code.CountryCode) {
				continue
			}
			rest := phone[len(code.CountryCode):]
			prefixes := code.Prefixes
			if len(prefixes) == 0 {
				prefixes = []string{""}
			}
			for _, prefix := range prefixes {
				if len(code.CountryCode)+len(prefix) > bestLength && strings.HasPrefix(rest, prefix) {
					bestCode = code
					bestLength = len(code.CountryCode) + len(prefix)
				}
			}
		}
	}
	if bestCode == nil {
		return phone
	}
	part := phone[len(bestCode.CountryCode):]
	formatted := part
	maxMatched := 0
	for _, pattern := range bestCode.Patterns {
		var (
			result  strings.Builder
			pos     int
			failed  bool
			matched int
		)
		for _, c := range part {
			for pos < len(pattern) && pattern[pos] != 'X' && !isDigit(pattern[pos]) {
				result.WriteByte(pattern[pos])
				pos++
			}
			if pos >= len(pattern) || pattern[pos] == 'X' {
				pos++
				result.WriteRune(c)
			} else if byte(c) == pattern[pos] {
				matched++
				pos++
				result.WriteRune(c)
			} else {
				failed = true
				break
			}
		}
		if !failed && matched >= maxMatched {
			maxMatched = matched
			formatted = result.String()
		}
	}
	return "+" + bestCode.CountryCode + " " + formatted
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

type currencyRule struct {
	international string
	thousands     byte
	decimal       byte
	left          bool
	space         bool
	exponent      int
}

func rule(intl string, thousands, decimal byte, left, space bool, exponent int) currencyRule {
	return currencyRule{intl, thousands, decimal, left, space, exponent}
}

var defaultCurrencyRule = currencyRule{"", ',', '.', true, false, 2}

// currencyRules holds formatting conventions of currencies (CLDR data, as
// used by Telegram Desktop).
var currencyRules = map[string]currencyRule{
	"AED": rule("", ',', '.', true, true, 2), "ALL": rule("", '.', ',', false, false, 2),
	"AMD": rule("", ',', '.', false, true, 2), "ARS": rule("", '.', ',', true, true, 2),
	"AUD": rule("AU$", ',', '.', true, false, 2), "AZN": rule("", ' ', ',', false, true, 2),
	"BAM": rule("", '.', ',', false, true, 2), "BDT": rule("", ',', '.', true, true, 2),
	"BGN": rule("", ' ', ',', false, true, 2), "BHD": rule("", ',', '.', true, true, 3),
	"BND": rule("", '.', ',', true, false, 2), "BOB": rule("", '.', ',', true, true, 2),
	"BRL": rule("R$", '.', ',', true, true, 2), "BYN": rule("", ' ', ',', false, true, 2),
	"CAD": rule("CA$", ',', '.', true, false, 2), "CHF": rule("", '\'', '.', false, true, 2),
	"CLP": rule("", '.', ',', true, true, 0), "CNY": rule("CN¥", ',', '.', true, false, 2),
	"COP": rule("", '.', ',', true, true, 2), "CRC": rule("", '.', ',', true, false, 2),
	"CZK": rule("", ' ', ',', false, true, 2), "DKK": rule("", 0, ',', false, true, 2),
	"DZD": rule("", ',', '.', true, true, 2), "EGP": rule("", ',', '.', true, true, 2),
	"EUR": rule("€", ' ', ',', false, true, 2), "GBP": rule("£", ',', '.', true, false, 2),
	"GEL": rule("", ' ', ',', false, true, 2), "HKD": rule("HK$", ',', '.', true, false, 2),
	"HNL": rule("", ',', '.', true, true, 2), "HRK": rule("", '.', ',', false, true, 2),
	"HUF": rule("", ' ', ',', false, true, 2), "IDR": rule("", '.', ',', true, false, 2),
	"ILS": rule("₪", ',', '.', true, true, 2), "INR": rule("₹", ',', '.', true, false, 2),
	"IQD": rule("", ',', '.', true, true, 3), "IRR": rule("", ',', '/', false, true, 2),
	"ISK": rule("", '.', ',', false, true, 0), "JOD": rule("", ',', '.', true, false, 3),
	"JPY": rule("¥", ',', '.', true, false, 0), "KGS": rule("", ' ', '-', false, true, 2),
	"KRW": rule("₩", ',', '.', true, false, 0), "KZT": rule("", ' ', '-', true, false, 2),
	"LBP": rule("", ',', '.', true, true, 2), "LKR": rule("", ',', '.', true, true, 2),
	"MAD": rule("", ',', '.', true, true, 2), "MDL": rule("", ',', '.', false, true, 2),
	"MNT": rule("", ' ', ',', true, false, 2), "MVR": rule("", ',', '.', false, true, 2),
	"MXN": rule("MX$", ',', '.', true, false, 2), "NIO": rule("", ',', '.', true, true, 2),
	"NOK": rule("", ' ', ',', true, true, 2), "NZD": rule("NZ$", ',', '.', true, false, 2),
	"PAB": rule("", ',', '.', true, true, 2), "PEN": rule("", ',', '.', true, true, 2),
	"PLN": rule("", ' ', ',', false, true, 2), "PYG": rule("", '.', ',', true, true, 0),
	"QAR": rule("", ',', '.', true, true, 2), "RON": rule("", '.', ',', false, true, 2),
	"RSD": rule("", '.', ',', false, true, 2), "RUB": rule("", ' ', ',', false, true, 2),
	"SAR": rule("", ',', '.', true, true, 2), "SEK": rule("", '.', ',', false, true, 2),
	"SYP": rule("", ',', '.', true, true, 2), "THB": rule("฿", ',', '.', true, false, 2),
	"TJS": rule("", ' ', ';', false, true, 2), "TRY": rule("", '.', ',', false, true, 2),
	"TWD": rule("NT$", ',', '.', true, false, 2), "UAH": rule("", ' ', ',', false, false, 2),
	"UGX": rule("", ',', '.', true, false, 0), "USD": rule("$", ',', '.', true, false, 2),
	"UYU": rule("", '.', ',', true, true, 2), "UZS": rule("", ' ', ',', false, true, 2),
	"VEF": rule("", '.', ',', true, true, 2), "VND": rule("₫", '.', ',', false, true, 0),
	"YER": rule("", ',', '.', true, true, 2), "ZAR": rule("", ',', '.', true, true, 2),
}

func init() {
	// Currencies using the default rule.
	for _, c := range []string{"AFN", "DOP", "ETB", "GHS", "GTQ", "JMD", "KES", "MMK",
		"MOP", "MUR", "MYR", "MZN", "NGN", "NPR", "PHP", "PKR", "SGD", "TTD", "TZS"} {
		currencyRules[c] = defaultCurrencyRule
	}
}

// formatAmount formats an amount in the smallest currency units, like
// Telegram Desktop's FillAmountAndCurrency.
func formatAmount(amount int64, currency string) string {
	if currency == "XTR" {
		if amount < 0 {
			amount = -amount
		}
		return "⭐" + groupThousands(strconv.FormatInt(amount, 10), ',')
	}
	r, ok := currencyRules[currency]
	if !ok {
		r = defaultCurrencyRule
	}
	prefix := ""
	if amount < 0 {
		prefix = "−"
		amount = -amount
	}
	value := float64(amount) / math.Pow(10, float64(r.exponent))
	name := r.international
	if name == "" {
		name = currency
	}
	var b strings.Builder
	b.WriteString(prefix)
	if r.left {
		b.WriteString(name)
		if r.space {
			b.WriteByte(' ')
		}
	}
	number := strconv.FormatFloat(value, 'f', r.exponent, 64)
	intPart, frac, _ := strings.Cut(number, ".")
	b.WriteString(groupThousands(intPart, r.thousands))
	if frac != "" {
		b.WriteByte(r.decimal)
		b.WriteString(frac)
	}
	if !r.left {
		if r.space {
			b.WriteByte(' ')
		}
		b.WriteString(name)
	}
	return b.String()
}

func groupThousands(digits string, sep byte) string {
	if sep == 0 || len(digits) <= 3 {
		return digits
	}
	var b strings.Builder
	lead := len(digits) % 3
	if lead > 0 {
		b.WriteString(digits[:lead])
	}
	for i := lead; i < len(digits); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(sep)
		}
		b.WriteString(digits[i : i+3])
	}
	return b.String()
}

// debugString is used in error messages.
func debugString(v any) string { return fmt.Sprintf("%T", v) }
