package api

import (
	"bytes"
	"mime/multipart"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
	"telego-bot-api/internal/logging"
)

func TestRequestParamsJSONBody(t *testing.T) {
	ctx := &fasthttp.RequestCtx{}
	ctx.Request.Header.SetMethod("POST")
	ctx.Request.Header.SetContentType("application/json")
	ctx.Request.SetBodyString(`{"chat_id":-1001234567890123,"text":"секрет","business_connection_id":"conn"}`)

	got := logging.EncodeTraceJSON(logging.MaskValue(requestParams(ctx)))

	require.Equal(t, `{"business_connection_id":"conn","chat_id":-1001234567890123,"text":"<text len=6>"}`, got)
}

func TestRequestParamsFormDecodesJSONValues(t *testing.T) {
	ctx := &fasthttp.RequestCtx{}
	ctx.Request.Header.SetMethod("POST")
	ctx.Request.Header.SetContentType("application/x-www-form-urlencoded")
	ctx.Request.SetBodyString(`chat_id=1&caption=hi&reply_markup={"inline_keyboard":[[{"text":"Btn","callback_data":"x"}]]}`)

	got := logging.EncodeTraceJSON(logging.MaskValue(requestParams(ctx)))

	require.Equal(t, `{"caption":"<text len=2>","chat_id":"1","reply_markup":{"inline_keyboard":[[{"callback_data":"x","text":"<text len=3>"}]]}}`, got)
}

func TestRequestParamsMultipartDescribesUploads(t *testing.T) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	require.NoError(t, writer.WriteField("chat_id", "7"))
	part, err := writer.CreateFormFile("photo", "photo.jpg")
	require.NoError(t, err)
	_, _ = part.Write([]byte("12345"))
	require.NoError(t, writer.Close())

	ctx := &fasthttp.RequestCtx{}
	ctx.Request.Header.SetMethod("POST")
	ctx.Request.Header.SetContentType(writer.FormDataContentType())
	ctx.Request.SetBody(body.Bytes())

	params := requestParams(ctx)

	require.Equal(t, "7", params["chat_id"])
	require.Equal(t, "<upload name=photo.jpg size=5>", params["photo"])
}

func TestSummarizeUpdatesResponse(t *testing.T) {
	count, first, last, ok := summarizeUpdatesResponse([]byte(`{"ok":true,"result":[{"update_id":5},{"update_id":9}]}`))
	require.True(t, ok)
	require.Equal(t, 2, count)
	require.EqualValues(t, 5, first)
	require.EqualValues(t, 9, last)

	count, _, _, ok = summarizeUpdatesResponse([]byte(`{"ok":true,"result":[]}`))
	require.True(t, ok)
	require.Zero(t, count)
}
