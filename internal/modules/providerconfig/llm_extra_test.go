package providerconfig

import "testing"

const testThinkingOff = `{"enable_thinking":false}`

func TestLLMExtraFields(t *testing.T) {
	service, ok := Lookup("llm")
	if !ok {
		t.Fatal("missing LLM service")
	}
	values, err := service.Merge(nil, Values{FieldLLMExtraFields: testThinkingOff})
	if err != nil {
		t.Fatal(err)
	}
	view := service.Project(values, "database")
	fields, err := ParseLLMExtraFields(view.Values[FieldLLMExtraFields])
	if err != nil || fields["enable_thinking"] != false {
		t.Fatalf("thinking option=%v err=%v", fields, err)
	}
	cleared, err := service.Merge(values, Values{FieldLLMExtraFields: ""})
	if err != nil || cleared[FieldLLMExtraFields] != "" {
		t.Fatal("explicit clear failed")
	}
	responses, err := ParseLLMExtraFields(`{"reasoning":{"effort":"none"}}`)
	if err != nil {
		t.Fatal(err)
	}
	reasoning, ok := responses["reasoning"].(map[string]any)
	if !ok || reasoning["effort"] != "none" {
		t.Fatalf("invalid Responses reasoning configuration: %v", responses)
	}
	for _, raw := range []string{"", "{}"} {
		if _, err := ParseLLMExtraFields(raw); err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{
		"null", "[]", "true", "{", `{"model":"other"}`, `{"messages":[]}`,
		`{"stream":false}`, `{"tools":[]}`, `{"api_key":"not-allowed"}`,
		`{"input":[]}`, `{"instructions":"override"}`, `{"previous_response_id":"resp_1"}`,
		`{"conversation":"conv_1"}`, `{"store":true}`, `{"background":true}`,
		`{"max_tool_calls":100}`, `{"truncation":"auto"}`, `{"include":["reasoning.encrypted_content"]}`,
	} {
		if _, err := service.Merge(values, Values{FieldLLMExtraFields: raw}); err == nil {
			t.Fatalf("accepted invalid extra fields %s", raw)
		}
	}
}
