package botmanager

import (
	"context"
	"errors"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/fileid"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func withTracedBots(t *testing.T, ids ...int64) {
	t.Helper()
	SetWireTraceBots(ids)
	t.Cleanup(func() { SetWireTraceBots(nil) })
}

func TestDescribeMTProtoMediaShowsSelfDestructState(t *testing.T) {
	viewOnce := &tg.MessageMediaPhoto{TTLSeconds: 0x7FFFFFFF}
	viewOnce.SetPhoto(&tg.Photo{ID: 5, DCID: 2, FileReference: []byte{1, 2, 3},
		Sizes: []tg.PhotoSizeClass{&tg.PhotoSize{Type: "x"}}})
	require.Equal(t, "media=photo ttl=view_once photo_id=5 dc=2 sizes=1 file_reference=3 bytes",
		describeMTProtoMedia(viewOnce))

	expired := &tg.MessageMediaPhoto{TTLSeconds: 10}
	expired.SetPhoto(&tg.PhotoEmpty{ID: 5})
	require.Equal(t, "media=photo ttl=10s photo=empty", describeMTProtoMedia(expired))

	require.Equal(t, "media=photo ttl=10s photo=missing", describeMTProtoMedia(&tg.MessageMediaPhoto{TTLSeconds: 10}))

	round := &tg.MessageMediaDocument{TTLSeconds: 0x7FFFFFFF, Round: true}
	round.SetDocument(&tg.Document{ID: 9, DCID: 4, Size: 100, MimeType: "video/mp4"})
	require.Equal(t, "media=document ttl=view_once round document_id=9 dc=4 size=100 mime=video/mp4 file_reference=0 bytes",
		describeMTProtoMedia(round))
}

func TestMTProtoUpdateFieldsShowBusinessReply(t *testing.T) {
	reply := &tg.Message{ID: 19, PeerID: &tg.PeerUser{UserID: 200}, FromID: &tg.PeerUser{UserID: 200},
		Media: &tg.MessageMediaPhoto{TTLSeconds: 0x7FFFFFFF}}
	update := &tg.UpdateBotNewBusinessMessage{ConnectionID: "conn", Message: &tg.Message{
		ID: 20, PeerID: &tg.PeerUser{UserID: 200}, Out: true, Message: "ok",
		ReplyTo: &tg.MessageReplyHeader{ReplyToMsgID: 19},
	}, ReplyToMessage: reply}

	fields := map[string]string{}
	for _, field := range mtprotoUpdateFields(update) {
		fields[field.Key] = field.String
	}
	require.Equal(t, "updateBotNewBusinessMessage", fields["mtproto_update"])
	require.Equal(t, "conn", fields["business_connection_id"])
	require.Equal(t, "id=20 peer=user:200 out reply_to=19 text_len=2 media=none", fields["message"])
	require.Equal(t, "id=19 peer=user:200 from=user:200 media=photo ttl=view_once photo=missing", fields["reply_to_message"])
}

func TestRPCTraceMiddlewareLogsOnlyTracedBots(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	traced := &BotInstance{botID: 42, logger: zap.New(core)}
	other := &BotInstance{botID: 43, logger: zap.New(core)}
	withTracedBots(t, 42)

	fail := telegram.InvokeFunc(func(context.Context, bin.Encoder, bin.Decoder) error {
		return errors.New("rpc error code 400: FILE_REFERENCE_EXPIRED")
	})
	request := &tg.UploadGetFileRequest{
		Location: &tg.InputPhotoFileLocation{ID: 5, ThumbSize: "y", FileReference: []byte{1}},
		Limit:    512 << 10,
	}

	require.Error(t, rpcTraceMiddleware{bot: other}.Handle(fail).Invoke(context.Background(), request, nil))
	require.Empty(t, logs.All())

	require.Error(t, rpcTraceMiddleware{bot: traced, businessDC: 4}.Handle(fail).Invoke(context.Background(), request, nil))
	entries := logs.All()
	require.Len(t, entries, 1)
	require.Equal(t, "Trace: MTProto request failed", entries[0].Message)
	fields := entries[0].ContextMap()
	require.Equal(t, "upload.getFile", fields["rpc"])
	require.Equal(t, "photo id=5 thumb=y file_reference=1 bytes", fields["location"])
	require.EqualValues(t, 4, fields["business_dc"])
	require.Contains(t, fields["error"], "FILE_REFERENCE_EXPIRED")
}

func TestFileIDFieldsAndGetFile(t *testing.T) {
	encoded, err := fileid.EncodeFileID(fileid.FromPhoto(&tg.Photo{ID: 77, DCID: 2, FileReference: []byte{1, 2}}, 'y'))
	require.NoError(t, err)

	fields := map[string]any{}
	for _, field := range FileIDFields(encoded) {
		if field.String != "" {
			fields[field.Key] = field.String
		} else {
			fields[field.Key] = field.Integer
		}
	}
	require.Equal(t, map[string]any{"file_type": "Photo", "file_dc": int64(2), "file_media_id": int64(77),
		"file_reference_bytes": int64(2)}, fields)
	require.Equal(t, "file_id_error", FileIDFields("broken")[0].Key)

	bot := &BotInstance{}
	file, err := bot.GetFile(context.Background(), encoded)
	require.NoError(t, err)
	require.Equal(t, "files/"+encoded, file.FilePath)

	_, err = bot.GetFile(context.Background(), "broken")
	require.EqualError(t, err, "invalid file_id")
}
