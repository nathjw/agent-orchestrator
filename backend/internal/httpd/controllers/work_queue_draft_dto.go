package controllers

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// UnmarshalJSON rejects null: it must not silently mean clear
// or preserve when a caller intended to replace a required field or file list.
func (in *WorkQueueDraftEditRequest) UnmarshalJSON(data []byte) error {
	type plain WorkQueueDraftEditRequest
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for name, value := range fields {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return fmt.Errorf("%s must not be null", name)
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode((*plain)(in))
}
