package chatpdf

import (
	"fmt"
	"strconv"
	"strings"
)

// serviceText describes a service message in English, in the spirit of the
// official apps.
func serviceText(m *Message) string {
	actor := strOr(m.Actor, "")
	if actor == "" {
		actor = "Someone"
	}
	f := m.Field
	members := func() string {
		var names []string
		for _, n := range m.Members {
			names = append(names, strOr(n, "Deleted Account"))
		}
		switch len(names) {
		case 0:
			return "nobody"
		case 1:
			return names[0]
		}
		return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	}
	quoted := func(s string) string { return "«" + s + "»" }
	seconds := func(key string) int { n, _ := strconv.Atoi(f(key)); return n }

	switch m.Action {
	case "create_group":
		return fmt.Sprintf("%s created the group %s", actor, quoted(m.Title))
	case "edit_group_title":
		return fmt.Sprintf("%s changed the group name to %s", actor, quoted(m.Title))
	case "edit_group_photo":
		return actor + " changed the group photo"
	case "delete_group_photo":
		return actor + " removed the group photo"
	case "invite_members":
		if len(m.Members) == 1 && strOr(m.Members[0], "") == actor {
			return actor + " joined the group"
		}
		return fmt.Sprintf("%s added %s", actor, members())
	case "remove_members":
		if len(m.Members) == 1 && strOr(m.Members[0], "") == actor {
			return actor + " left the group"
		}
		return fmt.Sprintf("%s removed %s", actor, members())
	case "join_group_by_link":
		return actor + " joined the group via invite link"
	case "join_group_by_request":
		return actor + " was accepted into the group"
	case "join_group_via_community":
		return actor + " joined the group via a community"
	case "create_channel":
		return fmt.Sprintf("Channel %s created", quoted(m.Title))
	case "migrate_to_supergroup":
		return "The group was upgraded to a supergroup"
	case "migrate_from_group":
		return fmt.Sprintf("Group %s was upgraded to a supergroup", quoted(m.Title))
	case "pin_message":
		return actor + " pinned a message"
	case "clear_history":
		return "History was cleared"
	case "score_in_game":
		return fmt.Sprintf("%s scored %s", actor, f("score"))
	case "send_payment":
		return fmt.Sprintf("Payment sent: %s %s", formatMinor(f("amount")), f("currency"))
	case "phone_call", "conference_call":
		kind := "Call"
		if m.Action == "conference_call" {
			kind = "Group call"
		}
		parts := []string{actor + " · " + kind}
		if d := seconds("duration_seconds"); d > 0 {
			parts = append(parts, formatDuration(d))
		}
		switch f("discard_reason") {
		case "missed":
			parts = append(parts, "missed")
		case "busy":
			parts = append(parts, "declined (busy)")
		}
		if f("is_missed") == "true" {
			parts = append(parts, "missed")
		}
		return strings.Join(parts, " · ")
	case "take_screenshot":
		return actor + " took a screenshot"
	case "allow_sending_messages", "attach_menu_bot_allowed", "web_app_bot_allowed":
		return "The bot was allowed to send messages" + suffix(" (", f("reason_domain")+f("reason_app_name"), ")")
	case "send_passport_values":
		return "Telegram Passport data was sent"
	case "joined_telegram":
		return actor + " joined Telegram"
	case "proximity_reached":
		return fmt.Sprintf("%s is now within %s m of %s", f("from"), f("distance"), f("to"))
	case "group_call":
		if d := seconds("duration"); d > 0 {
			return fmt.Sprintf("%s's voice chat ended (%s)", actor, formatDuration(d))
		}
		return actor + " started a voice chat"
	case "invite_to_group_call":
		return fmt.Sprintf("%s invited %s to the voice chat", actor, members())
	case "group_call_scheduled":
		return actor + " scheduled a voice chat"
	case "set_messages_ttl":
		if p := seconds("period"); p > 0 {
			return fmt.Sprintf("%s set messages to auto-delete after %s", actor, humanPeriod(p))
		}
		return actor + " disabled auto-delete"
	case "edit_chat_theme":
		if e := f("emoticon"); e != "" {
			return fmt.Sprintf("%s changed the chat theme to %s", actor, e)
		}
		return actor + " changed the chat theme"
	case "send_webview_data":
		return "Data sent: " + f("button_text")
	case "send_premium_gift":
		return fmt.Sprintf("%s sent a Telegram Premium gift for %s days%s", actor, f("days"), suffix(" (", f("cost"), ")"))
	case "send_stars_gift", "send_ton_gift":
		return fmt.Sprintf("%s sent a gift%s", actor, suffix(" (", f("cost"), ")"))
	case "send_star_gift":
		return fmt.Sprintf("%s sent a gift%s", actor, suffix(" worth ", f("stars"), " stars"))
	case "topic_created":
		return fmt.Sprintf("%s created the topic %s", actor, quoted(m.Title))
	case "topic_edit":
		if t := f("new_title"); t != "" {
			return fmt.Sprintf("%s renamed the topic to %s", actor, quoted(t))
		}
		return actor + " changed the topic icon"
	case "suggest_profile_photo":
		return actor + " suggested a profile photo"
	case "requested_peer":
		return actor + " shared a chat"
	case "gift_code_prize":
		return fmt.Sprintf("Gift code for %s days of Telegram Premium", f("days"))
	case "giveaway_launch":
		return "A giveaway was started"
	case "giveaway_results":
		return fmt.Sprintf("Giveaway finished: %s winners", f("winners"))
	case "set_chat_wallpaper", "set_same_chat_wallpaper":
		return actor + " set a new wallpaper"
	case "boost_apply":
		return fmt.Sprintf("%s boosted the group %s times", actor, f("boosts"))
	case "refunded_payment":
		return fmt.Sprintf("Refund: %s %s", formatMinor(f("amount")), f("currency"))
	case "stars_prize":
		return fmt.Sprintf("Giveaway prize: %s stars", f("stars"))
	case "suggest_birthday":
		return actor + " suggested a birthday"
	case "todo_completions":
		return actor + " updated the checklist"
	case "todo_append_tasks":
		return actor + " added tasks to the checklist"
	case "poll_append_answer":
		return fmt.Sprintf("%s added the option %s", actor, quoted(f("option")))
	case "poll_delete_answer":
		return fmt.Sprintf("%s removed the option %s", actor, quoted(f("option")))
	case "no_forwards_toggle":
		if f("new_value") == "true" {
			return actor + " restricted saving content"
		}
		return actor + " allowed saving content"
	}
	if text := f("information_text"); text != "" {
		return text
	}
	if m.Action == "" {
		return "Service message"
	}
	return actor + " · " + strings.ReplaceAll(m.Action, "_", " ")
}

func suffix(prefix, value, end string) string {
	if value == "" {
		return ""
	}
	return prefix + value + end
}

func formatMinor(amount string) string {
	n, err := strconv.ParseInt(amount, 10, 64)
	if err != nil {
		return amount
	}
	return fmt.Sprintf("%.2f", float64(n)/100)
}

func humanPeriod(sec int) string {
	switch {
	case sec%(7*86400) == 0 && sec >= 7*86400:
		return plural(sec/(7*86400), "week", "weeks")
	case sec%86400 == 0:
		return plural(sec/86400, "day", "days")
	case sec%3600 == 0:
		return plural(sec/3600, "hour", "hours")
	case sec%60 == 0:
		return plural(sec/60, "minute", "minutes")
	}
	return plural(sec, "second", "seconds")
}
