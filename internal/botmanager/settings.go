package botmanager

import (
	"context"
	"fmt"
	"time"
	"unicode/utf8"

	"telego-bot-api/internal/converter"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"go.uber.org/zap"
)

// botsSetBotSettingsRequestTypeID is bots.setBotSettings#7cc0c0ca. The method came after
// MTProto layer 234 and gotd does not generate it yet, so the request is encoded by hand:
//
//	bots.setBotSettings#7cc0c0ca flags:# bot:flags.0?InputUser inline_mode:flags.1?Bool
//	  inline_placeholder:flags.2?string inline_geo:flags.3?Bool inline_feedback:flags.4?int
//	  nochats:flags.5?Bool chat_history:flags.6?Bool business:flags.7?Bool
//	  can_manage_bots:flags.8?Bool guestchat:flags.9?Bool guard:flags.10?Bool
//	  forum_view:flags.11?Bool forum_can_manage_topics:flags.12?Bool forum_sidebar:flags.13?Bool
//	  bot_to_bot_communication_mode:flags.14?Bool callback_mode:flags.15?string = User;
//
// The answer is the bot's own updated User.
const botsSetBotSettingsRequestTypeID = 0x7cc0c0ca

// botsSetBotSettingsRequest holds the settings to change; nil fields are left out of the
// request and stay unchanged. The bot field (flags.0) is only for a user editing a bot it
// owns, so it is never sent: a bot changes its own settings.
type botsSetBotSettingsRequest struct {
	InlineMode                *bool
	InlinePlaceholder         *string
	InlineGeo                 *bool
	InlineFeedback            *int
	Nochats                   *bool
	ChatHistory               *bool
	Business                  *bool
	CanManageBots             *bool
	Guestchat                 *bool
	Guard                     *bool
	ForumView                 *bool
	ForumCanManageTopics      *bool
	ForumSidebar              *bool
	BotToBotCommunicationMode *bool
	CallbackMode              *string
}

// TypeName names the request in logs and metrics (see mtprotoMethod).
func (r *botsSetBotSettingsRequest) TypeName() string { return "bots.setBotSettings" }

// TypeID returns the TL constructor ID of the request.
func (r *botsSetBotSettingsRequest) TypeID() uint32 { return botsSetBotSettingsRequestTypeID }

// Encode implements bin.Encoder. Fields follow the TL declaration order, which is also
// the order of their flag bits.
func (r *botsSetBotSettingsRequest) Encode(b *bin.Buffer) error {
	if r == nil {
		return fmt.Errorf("can't encode bots.setBotSettings#7cc0c0ca as nil")
	}
	type field struct {
		bit int
		set bool
		put func()
	}
	putBool := func(v *bool) func() { return func() { b.PutBool(*v) } }
	putString := func(v *string) func() { return func() { b.PutString(*v) } }
	fields := []field{
		{1, r.InlineMode != nil, putBool(r.InlineMode)},
		{2, r.InlinePlaceholder != nil, putString(r.InlinePlaceholder)},
		{3, r.InlineGeo != nil, putBool(r.InlineGeo)},
		{4, r.InlineFeedback != nil, func() { b.PutInt(*r.InlineFeedback) }},
		{5, r.Nochats != nil, putBool(r.Nochats)},
		{6, r.ChatHistory != nil, putBool(r.ChatHistory)},
		{7, r.Business != nil, putBool(r.Business)},
		{8, r.CanManageBots != nil, putBool(r.CanManageBots)},
		{9, r.Guestchat != nil, putBool(r.Guestchat)},
		{10, r.Guard != nil, putBool(r.Guard)},
		{11, r.ForumView != nil, putBool(r.ForumView)},
		{12, r.ForumCanManageTopics != nil, putBool(r.ForumCanManageTopics)},
		{13, r.ForumSidebar != nil, putBool(r.ForumSidebar)},
		{14, r.BotToBotCommunicationMode != nil, putBool(r.BotToBotCommunicationMode)},
		{15, r.CallbackMode != nil, putString(r.CallbackMode)},
	}

	var flags bin.Fields
	for _, f := range fields {
		if f.set {
			flags.Set(f.bit)
		}
	}
	b.PutID(botsSetBotSettingsRequestTypeID)
	if err := flags.Encode(b); err != nil {
		return fmt.Errorf("unable to encode bots.setBotSettings#7cc0c0ca: field flags: %w", err)
	}
	for _, f := range fields {
		if f.set {
			f.put()
		}
	}
	return nil
}

