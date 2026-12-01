package logging

import (
	"bytes"
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"go.uber.org/zap"
)

// TraceBodyLimit bounds the JSON of one request, response or update written to a trace line.
const TraceBodyLimit = 8 << 10

// maskedKeys are Bot API fields that hold user content: message text, names, contacts,
// callback data, secrets. Traces replace their values with the length, so a trace shows
// the structure of a request or update (ids, file_ids, flags, which fields are present)
// without the conversation itself.
var maskedKeys = map[string]struct{}{
	"address":           {},
	"bio":               {},
	"caption":           {},
	"custom_title":      {},
	"data":              {},
	"description":       {},
	"explanation":       {},
	"first_name":        {},
	"last_name":         {},
	"message_text":      {},
	"name":              {},
	"phone_number":      {},
	"query":             {},
	"question":          {},
	"quote":             {},
	"secret_token":      {},
	"short_description": {},
	"text":              {},
	"title":             {},
	"username":          {},
	"vcard":             {},
}

// MaskValue returns v (a value decoded from JSON) with the values of user-content keys
// replaced by "<text len=N>", at any depth.
func MaskValue(v any) any {
	return maskValue(v, "")
}

func maskValue(v any, key string) any {
	switch value := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(value))
		for k, item := range value {
			out[k] = maskValue(item, k)
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = maskValue(item, key)
		}
		return out
	case string:
		if _, ok := maskedKeys[key]; ok {
			return fmt.Sprintf("<text len=%d>", utf8.RuneCountInString(value))
		}
		return value
	default:
		return v
	}
}

// DecodeJSON decodes raw JSON keeping numbers exact (chat ids do not survive float64).
func DecodeJSON(raw []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return value, nil
}

// EncodeTraceJSON encodes v without HTML escaping, cut to TraceBodyLimit bytes.
func EncodeTraceJSON(v any) string {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(v); err != nil {
		return fmt.Sprintf("<unencodable: %v>", err)
	}
	out := bytes.TrimRight(buf.Bytes(), "\n")
	if len(out) > TraceBodyLimit {
		return fmt.Sprintf("%s…(+%d bytes)", out[:TraceBodyLimit], len(out)-TraceBodyLimit)
	}
	return string(out)
}

// MaskJSON decodes raw JSON, masks user content and encodes it back for a trace line.
func MaskJSON(raw []byte) string {
	if len(bytes.TrimSpace(raw)) == 0 {
		return ""
	}
	value, err := DecodeJSON(raw)
	if err != nil {
		return fmt.Sprintf("<%d bytes, not JSON>", len(raw))
	}
	return EncodeTraceJSON(MaskValue(value))
}

// TraceJSON is a zap field with masked JSON (see MaskJSON).
func TraceJSON(name string, raw []byte) zap.Field {
	return zap.String(name, MaskJSON(raw))
}
