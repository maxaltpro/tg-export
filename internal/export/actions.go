package export

import (
	"strconv"
	"strings"

	"github.com/gotd/td/tg"
)

const nanosInGram = 1_000_000_000

func creditsFromTL(a tg.StarsAmountClass) creditsAmount {
	switch a := a.(type) {
	case *tg.StarsAmount:
		return creditsAmount{whole: a.Amount, nano: int64(a.Nanos)}
	case *tg.StarsTonAmount:
		return creditsAmount{whole: a.Amount / nanosInGram, nano: a.Amount % nanosInGram, ton: true}
	}
	return creditsAmount{}
}

type starGift struct {
	id      uint64
	stars   int64
	limited bool
}

func parseStarGift(g tg.StarGiftClass) starGift {
	switch g := g.(type) {
	case *tg.StarGift:
		return starGift{id: uint64(g.ID), stars: g.Stars, limited: g.Limited}
	case *tg.StarGiftUnique:
		return starGift{id: uint64(g.ID)}
	}
	return starGift{}
}

func pollAnswerText(a tg.PollAnswerClass) string {
	if pa, ok := a.(*tg.PollAnswer); ok {
		return pa.Text.Text
	}
	return ""
}

var secureValueTypeNames = map[uint32]string{
	tg.SecureValueTypePersonalDetailsTypeID:       "personal_details",
	tg.SecureValueTypePassportTypeID:              "passport",
	tg.SecureValueTypeDriverLicenseTypeID:         "driver_license",
	tg.SecureValueTypeIdentityCardTypeID:          "identity_card",
	tg.SecureValueTypeInternalPassportTypeID:      "internal_passport",
	tg.SecureValueTypeAddressTypeID:               "address_information",
	tg.SecureValueTypeUtilityBillTypeID:           "utility_bill",
	tg.SecureValueTypeBankStatementTypeID:         "bank_statement",
	tg.SecureValueTypeRentalAgreementTypeID:       "rental_agreement",
	tg.SecureValueTypePassportRegistrationTypeID:  "passport_registration",
	tg.SecureValueTypeTemporaryRegistrationTypeID: "temporary_registration",
	tg.SecureValueTypePhoneTypeID:                 "phone_number",
	tg.SecureValueTypeEmailTypeID:                 "email",
}

