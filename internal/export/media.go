package export

import (
	"bytes"

	"github.com/gotd/td/tg"
)

// Serializers of media without downloadable files. Each returns a closure
// executed while the message is serialized.

func geoObject(ctx *jsonCtx, g geoPoint) []byte {
	return serializeObject(ctx, []kv{
		{"latitude", []byte(floatString(g.lat))},
		{"longitude", []byte(floatString(g.long))},
	})
}

func writeGeo(g geoPoint) func(*messageWriter) {
	return func(s *messageWriter) {
		if g.valid {
			s.pushBare("location_information", geoObject(s.ctx, g))
		} else {
			s.pushBare("location_information", []byte("null"))
		}
		s.pushTTL("live_location_period_seconds")
	}
}

func writeVenue(g geoPoint, title, address string) func(*messageWriter) {
	return func(s *messageWriter) {
		s.pushStr("place_name", title)
		s.pushStr("address", address)
		if g.valid {
			s.pushBare("location_information", geoObject(s.ctx, g))
		}
	}
}

func writeGame(g tg.Game, botID int64) func(*messageWriter) {
	return func(s *messageWriter) {
		s.pushStr("game_title", g.Title)
		s.pushStr("game_description", g.Description)
		if botID != 0 && g.ShortName != "" {
			if bot := s.peers.user(botID); bot.IsBot && bot.Username != "" {
				s.pushStr("game_link", s.domain+bot.Username+"?game="+g.ShortName)
			}
		}
	}
}

func writeInvoice(title, description string, amount int64, currency string, receipt int) func(*messageWriter) {
	return func(s *messageWriter) {
		var receiptValue []byte
		if receipt != 0 {
			receiptValue = jsonInt(int64(receipt))
		}
		// Telegram Desktop writes the object as an escaped string.
		s.pushStr("invoice_information", string(serializeObject(s.ctx, []kv{
			{"title", jsonString(title)},
			{"description", jsonString(description)},
			{"amount", jsonInt(amount)},
			{"currency", jsonString(currency)},
			{"receipt_message_id", receiptValue},
		})))
	}
}

func writePoll(m *tg.MessageMediaPoll) func(*messageWriter) {
	type answer struct {
		text   []TextPart
		option []byte
		votes  int
		chosen bool
	}
	question := parseTextWithEntities(m.Poll.Question)
	closed := m.Poll.Closed
	answers := make([]answer, 0, len(m.Poll.Answers))
	for _, a := range m.Poll.Answers {
		if pa, ok := a.(*tg.PollAnswer); ok {
			answers = append(answers, answer{text: parseTextWithEntities(pa.Text), option: pa.Option})
		} else {
			answers = append(answers, answer{})
		}
	}
	total, _ := m.Results.GetTotalVoters()
	for _, r := range m.Results.Results {
		for i := range answers {
			if answers[i].option != nil && bytes.Equal(answers[i].option, r.Option) {
				answers[i].votes = r.Voters
				if r.Chosen {
					answers[i].chosen = true
				}
				break
			}
		}
	}
	return func(s *messageWriter) {
		ctx := s.ctx
		ctx.push()
		list := make([][]byte, 0, len(answers))
		for _, a := range answers {
			ctx.push()
			list = append(list, serializeObject(ctx, []kv{
				{"text", serializeText(ctx, a.text, false)},
				{"voters", jsonInt(int64(a.votes))},
				{"chosen", jsonBool(a.chosen)},
			}))
			ctx.pop()
		}
		serialized := serializeArray(ctx, list)
		ctx.pop()
		s.pushBare("poll", serializeObject(ctx, []kv{
			{"question", serializeText(ctx, question, false)},
			{"closed", jsonBool(closed)},
			{"total_voters", jsonInt(int64(total))},
			{"answers", serialized},
		}))
	}
}

type todoItem struct {
	id   int
	text []TextPart
}

func parseTodoItems(items []tg.TodoItem) []todoItem {
	result := make([]todoItem, 0, len(items))
	for _, item := range items {
		result = append(result, todoItem{id: item.ID, text: parseTextWithEntities(item.Title)})
	}
	return result
}

func serializeTodoItems(ctx *jsonCtx, items []todoItem) [][]byte {
	list := make([][]byte, 0, len(items))
	for _, item := range items {
		ctx.push()
		list = append(list, serializeObject(ctx, []kv{
			{"text", serializeText(ctx, item.text, false)},
			{"id", jsonInt(int64(item.id))},
		}))
		ctx.pop()
	}
	return list
}

func writeTodo(todo tg.TodoList) func(*messageWriter) {
	title := parseTextWithEntities(todo.Title)
	items := parseTodoItems(todo.List)
	return func(s *messageWriter) {
		ctx := s.ctx
		ctx.push()
		serialized := serializeArray(ctx, serializeTodoItems(ctx, items))
		ctx.pop()
		s.pushBare("todo_list", serializeObject(ctx, []kv{
			{"title", serializeText(ctx, title, false)},
			{"others_can_append", jsonBool(todo.OthersCanAppend)},
			{"others_can_complete", jsonBool(todo.OthersCanComplete)},
			{"answers", serialized},
		}))
	}
}

func writeGiveaway(m *tg.MessageMediaGiveaway) func(*messageWriter) {
	return func(s *messageWriter) {
		ctx := s.ctx
		ctx.push()
		channels := make([][]byte, 0, len(m.Channels))
		for _, id := range m.Channels {
			channels = append(channels, jsonInt(id))
		}
		serializedChannels := serializeArray(ctx, channels)
		ctx.pop()

		ctx.push()
		countries := make([][]byte, 0, len(m.CountriesISO2))
		for _, c := range m.CountriesISO2 {
			countries = append(countries, jsonString(c))
		}
		serializedCountries := serializeArray(ctx, countries)
		ctx.pop()

		s.pushBare("giveaway_information", serializeObject(ctx, []kv{
			{"quantity", jsonInt(int64(m.Quantity))},
			{"months", jsonInt(int64(m.Months))},
			{"until_date", jsonDate(m.UntilDate)},
			{"channels", serializedChannels},
			{"countries", serializedCountries},
			{"additional_prize", jsonString(m.PrizeDescription)},
			{"stars", jsonInt(m.Stars)},
			{"is_only_new_subscribers", jsonBool(m.OnlyNewSubscribers)},
		}))
	}
}

func writeGiveawayResults(m *tg.MessageMediaGiveawayResults) func(*messageWriter) {
	return func(s *messageWriter) {
		ctx := s.ctx
		ctx.push()
		winners := make([][]byte, 0, len(m.Winners))
		for _, id := range m.Winners {
			winners = append(winners, jsonInt(id))
		}
		serialized := serializeArray(ctx, winners)
		ctx.pop()
		s.pushBare("giveaway_results", serializeObject(ctx, []kv{
			{"channel", jsonInt(m.ChannelID)},
			{"winners", serialized},
			{"additional_prize", jsonString(m.PrizeDescription)},
			{"until_date", jsonDate(m.UntilDate)},
			{"launch_message_id", jsonInt(int64(m.LaunchMsgID))},
			{"additional_peers_count", jsonInt(int64(m.AdditionalPeersCount))},
			{"winners_count", jsonInt(int64(m.WinnersCount))},
			{"unclaimed_count", jsonInt(int64(m.UnclaimedCount))},
			{"months", jsonInt(int64(m.Months))},
			{"stars", jsonInt(m.Stars)},
			{"is_refunded", jsonBool(m.Refunded)},
			{"is_only_new_subscribers", jsonBool(m.OnlyNewSubscribers)},
		}))
	}
}