// botSettingsFromBotAPI maps setMySettings parameters to bots.setBotSettings like TDLib's
// setBotSettings does, rejecting the same invalid values.
func botSettingsFromBotAPI(req *converter.SetMySettingsRequest) (*botsSetBotSettingsRequest, error) {
	out := &botsSetBotSettingsRequest{
		InlineMode:                req.SupportsInlineQueries,
		InlinePlaceholder:         req.InlineQueryPlaceholder,
		InlineGeo:                 req.NeedsInlineQueryLocation,
		InlineFeedback:            req.InlineFeedbackShareDenominator,
		ChatHistory:               req.CanReadAllGroupMessages,
		Business:                  req.CanConnectToBusiness,
		CanManageBots:             req.CanManageBots,
		Guestchat:                 req.SupportsGuestQueries,
		Guard:                     req.SupportsJoinRequestQueries,
		ForumView:                 req.HasTopicsEnabled,
		ForumCanManageTopics:      req.AllowsUsersToCreateTopics,
		ForumSidebar:              req.HasTopicSidebar,
		BotToBotCommunicationMode: req.CanCommunicateWithBots,
	}
	if req.CanJoinGroups != nil {
		out.Nochats = converter.BoolPtr(!*req.CanJoinGroups)
	}
	if out.InlinePlaceholder != nil && !utf8.ValidString(*out.InlinePlaceholder) {
		return nil, fmt.Errorf("Strings must be encoded in UTF-8")
	}
	if out.InlineFeedback != nil {
		switch *out.InlineFeedback {
		case 0, 1, 10, 100, 1000:
		default:
			return nil, fmt.Errorf("Invalid share denominator specified")
		}
	}
	if req.CallbackQueryMode != nil {
		var mode string
		switch *req.CallbackQueryMode {
		case "default":
			mode = ""
		case "auto", "inline":
			mode = *req.CallbackQueryMode
		default:
			return nil, fmt.Errorf("Unsupported callback query mode specified")
		}
		out.CallbackMode = &mode
	}
	return out, nil
}

// SetMySettings changes the bot's own settings (setMySettings, Bot API 10.5), e.g. turns
// Secretary Mode on with can_connect_to_business. Settings that are not passed stay unchanged.
func (b *BotInstance) SetMySettings(ctx context.Context, req *converter.SetMySettingsRequest) (bool, error) {
	if *req == (converter.SetMySettingsRequest{}) {
		return true, nil // nothing to change, like TDLib
	}
	request, err := botSettingsFromBotAPI(req)
	if err != nil {
		return false, err
	}

	var result tg.UserBox
	if err := b.mtClient().Invoke(ctx, request, &result); err != nil {
		return false, err
	}

	// getMe serves a cached profile for selfProfileTTL, and callers check the new settings
	// through getMe right away, so the profile is replaced with the one Telegram returned.
	if u, ok := result.User.(*tg.User); ok && (u.ID == b.BotID() || b.BotID() == 0) {
		self := b.storeSelf(u)
		b.logger.Info("Bot settings changed",
			zap.Int64("bot_id", u.ID),
			zap.Bool("can_connect_to_business", *self.CanConnectToBusiness),
		)
	} else {
		b.mu.Lock()
		b.lastSelfRefresh = time.Time{}
		b.mu.Unlock()
	}
	return true, nil
}
