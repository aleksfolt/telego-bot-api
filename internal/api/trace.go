package api

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/valyala/fasthttp"
	"go.uber.org/zap"
	"telego-bot-api/internal/botmanager"
	"telego-bot-api/internal/logging"
)

// traceRequest writes "Trace: Bot API request" for a bot listed in --trace-bots: the
// method, its parameters and the response, with user content masked (logging.MaskValue).
// It is the counterpart of the "Query ..." lines of the official server at --verbosity=3.
func (s *Server) traceRequest(ctx *fasthttp.RequestCtx, botID int64, method string, latency time.Duration) {
	params := requestParams(ctx)
	fields := []zap.Field{
		zap.Int64("bot_id", botID),
		zap.String("method", method),
		zap.Int("status", ctx.Response.StatusCode()),
		zap.Duration("latency", latency),
		zap.String("params", logging.EncodeTraceJSON(logging.MaskValue(params))),
	}

	if method == "getupdates" {
		// The updates themselves are traced when they arrive ("Trace: Bot API update").
		count, first, last, ok := summarizeUpdatesResponse(ctx.Response.Body())
		if ok && count == 0 {
			return // empty long-polling round
		}
		if ok {
			fields = append(fields, zap.Int("updates", count), zap.Int64("first_update_id", first),
				zap.Int64("last_update_id", last))
		} else {
			fields = append(fields, logging.TraceJSON("response", ctx.Response.Body()))
		}
	} else {
		fields = append(fields, logging.TraceJSON("response", ctx.Response.Body()))
	}

	if method == "getfile" {
		if fileID, ok := params["file_id"].(string); ok {
			fields = append(fields, botmanager.FileIDFields(fileID)...)
		}
	}
	s.logger.Info("Trace: Bot API request", fields...)
}

// requestParams collects the parameters of a request from the query string, a JSON body,
// a urlencoded form or a multipart form (files are described by name and size).
func requestParams(ctx *fasthttp.RequestCtx) map[string]any {
	params := make(map[string]any)
	add := func(key, value string) {
		trimmed := strings.TrimSpace(value)
		// reply_markup, entities and similar arrive as JSON strings in forms.
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			if decoded, err := logging.DecodeJSON([]byte(trimmed)); err == nil {
				params[key] = decoded
				return
			}
		}
		params[key] = value
	}

	ctx.QueryArgs().VisitAll(func(k, v []byte) { add(string(k), string(v)) })

	body := bytes.TrimSpace(ctx.PostBody())
	contentType := string(ctx.Request.Header.ContentType())
	switch {
	case strings.HasPrefix(contentType, "multipart/form-data"):
		if form, err := ctx.MultipartForm(); err == nil && form != nil {
			for key, values := range form.Value {
				if len(values) > 0 {
					add(key, values[0])
				}
			}
			for key, files := range form.File {
				if len(files) > 0 {
					params[key] = fmt.Sprintf("<upload name=%s size=%d>", files[0].Filename, files[0].Size)
				}
			}
		}
	case len(body) > 0 && (body[0] == '{' || body[0] == '['):
		if decoded, err := logging.DecodeJSON(body); err == nil {
			if object, ok := decoded.(map[string]any); ok {
				for key, value := range object {
					params[key] = value
				}
			}
		}
	default:
		ctx.PostArgs().VisitAll(func(k, v []byte) { add(string(k), string(v)) })
	}
	return params
}

// summarizeUpdatesResponse reads the update ids of a getUpdates response.
func summarizeUpdatesResponse(body []byte) (count int, first, last int64, ok bool) {
	decoded, err := logging.DecodeJSON(body)
	if err != nil {
		return 0, 0, 0, false
	}
	object, isObject := decoded.(map[string]any)
	if !isObject {
		return 0, 0, 0, false
	}
	result, isArray := object["result"].([]any)
	if !isArray {
		return 0, 0, 0, false
	}
	updateID := func(item any) int64 {
		if update, ok := item.(map[string]any); ok {
			if number, ok := update["update_id"].(interface{ Int64() (int64, error) }); ok {
				id, _ := number.Int64()
				return id
			}
		}
		return 0
	}
	if len(result) == 0 {
		return 0, 0, 0, true
	}
	return len(result), updateID(result[0]), updateID(result[len(result)-1]), true
}

// countingWriter counts the bytes of a /file/ download.
type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}
