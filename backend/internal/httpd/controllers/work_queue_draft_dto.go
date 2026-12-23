package controllers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
)

// Read one complete, size-limited JSON document, including any trailing bytes.
func decodeDraftBody(body io.Reader, in any) error {
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, in)
}

func (in *WorkQueueAgentDraftRequest) UnmarshalJSON(data []byte) error {
	type plain WorkQueueAgentDraftRequest
	return decodeAgentDraft(data, (*plain)(in), "attachments", "category")
}

func (in *WorkQueueDraftEditRequest) UnmarshalJSON(data []byte) error {
	type plain WorkQueueDraftEditRequest
	return decodeAgentDraft(data, (*plain)(in))
}

// Raise historically treats nullable fields as omitted. Edits reject all nulls.
func decodeAgentDraft(data []byte, in any, nullable ...string) error {
	fields := json.NewDecoder(bytes.NewReader(data))
	if tok, err := fields.Token(); err != nil || tok != json.Delim('{') {
		return fmt.Errorf("expected a draft object")
	}
	seen := map[string]bool{}
	for fields.More() {
		key, err := fields.Token()
		if err != nil {
			return err
		}
		name := strings.ToLower(key.(string))
		if seen[name] {
			return fmt.Errorf("duplicate field %s", name)
		}
		seen[name] = true
		var value json.RawMessage
		if err := fields.Decode(&value); err != nil {
			return err
		}
		if bytes.Equal(value, []byte("null")) && !slices.Contains(nullable, name) {
			return fmt.Errorf("%s must not be null", name)
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(in)
}
