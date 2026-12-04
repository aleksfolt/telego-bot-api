package botmanager

import (
	"context"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/stretchr/testify/require"
	"telego-bot-api/internal/converter"
)

// settingsTestBot records the wire bytes of every bots.setBotSettings call and answers
// with reply.
func settingsTestBot(t *testing.T, reply *tg.User) (*BotInstance, *[][]byte) {
	var sent [][]byte
	b := mediaTestBot(func(ctx context.Context, input bin.Encoder, output bin.Decoder) error {
		req, ok := input.(*botsSetBotSettingsRequest)
		require.True(t, ok, "unexpected request %T", input)
		var wire bin.Buffer
		require.NoError(t, req.Encode(&wire))
		sent = append(sent, wire.Buf)
		output.(*tg.UserBox).User = reply
		return nil
	})
	return b, &sent
}

func TestSetMySettingsEnablesSecretaryMode(t *testing.T) {
	reply := &tg.User{ID: 1, FirstName: "Mirror", Username: "mirror_bot"}
	reply.SetBot(true)
	reply.SetBotBusiness(true)
	b, sent := settingsTestBot(t, reply)

	// A profile fetched moments ago, before Secretary Mode was turned on.
	require.Nil(t, b.GetMe().CanConnectToBusiness)
	b.lastSelfRefresh = time.Now()

	ok, err := b.SetMySettings(context.Background(), &converter.SetMySettingsRequest{
		CanConnectToBusiness: converter.BoolPtr(true),
	})
	require.NoError(t, err)
	require.True(t, ok)

	var want bin.Buffer
	want.PutID(0x7cc0c0ca)
	want.PutUint32(1 << 7) // business:flags.7?Bool, and no bot:flags.0 for the bot itself
	want.PutBool(true)
	require.Equal(t, [][]byte{want.Buf}, *sent)

	// getMe is answered from the cache right after; it must already show the new setting.
	me := b.GetOrRefreshMe(context.Background())
	require.NotNil(t, me.CanConnectToBusiness)
	require.True(t, *me.CanConnectToBusiness)
	require.Equal(t, "mirror_bot", me.Username)
}

func TestSetMySettingsMapsEveryParameter(t *testing.T) {
	b, sent := settingsTestBot(t, &tg.User{ID: 1})
	yes, no := converter.BoolPtr(true), converter.BoolPtr(false)
	placeholder, mode, feedback := "Search…", "default", 100

	_, err := b.SetMySettings(context.Background(), &converter.SetMySettingsRequest{
		SupportsInlineQueries:          yes,
		InlineQueryPlaceholder:         &placeholder,
		NeedsInlineQueryLocation:       no,
		InlineFeedbackShareDenominator: &feedback,
		CanJoinGroups:                  no, // nochats is the inverse
		CanReadAllGroupMessages:        yes,
		CanConnectToBusiness:           no,
		CanManageBots:                  yes,
		SupportsGuestQueries:           no,
		SupportsJoinRequestQueries:     yes,
		HasTopicsEnabled:               no,
		AllowsUsersToCreateTopics:      yes,
		HasTopicSidebar:                no,
		CanCommunicateWithBots:         yes,
		CallbackQueryMode:              &mode,
	})
	require.NoError(t, err)

	var want bin.Buffer
	want.PutID(0x7cc0c0ca)
	want.PutUint32(0xfffe) // flags 1..15
	want.PutBool(true)     // inline_mode
	want.PutString(placeholder)
	want.PutBool(false) // inline_geo
	want.PutInt(100)    // inline_feedback
	want.PutBool(true)  // nochats
	want.PutBool(true)  // chat_history
	want.PutBool(false) // business
	want.PutBool(true)  // can_manage_bots
	want.PutBool(false) // guestchat
	want.PutBool(true)  // guard
	want.PutBool(false) // forum_view
	want.PutBool(true)  // forum_can_manage_topics
	want.PutBool(false) // forum_sidebar
	want.PutBool(true)  // bot_to_bot_communication_mode
	want.PutString("")  // callback_mode "default"
	require.Equal(t, [][]byte{want.Buf}, *sent)
}

func TestSetMySettingsSendsOnlyPassedSettings(t *testing.T) {
	b, sent := settingsTestBot(t, &tg.User{ID: 1})
	mode := "inline"

	_, err := b.SetMySettings(context.Background(), &converter.SetMySettingsRequest{
		CanJoinGroups:     converter.BoolPtr(true),
		CallbackQueryMode: &mode,
	})
	require.NoError(t, err)

	var want bin.Buffer
	want.PutID(0x7cc0c0ca)
	want.PutUint32(1<<5 | 1<<15)
	want.PutBool(false) // nochats
	want.PutString("inline")
	require.Equal(t, [][]byte{want.Buf}, *sent)
}

func TestSetMySettingsRejectsInvalidValues(t *testing.T) {
	b, sent := settingsTestBot(t, &tg.User{ID: 1})
	bogus, seven := "bogus", 7

	_, err := b.SetMySettings(context.Background(), &converter.SetMySettingsRequest{CallbackQueryMode: &bogus})
	require.EqualError(t, err, "Unsupported callback query mode specified")
	_, err = b.SetMySettings(context.Background(), &converter.SetMySettingsRequest{InlineFeedbackShareDenominator: &seven})
	require.EqualError(t, err, "Invalid share denominator specified")

	ok, err := b.SetMySettings(context.Background(), &converter.SetMySettingsRequest{})
	require.NoError(t, err)
	require.True(t, ok, "an empty request changes nothing and succeeds")
	require.Empty(t, *sent)
}
