package botmanager

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/fileid"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"go.uber.org/zap"
	"telego-bot-api/internal/converter"
	"telego-bot-api/internal/logging"
)

// Full trace of the bots listed in --trace-bots (TELEGO_TRACE_BOTS). Besides the MTProto
// connection lifecycle (wire_trace.go) every traced bot gets, at info level and without
// sampling:
//
//   - "Trace: Bot API request": every HTTP request with its parameters and response
//     (internal/api/trace.go);
//   - "Trace: file download": every /file/ download;
//   - "Trace: MTProto request": every RPC the bot makes to Telegram, with its error;
//   - "Trace: MTProto update": every update Telegram sends, the raw media of business
//     messages (ttl_seconds, whether the photo is still there) and what became of it;
//   - "Trace: Bot API update": every update handed to the bot, as JSON.
//
// User content (text, captions, names, phone numbers, callback data) is replaced with its
// length, see logging.MaskValue. These lines let one compare a scenario with the official
// telegram-bot-api server, which logs the same at --verbosity=3.

// TraceEnabled reports whether botID is traced in full (--trace-bots).
func TraceEnabled(botID int64) bool {
	return wireTraceEnabled(botID)
}

// rpcTraceMiddleware logs every MTProto request of a traced bot. It is the innermost
// middleware, so every attempt of retryMiddleware is visible. businessDC is set for the
// pools of business connections in other datacenters.
type rpcTraceMiddleware struct {
	bot        *BotInstance
	businessDC int
}

func (m rpcTraceMiddleware) Handle(next tg.Invoker) telegram.InvokeFunc {
	return func(ctx context.Context, input bin.Encoder, output bin.Decoder) error {
		botID := m.bot.BotID()
		if !TraceEnabled(botID) {
			return next.Invoke(ctx, input, output)
		}
		start := time.Now()
		err := next.Invoke(ctx, input, output)
		fields := append([]zap.Field{
			zap.Int64("bot_id", botID),
			zap.String("rpc", mtprotoMethod(input)),
			zap.Duration("latency", time.Since(start)),
		}, rpcDetails(input)...)
		if m.businessDC > 0 {
			fields = append(fields, zap.Int("business_dc", m.businessDC))
		}
		if err != nil {
			m.bot.logger.Info("Trace: MTProto request failed", append(fields, zap.Error(err))...)
		} else {
			m.bot.logger.Info("Trace: MTProto request", fields...)
		}
		return err
	}
}

// rpcDetails adds the parameters that matter when comparing with the official server.
func rpcDetails(input bin.Encoder) []zap.Field {
	var fields []zap.Field
	if wrapped, ok := input.(*tg.InvokeWithBusinessConnectionRequest); ok {
		fields = append(fields, zap.String("business_connection_id", wrapped.ConnectionID))
		if query, ok := wrapped.Query.(bin.Encoder); ok {
			input = query
		}
	}
	switch request := input.(type) {
	case *tg.UploadGetFileRequest:
		fields = append(fields,
			zap.String("location", describeFileLocation(request.Location)),
			zap.Int64("offset", request.Offset),
			zap.Int("limit", request.Limit))
	case *tg.MessagesSendMediaRequest:
		if request.Media != nil {
			fields = append(fields, zap.String("media", request.Media.TypeName()))
		}
	}
	return fields
}

func describeFileLocation(location tg.InputFileLocationClass) string {
	switch value := location.(type) {
	case *tg.InputPhotoFileLocation:
		return fmt.Sprintf("photo id=%d thumb=%s file_reference=%d bytes", value.ID, value.ThumbSize, len(value.FileReference))
	case *tg.InputDocumentFileLocation:
		return fmt.Sprintf("document id=%d thumb=%q file_reference=%d bytes", value.ID, value.ThumbSize, len(value.FileReference))
	case nil:
		return "none"
	default:
		return value.TypeName()
	}
}

// FileIDFields describes a Bot API file_id: type, datacenter, media id and whether it
// carries a file reference (without one Telegram refuses the download).
func FileIDFields(fileID string) []zap.Field {
	fid, err := fileid.DecodeFileID(fileID)
	if err != nil {
		return []zap.Field{zap.String("file_id_error", err.Error())}
	}
	return []zap.Field{
		zap.String("file_type", fid.Type.String()),
		zap.Int("file_dc", fid.DC),
		zap.Int64("file_media_id", fid.ID),
		zap.Int("file_reference_bytes", len(fid.FileReference)),
	}
}

// mtprotoUpdateFields describes a raw MTProto update. For messages it shows what the
// conversion to Bot API hides: ttl_seconds of the media and whether the photo or document
// is still there (a viewed or expired self-destructing media comes as photoEmpty/no photo).
func mtprotoUpdateFields(raw tg.UpdateClass) []zap.Field {
	fields := []zap.Field{zap.String("mtproto_update", raw.TypeName())}
	switch update := raw.(type) {
	case *tg.UpdateBotNewBusinessMessage:
		fields = append(fields, zap.String("business_connection_id", update.ConnectionID),
			zap.String("message", describeMTProtoMessage(update.Message)))
		if update.ReplyToMessage != nil {
			fields = append(fields, zap.String("reply_to_message", describeMTProtoMessage(update.ReplyToMessage)))
		}
	case *tg.UpdateBotEditBusinessMessage:
		fields = append(fields, zap.String("business_connection_id", update.ConnectionID),
			zap.String("message", describeMTProtoMessage(update.Message)))
		if update.ReplyToMessage != nil {
			fields = append(fields, zap.String("reply_to_message", describeMTProtoMessage(update.ReplyToMessage)))
		}
	case *tg.UpdateBotDeleteBusinessMessage:
		fields = append(fields, zap.String("business_connection_id", update.ConnectionID),
			zap.Ints("message_ids", update.Messages))
	case *tg.UpdateNewMessage:
		fields = append(fields, zap.String("message", describeMTProtoMessage(update.Message)))
	case *tg.UpdateNewChannelMessage:
		fields = append(fields, zap.String("message", describeMTProtoMessage(update.Message)))
	case *tg.UpdateEditMessage:
		fields = append(fields, zap.String("message", describeMTProtoMessage(update.Message)))
	}
	return fields
}

