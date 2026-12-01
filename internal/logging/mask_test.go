package logging

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMaskJSONHidesContentAndKeepsStructure(t *testing.T) {
	raw := []byte(`{"update_id":7,"business_message":{"message_id":20,"text":"секрет",
		"chat":{"id":-1001234567890123,"first_name":"Имя","username":"nick"},
		"reply_to_message":{"message_id":19,"has_protected_content":true,"caption":"<b>x</b>",
			"photo":[{"file_id":"AgACAgIAAxkBAAI","file_unique_id":"AQAD","file_size":900}]}}}`)

	got := MaskJSON(raw)

	require.NotContains(t, got, "секрет")
	require.NotContains(t, got, "Имя")
	require.NotContains(t, got, "nick")
	require.Contains(t, got, `"text":"<text len=6>"`)
	require.Contains(t, got, `"caption":"<text len=8>"`)
	require.Contains(t, got, `"id":-1001234567890123`, "large ids stay exact")
	require.Contains(t, got, `"file_id":"AgACAgIAAxkBAAI"`)
	require.Contains(t, got, `"has_protected_content":true`)
}

func TestMaskJSONLimitsAndNonJSON(t *testing.T) {
	require.Equal(t, "<9 bytes, not JSON>", MaskJSON([]byte("not json!")))
	require.Equal(t, "", MaskJSON(nil))

	long := `{"items":["` + strings.Repeat("a", TraceBodyLimit) + `"]}`
	got := MaskJSON([]byte(long))
	require.True(t, strings.HasSuffix(got, "…(+14 bytes)"), got[len(got)-30:])
}
