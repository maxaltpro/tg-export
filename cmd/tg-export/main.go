// Command tg-export exports Telegram chats in the format of Telegram Desktop
// and converts exports into self-contained PDF documents.
package main

import (
	"os"

	"maxalt.pro/tg-export/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:]))
}