// parseAction converts a service action. It returns nil for actions that
// Telegram Desktop does not export (the message is then written as an
// ordinary empty message).
func (p *parser) parseAction(action tg.MessageActionClass, date int, peers Peers) *Action {
	w := func(f func(s *messageWriter)) *Action { return &Action{Write: f} }

	switch a := action.(type) {
	case *tg.MessageActionChatCreate:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("create_group")
			s.pushStr("title", a.Title)
			s.pushUserNames(a.Users, "members")
		})
	case *tg.MessageActionChatEditTitle:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("edit_group_title")
			s.pushStr("title", a.Title)
		})
	case *tg.MessageActionChatEditPhoto:
		photo := parsePhoto(a.Photo, p.nextPhotoPath(date))
		return &Action{Photo: photo, Write: func(s *messageWriter) {
			s.pushActor()
			s.pushAction("edit_group_photo")
			s.pushPhoto(&photo.Image)
			s.pushSpoiler(photo.Spoilered)
		}}
	case *tg.MessageActionChatDeletePhoto:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("delete_group_photo")
		})
	case *tg.MessageActionChatAddUser:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("invite_members")
			s.pushUserNames(a.Users, "members")
		})
	case *tg.MessageActionChatDeleteUser:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("remove_members")
			s.pushUserNames([]int64{a.UserID}, "members")
		})
	case *tg.MessageActionChatJoinedByLink:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("join_group_by_link")
			s.pushBare("inviter", s.userName(a.InviterID))
		})
	case *tg.MessageActionChannelCreate:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("create_channel")
			s.pushStr("title", a.Title)
		})
	case *tg.MessageActionChatMigrateTo:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("migrate_to_supergroup")
		})
	case *tg.MessageActionChannelMigrateFrom:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("migrate_from_group")
			s.pushStr("title", a.Title)
		})
	case *tg.MessageActionPinMessage:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("pin_message")
			s.pushReplyTo("message_id")
		})
	case *tg.MessageActionHistoryClear:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("clear_history")
		})
	case *tg.MessageActionGameScore:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("score_in_game")
			s.pushReplyTo("game_message_id")
			s.pushInt("score", int64(a.Score))
		})
	case *tg.MessageActionPaymentSent:
		return w(func(s *messageWriter) {
			s.pushAction("send_payment")
			s.pushInt("amount", a.TotalAmount)
			s.pushStr("currency", a.Currency)
			s.pushReplyTo("invoice_message_id")
			if a.RecurringUsed {
				s.pushStr("recurring", "used")
			} else if a.RecurringInit {
				s.pushStr("recurring", "init")
			}
		})
	case *tg.MessageActionPhoneCall:
		reason := ""
		switch a.Reason.(type) {
		case *tg.PhoneCallDiscardReasonBusy:
			reason = "busy"
		case *tg.PhoneCallDiscardReasonDisconnect:
			reason = "disconnect"
		case *tg.PhoneCallDiscardReasonHangup:
			reason = "hangup"
		case *tg.PhoneCallDiscardReasonMissed:
			reason = "missed"
		case *tg.PhoneCallDiscardReasonMigrateConferenceCall:
			reason = "migrate_conference_all"
		}
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("phone_call")
			if a.Duration != 0 {
				s.pushInt("duration_seconds", int64(a.Duration))
			}
			s.pushStr("discard_reason", reason)
		})
	case *tg.MessageActionConferenceCall:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("conference_call")
			if a.Duration != 0 {
				s.pushInt("duration_seconds", int64(a.Duration))
			}
			s.pushBool("is_active", a.Active && !a.Missed)
			s.pushBool("is_missed", a.Missed)
		})
	case *tg.MessageActionScreenshotTaken:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("take_screenshot")
		})
	case *tg.MessageActionCustomAction:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushStr("information_text", a.Message)
		})
	case *tg.MessageActionBotAllowed:
		var appID int64
		var appTitle string
		if app, ok := a.GetApp(); ok {
			if botApp, ok := app.(*tg.BotApp); ok {
				appID, appTitle = botApp.ID, botApp.Title
			}
		}
		return w(func(s *messageWriter) {
			switch {
			case a.AttachMenu:
				s.pushAction("attach_menu_bot_allowed")
			case a.FromRequest:
				s.pushAction("web_app_bot_allowed")
			case appID != 0:
				s.pushAction("allow_sending_messages")
				s.pushUint("reason_app_id", uint64(appID))
				s.pushStr("reason_app_name", appTitle)
			default:
				s.pushAction("allow_sending_messages")
				s.pushStr("reason_domain", a.Domain)
			}
		})
	case *tg.MessageActionSecureValuesSent:
		return w(func(s *messageWriter) {
			s.pushAction("send_passport_values")
			list := make([][]byte, 0, len(a.Types))
			for _, t := range a.Types {
				list = append(list, jsonString(secureValueTypeNames[t.TypeID()]))
			}
			s.pushBare("values", serializeArray(s.ctx, list))
		})
	case *tg.MessageActionContactSignUp:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("joined_telegram")
		})
	case *tg.MessageActionGeoProximityReached:
		from, to := peerFromTL(a.FromID), peerFromTL(a.ToID)
		return w(func(s *messageWriter) {
			s.pushAction("proximity_reached")
			if !from.IsZero() {
				s.pushBare("from", s.peerName(from))
				s.pushPeer("from_id", from)
			}
			if !to.IsZero() {
				s.pushBare("to", s.peerName(to))
				s.pushPeer("to_id", to)
			}
			s.pushInt("distance", int64(a.Distance))
		})
	case *tg.MessageActionGroupCall:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("group_call")
			if a.Duration != 0 {
				s.pushInt("duration", int64(a.Duration))
			}
		})
	case *tg.MessageActionInviteToGroupCall:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("invite_to_group_call")
			s.pushUserNames(a.Users, "members")
		})
	case *tg.MessageActionSetMessagesTTL:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("set_messages_ttl")
			s.pushInt("period", int64(a.Period))
		})
	case *tg.MessageActionGroupCallScheduled:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("group_call_scheduled")
			s.pushInt("schedule_date", int64(a.ScheduleDate))
		})
	case *tg.MessageActionSetChatTheme:
		emoji := ""
		if t, ok := a.Theme.(*tg.ChatTheme); ok {
			emoji = t.Emoticon
		}
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("edit_chat_theme")
			s.pushStr("emoticon", emoji)
		})
	case *tg.MessageActionChatJoinedByRequest:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("join_group_by_request")
		})
	case *tg.MessageActionChatJoinedViaCommunity:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("join_group_via_community")
			s.pushUint("community_id", uint64(a.CommunityID))
		})
	case *tg.MessageActionWebViewDataSent:
		return w(func(s *messageWriter) {
			s.pushAction("send_webview_data")
			s.pushStr("button_text", a.Text)
		})
	case *tg.MessageActionGiftPremium:
		cost := formatAmount(a.Amount, a.Currency)
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("send_premium_gift")
			s.pushStr("cost", cost)
			if a.Days != 0 {
				s.pushInt("days", int64(a.Days))
			}
		})
	case *tg.MessageActionTopicCreate:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("topic_created")
			s.pushStr("title", a.Title)
		})
	case *tg.MessageActionTopicEdit:
		icon, hasIcon := a.GetIconEmojiID()
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("topic_edit")
			s.pushStr("new_title", a.Title)
			if hasIcon {
				s.pushUint("new_icon_emoji_id", uint64(icon))
			}
		})
	case *tg.MessageActionSuggestProfilePhoto:
		photo := parsePhoto(a.Photo, p.nextPhotoPath(date))
		return &Action{Photo: photo, Write: func(s *messageWriter) {
			s.pushActor()
			s.pushAction("suggest_profile_photo")
			s.pushPhoto(&photo.Image)
			s.pushSpoiler(photo.Spoilered)
		}}
	case *tg.MessageActionRequestedPeer:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("requested_peer")
			s.pushInt("button_id", int64(a.ButtonID))
			values := make([][]byte, 0, len(a.Peers))
			for _, peer := range a.Peers {
				values = append(values, jsonUint(peerFromTL(peer).Value()))
			}
			// Written as an escaped string, as Telegram Desktop does.
			s.pushStr("peers", string(serializeArray(s.ctx, values)))
		})
	case *tg.MessageActionGiftCode:
		var boost PeerID
		if peer, ok := a.GetBoostPeer(); ok {
			boost = peerFromTL(peer)
		}
		return w(func(s *messageWriter) {
			s.pushAction("gift_code_prize")
			s.pushStr("gift_code", a.Slug)
			if !boost.IsZero() {
				s.pushPeer("boost_peer_id", boost)
			}
			s.pushInt("days", int64(a.Days))
			s.pushBool("unclaimed", a.Unclaimed)
			s.pushBool("via_giveaway", a.ViaGiveaway)
		})
	case *tg.MessageActionGiveawayLaunch:
		return w(func(s *messageWriter) { s.pushAction("giveaway_launch") })
	case *tg.MessageActionGiveawayResults:
		return w(func(s *messageWriter) {
			s.pushAction("giveaway_results")
			s.pushInt("winners", int64(a.WinnersCount))
			s.pushInt("unclaimed", int64(a.UnclaimedCount))
			s.pushBool("stars", a.Stars)
		})
	case *tg.MessageActionSetChatWallPaper:
		return w(func(s *messageWriter) {
			s.pushActor()
			if a.Same {
				s.pushAction("set_same_chat_wallpaper")
			} else {
				s.pushAction("set_chat_wallpaper")
			}
			s.pushReplyTo("message_id")
		})
	case *tg.MessageActionBoostApply:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("boost_apply")
			s.pushInt("boosts", int64(a.Boosts))
		})
	case *tg.MessageActionPaymentRefunded:
		peer := peerFromTL(a.Peer)
		return w(func(s *messageWriter) {
			s.pushAction("refunded_payment")
			s.pushInt("amount", a.TotalAmount)
			s.pushStr("currency", a.Currency)
			s.pushBare("peer_name", s.peerName(peer))
			s.pushPeer("peer_id", peer)
			s.pushStr("charge_id", a.Charge.ID)
		})
	case *tg.MessageActionGiftStars:
		return giftCredits(formatAmount(a.Amount, a.Currency), creditsAmount{whole: a.Stars})
	case *tg.MessageActionGiftTon:
		return giftCredits(formatAmount(a.Amount, a.Currency), creditsAmount{
			whole: a.CryptoAmount / nanosInGram, nano: a.CryptoAmount % nanosInGram, ton: true,
		})
	case *tg.MessageActionPrizeStars:
		peer := peerFromTL(a.BoostPeer)
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("stars_prize")
			s.pushPeer("boost_peer_id", peer)
			s.pushBare("boost_peer_name", s.peerName(peer))
			s.pushInt("stars", a.Stars)
			s.pushBool("is_unclaimed", a.Unclaimed)
			s.pushInt("giveaway_msg_id", int64(a.GiveawayMsgID))
			s.pushStr("transaction_id", a.TransactionID)
		})
	case *tg.MessageActionStarGift:
		gift := parseStarGift(a.Gift)
		var text []TextPart
		if m, ok := a.GetMessage(); ok {
			text = parseTextWithEntities(m)
		}
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("send_star_gift")
			s.pushUint("gift_id", gift.id)
			s.pushInt("stars", gift.stars)
			s.pushBool("is_limited", gift.limited)
			s.pushBool("is_anonymous", a.NameHidden)
			s.pushBare("gift_text", serializeText(s.ctx, text, false))
		})
	case *tg.MessageActionStarGiftUnique:
		gift := parseStarGift(a.Gift)
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("send_star_gift")
			s.pushUint("gift_id", gift.id)
			s.pushInt("stars", gift.stars)
			s.pushBool("is_limited", gift.limited)
			s.pushBool("is_anonymous", false)
			s.pushBare("gift_text", serializeText(s.ctx, nil, false))
		})
	case *tg.MessageActionStarGiftPurchaseOffer:
		gift := parseStarGift(a.Gift)
		price := creditsFromTL(a.Price)
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("star_gift_purchase_offer")
			s.pushUint("gift_id", gift.id)
			s.pushPrice(price)
			s.pushInt("expires", int64(a.ExpiresAt))
			s.pushBool("accepted", a.Accepted)
			s.pushBool("declined", a.Declined)
		})
	case *tg.MessageActionStarGiftPurchaseOfferDeclined:
		gift := parseStarGift(a.Gift)
		price := creditsFromTL(a.Price)
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("star_gift_purchase_offer_declined")
			s.pushUint("gift_id", gift.id)
			s.pushPrice(price)
			s.pushBool("expired", a.Expired)
		})
	case *tg.MessageActionPaidMessagesRefunded:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("paid_messages_refund")
			s.pushInt("messages_count", int64(a.Count))
			s.pushInt("stars_count", a.Stars)
		})
	case *tg.MessageActionPaidMessagesPrice:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("paid_messages_price_change")
			s.pushInt("price_stars", a.Stars)
			s.pushBool("is_broadcast_messages_allowed", a.BroadcastMessagesAllowed)
		})
	case *tg.MessageActionTodoCompletions:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("todo_completions")
			s.pushBare("completed", intList(a.Completed))
			s.pushBare("incompleted", intList(a.Incompleted))
		})
	case *tg.MessageActionTodoAppendTasks:
		items := parseTodoItems(a.List)
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("todo_append_tasks")
			s.pushBare("items", serializeArray(s.ctx, serializeTodoItems(s.ctx, items)))
		})
	case *tg.MessageActionPollAppendAnswer:
		option := pollAnswerText(a.Answer)
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("poll_append_answer")
			s.pushStr("option", option)
		})
	case *tg.MessageActionPollDeleteAnswer:
		option := pollAnswerText(a.Answer)
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("poll_delete_answer")
			s.pushStr("option", option)
		})
	case *tg.MessageActionSuggestedPostApproval:
		price := creditsFromTL(a.Price)
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("process_suggested_post")
			if a.Rejected {
				s.pushBare("rejected", []byte("true"))
				s.pushStr("comment", a.RejectComment)
			} else {
				s.pushPrice(price)
				s.pushInt("scheduled_date", int64(a.ScheduleDate))
			}
		})
	case *tg.MessageActionSuggestedPostSuccess:
		price := creditsFromTL(a.Price)
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("suggested_post_success")
			s.pushPrice(price)
		})
	case *tg.MessageActionSuggestedPostRefund:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("suggested_post_refund")
			s.pushBool("user_initiated", a.PayerInitiated)
		})
	case *tg.MessageActionSuggestBirthday:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("suggest_birthday")
			s.pushInt("day", int64(a.Birthday.Day))
			s.pushInt("month", int64(a.Birthday.Month))
			if a.Birthday.Year != 0 {
				s.pushInt("year", int64(a.Birthday.Year))
			}
		})
	case *tg.MessageActionNoForwardsToggle:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("no_forwards_toggle")
			s.pushBool("new_value", a.NewValue)
		})
	case *tg.MessageActionNoForwardsRequest:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("no_forwards_request")
			s.pushBool("expired", a.Expired)
			s.pushBool("new_value", a.NewValue)
		})
	case *tg.MessageActionNewCreatorPending:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("new_creator_pending")
			s.pushBare("new_creator", s.userName(a.NewCreatorID))
		})
	case *tg.MessageActionChangeCreator:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("change_creator")
			s.pushBare("new_creator", s.userName(a.NewCreatorID))
		})
	case *tg.MessageActionManagedBotCreated:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("managed_bot_created")
			s.pushBare("bot", s.userName(a.BotID))
		})
	case *tg.MessageActionGramTransfer:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("gram_transfer")
			s.pushInt("amount_whole", a.Amount/nanosInGram)
			s.pushInt("amount_nano", a.Amount%nanosInGram)
			s.pushStr("peer_address", a.PeerAddress)
			s.pushStr("transaction_id", a.TransactionID)
			s.pushBool("comment_encrypted", a.CommentEncrypted)
			if a.CommentEncrypted {
				s.pushStr("encrypted_comment_base64", a.Comment)
			} else {
				s.pushStr("comment", a.Comment)
			}
			if !s.msg.Out {
				s.pushStr("onramp_provider_name", "")
			}
		})
	case *tg.MessageActionWalletTonConnectRequest:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("ton_connect_request")
			s.pushInt("session_id", a.SessionID)
			s.pushInt("expires", int64(a.Expires))
			s.pushStr("topic", a.Topic)
			s.pushStr("trace_id", a.TraceID)
			s.pushBool("accepted", a.Accepted)
			s.pushBool("declined", a.Declined)
		})
	case *tg.MessageActionNoPaidMessagesTokenUsed:
		return w(func(s *messageWriter) {
			s.pushActor()
			s.pushAction("no_paid_messages_token_used")
		})
	}
	// Empty, *SentMe (never in user inboxes), community changes, and
	// unknown future actions.
	return nil
}

func giftCredits(cost string, amount creditsAmount) *Action {
	return &Action{Write: func(s *messageWriter) {
		s.pushActor()
		if amount.ton {
			s.pushAction("send_ton_gift")
		} else {
			s.pushAction("send_stars_gift")
		}
		s.pushStr("cost", cost)
		if !amount.isZero() {
			s.pushInt("amount_whole", amount.whole)
			s.pushInt("amount_nano", amount.nano)
		}
	}}
}

func intList(values []int) []byte {
	parts := make([]string, len(values))
	for i, v := range values {
		parts[i] = strconv.Itoa(v)
	}
	return []byte("[" + strings.Join(parts, ",") + "]")
}