func describePeer(peer tg.PeerClass) string {
	switch value := peer.(type) {
	case *tg.PeerUser:
		return fmt.Sprintf("user:%d", value.UserID)
	case *tg.PeerChat:
		return fmt.Sprintf("chat:%d", value.ChatID)
	case *tg.PeerChannel:
		return fmt.Sprintf("channel:%d", value.ChannelID)
	default:
		return "none"
	}
}

func describeMTProtoMessage(class tg.MessageClass) string {
	switch msg := class.(type) {
	case *tg.Message:
		parts := []string{fmt.Sprintf("id=%d peer=%s", msg.ID, describePeer(msg.PeerID))}
		if msg.FromID != nil {
			parts = append(parts, "from="+describePeer(msg.FromID))
		}
		if msg.Out {
			parts = append(parts, "out")
		}
		if msg.Noforwards {
			parts = append(parts, "noforwards")
		}
		if header, ok := msg.ReplyTo.(*tg.MessageReplyHeader); ok && header.ReplyToMsgID != 0 {
			parts = append(parts, fmt.Sprintf("reply_to=%d", header.ReplyToMsgID))
		}
		if msg.Message != "" {
			parts = append(parts, fmt.Sprintf("text_len=%d", len([]rune(msg.Message))))
		}
		parts = append(parts, describeMTProtoMedia(msg.Media))
		return strings.Join(parts, " ")
	case *tg.MessageService:
		return fmt.Sprintf("service id=%d peer=%s action=%s", msg.ID, describePeer(msg.PeerID), msg.Action.TypeName())
	case *tg.MessageEmpty:
		return fmt.Sprintf("empty id=%d", msg.ID)
	case nil:
		return "none"
	default:
		return class.TypeName()
	}
}

func describeTTL(ttl int) string {
	switch {
	case ttl == 0:
		return ""
	case ttl == 0x7FFFFFFF:
		return " ttl=view_once"
	default:
		return fmt.Sprintf(" ttl=%ds", ttl)
	}
}

func describeMTProtoMedia(class tg.MessageMediaClass) string {
	switch media := class.(type) {
	case nil:
		return "media=none"
	case *tg.MessageMediaPhoto:
		out := "media=photo" + describeTTL(media.TTLSeconds)
		if media.Spoiler {
			out += " spoiler"
		}
		switch photo := media.Photo.(type) {
		case *tg.Photo:
			out += fmt.Sprintf(" photo_id=%d dc=%d sizes=%d file_reference=%d bytes",
				photo.ID, photo.DCID, len(photo.Sizes), len(photo.FileReference))
		case *tg.PhotoEmpty:
			out += " photo=empty"
		default:
			out += " photo=missing"
		}
		return out
	case *tg.MessageMediaDocument:
		out := "media=document" + describeTTL(media.TTLSeconds)
		switch {
		case media.Round:
			out += " round"
		case media.Voice:
			out += " voice"
		case media.Video:
			out += " video"
		}
		switch document := media.Document.(type) {
		case *tg.Document:
			out += fmt.Sprintf(" document_id=%d dc=%d size=%d mime=%s file_reference=%d bytes",
				document.ID, document.DCID, document.Size, document.MimeType, len(document.FileReference))
		case *tg.DocumentEmpty:
			out += " document=empty"
		default:
			out += " document=missing"
		}
		return out
	default:
		return "media=" + class.TypeName()
	}
}

// traceMTProtoUpdate logs one raw update of a traced bot and what became of it.
func (b *BotInstance) traceMTProtoUpdate(botID int64, raw tg.UpdateClass, outcome string, err error) {
	fields := append([]zap.Field{zap.Int64("bot_id", botID)}, mtprotoUpdateFields(raw)...)
	fields = append(fields, zap.String("outcome", outcome))
	if err != nil {
		fields = append(fields, zap.Error(err))
	}
	b.logger.Info("Trace: MTProto update", fields...)
}

// traceBotAPIUpdate logs an update handed to a traced bot, or why it was not.
func (b *BotInstance) traceBotAPIUpdate(botID int64, upd *converter.Update, payload []byte, outcome string) {
	fields := []zap.Field{
		zap.Int64("bot_id", botID),
		zap.Int("update_id", upd.UpdateID),
		zap.String("type", updateKind(upd)),
		zap.String("outcome", outcome),
	}
	if payload != nil {
		fields = append(fields, logging.TraceJSON("update", payload))
	}
	b.logger.Info("Trace: Bot API update", fields...)
}
