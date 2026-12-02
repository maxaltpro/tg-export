package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"

	"maxalt.pro/tg-export/internal/tgclient"
)

// kindAliases maps --type values to dialog kinds.
var kindAliases = map[string][]tgclient.Kind{
	"personal":   {tgclient.KindPersonal, tgclient.KindSaved, tgclient.KindReplies, tgclient.KindVerifyCodes},
	"bot":        {tgclient.KindBot},
	"group":      {tgclient.KindPrivateGroup, tgclient.KindPrivateSupergroup, tgclient.KindPublicSupergroup},
	"supergroup": {tgclient.KindPrivateSupergroup, tgclient.KindPublicSupergroup},
	"channel":    {tgclient.KindPrivateChannel, tgclient.KindPublicChannel},
	"saved":      {tgclient.KindSaved},
}

func parseKinds(s string) (map[tgclient.Kind]bool, error) {
	if s == "" {
		return nil, nil
	}
	set := map[tgclient.Kind]bool{}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(strings.ToLower(part))
		part = strings.TrimSuffix(part, "s")
		if kinds, ok := kindAliases[part]; ok {
			for _, k := range kinds {
				set[k] = true
			}
			continue
		}
		found := false
		for _, kinds := range kindAliases {
			for _, k := range kinds {
				if string(k) == part || string(k) == part+"s" {
					set[k], found = true, true
				}
			}
		}
		if !found {
			return nil, fmt.Errorf("unknown chat type %q (use personal, bot, group, supergroup, channel, saved, or an export type name)", part)
		}
	}
	return set, nil
}

var chatsCommand = command{
	name:    "chats",
	summary: "List chats",
	usage: `
Usage: tg-export chats [--type TYPES] [--json]

Lists your chats, most recent first, as tab-separated lines:

  ID  TYPE  NAME  @USERNAME

ID is the chat ID used by "tg-export export" (and in exports); TYPE is the
export type (personal_chat, bot_chat, private_group, private_supergroup,
public_supergroup, private_channel, public_channel, saved_messages).
On a terminal, a header is printed and columns are aligned.

Flags:
  --type TYPES   comma-separated filter: personal, bot, group, supergroup,
                 channel, saved (or exact type names)
  --json         print a JSON array instead
`,
	flags: func(fs *flag.FlagSet) func(*env, []string) error {
		types := fs.String("type", "", "")
		asJSON := fs.Bool("json", false, "")
		return func(e *env, args []string) error {
			if len(args) > 0 {
				return usageError("unexpected argument %q", args[0])
			}
			filter, err := parseKinds(*types)
			if err != nil {
				return usageError("%v", err)
			}
			return connectAuthorized(e, func(ctx context.Context, client *telegram.Client, _ *tg.User) error {
				dialogs, err := tgclient.ListDialogs(ctx, client.API())
				if err != nil {
					return err
				}
				var list []tgclient.Dialog
				for _, d := range dialogs {
					if filter == nil || filter[d.Kind] {
						list = append(list, d)
					}
				}
				return printChats(e, list, *asJSON)
			})
		}
	},
}

func printChats(e *env, list []tgclient.Dialog, asJSON bool) error {
	out := e.ui.DataWriter()
	if asJSON {
		type item struct {
			ID       int64  `json:"id"`
			Peer     string `json:"peer"`
			Type     string `json:"type"`
			Name     string `json:"name"`
			Username string `json:"username,omitempty"`
			Date     int64  `json:"last_message_date,omitempty"`
		}
		items := make([]item, 0, len(list))
		for _, d := range list {
			it := item{ID: d.ID, Peer: d.Key(), Type: string(d.Kind), Name: d.Name, Username: d.Username}
			if !d.Date.IsZero() {
				it.Date = d.Date.Unix()
			}
			items = append(items, it)
		}
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(items)
	}
	clean := func(s string) string { return strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(s) }
	if e.ui.DataIsTerminal() {
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tTYPE\tNAME\tUSERNAME")
		for _, d := range list {
			fmt.Fprintf(tw, "%d\t%s\t%s\t%s\n", d.ID, d.Kind, clean(d.Name), at(d.Username))
		}
		return tw.Flush()
	}
	for _, d := range list {
		fmt.Fprintf(out, "%d\t%s\t%s\t%s\n", d.ID, d.Kind, clean(d.Name), at(d.Username))
	}
	return nil
}

func at(username string) string {
	if username == "" {
		return ""
	}
	return "@" + username
}
