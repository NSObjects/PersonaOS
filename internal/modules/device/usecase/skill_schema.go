package usecase

import (
	"bytes"
	"encoding/json"
	"io"
)

type deviceProperty struct {
	Type      string          `json:"type"`
	Default   json.RawMessage `json:"default,omitempty"`
	Minimum   *int32          `json:"minimum,omitempty"`
	Maximum   *int32          `json:"maximum,omitempty"`
	MaxLength *int            `json:"maxLength,omitempty"`
}

// Match the small scalar schema emitted by xiaozhi PropertyList. Reject
// unknown constraints rather than treating a partial validator as general
// JSON Schema support.
func matchesDeviceSchema(args map[string]json.RawMessage, raw json.RawMessage) bool {
	var schema struct {
		Type       string                    `json:"type"`
		Properties map[string]deviceProperty `json:"properties"`
		Required   []string                  `json:"required,omitempty"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&schema) != nil || schema.Type != "object" || schema.Properties == nil {
		return false
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return false
	}
	for _, key := range schema.Required {
		if _, ok := args[key]; !ok {
			return false
		}
	}
	for key, value := range args {
		property, ok := schema.Properties[key]
		if !ok || !property.accepts(value) {
			return false
		}
	}
	for key, property := range schema.Properties {
		if _, ok := args[key]; !ok && !property.accepts(property.Default) {
			return false
		}
	}
	return true
}

func (p deviceProperty) accepts(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return false
	}
	switch p.Type {
	case "integer":
		var n int32
		return p.MaxLength == nil && json.Unmarshal(raw, &n) == nil &&
			(p.Minimum == nil || n >= *p.Minimum) && (p.Maximum == nil || n <= *p.Maximum)
	case "string":
		var value string
		return p.Minimum == nil && p.Maximum == nil && json.Unmarshal(raw, &value) == nil &&
			(p.MaxLength == nil || len(value) <= *p.MaxLength)
	case "boolean":
		var value bool
		return p.Minimum == nil && p.Maximum == nil && p.MaxLength == nil && json.Unmarshal(raw, &value) == nil
	default:
		return false
	}
}
