package acp

import (
	"regexp"
	"strings"
)

var openCodeCustomQuestion = regexp.MustCompile(`^q[0-9]+_custom$`)

// OpenCode uses q0/q0_custom without Claude's custom-answer marker. Mark only
// the provider's paired choice fields so the shared validation/UI can accept
// an Other answer in place of a required choice. Keep the provider's field ids.
func markOpenCodeCustomAnswers(schema map[string]any) {
	properties, _ := schema["properties"].(map[string]any)
	for name, value := range properties {
		if !openCodeCustomQuestion.MatchString(name) {
			continue
		}
		custom, _ := value.(map[string]any)
		questionID := strings.TrimSuffix(name, "_custom")
		question, _ := properties[questionID].(map[string]any)
		if custom["type"] != "string" || (question["type"] != "string" && question["type"] != "array") {
			continue
		}
		items, _ := question["items"].(map[string]any)
		if question["oneOf"] == nil && question["enum"] == nil && items["anyOf"] == nil && items["enum"] == nil {
			continue
		}
		meta, _ := custom["_meta"].(map[string]any)
		if meta == nil {
			meta = map[string]any{}
			custom["_meta"] = meta
		}
		meta[askUserQuestionCustomAnswerMetaKey] = map[string]any{"questionId": questionID, "isCustomAnswer": true}
	}
}
