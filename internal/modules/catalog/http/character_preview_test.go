package cataloghttp_test

import (
	"bytes"
	"net/http"
	"testing"
)

func TestCharacterPreviewDoesNotPersistOrInjectLegacy(t *testing.T) {
	e := testEcho()
	r := call(e, http.MethodPost, charactersTestPath+"/preview", `{"code":"preview_role","name":"Keeper","persona":"legacy-marker","profile":{"schema_version":1,"identity":"identity-marker","greetings":["greeting-marker"],"examples":[{"id":"example_1","enabled":true,"priority":50,"messages":[{"role":"user","content":"question-marker"},{"role":"assistant","content":"answer-marker"}]}]}}`)
	if r.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", r.Code, r.Body.String())
	}
	for _, marker := range []string{"identity-marker", "answer-marker", "dialog_examples"} {
		if !bytes.Contains(r.Body.Bytes(), []byte(marker)) {
			t.Fatalf("missing preview marker %q", marker)
		}
	}
	for _, marker := range []string{"legacy-marker", "greeting-marker"} {
		if bytes.Contains(r.Body.Bytes(), []byte(marker)) {
			t.Fatalf("unexpected preview marker %q", marker)
		}
	}
	r = call(e, http.MethodGet, charactersTestPath+"/1", "")
	if r.Code != http.StatusNotFound {
		t.Fatalf("preview persisted character: %d", r.Code)
	}
}

func TestCharacterPreviewRejectsInvalidProfile(t *testing.T) {
	e := testEcho()
	r := call(e, http.MethodPost, charactersTestPath+"/preview", `{"code":"preview_role","name":"Keeper","profile":{"schema_version":1,"identity":""}}`)
	if r.Code != http.StatusBadRequest {
		t.Fatalf("invalid preview status=%d body=%s", r.Code, r.Body.String())
	}
}

func TestContextualCharacterPreview(t *testing.T) {
	e := testEcho()
	body := `{"code":"preview_role","name":"Keeper","profile":{"schema_version":1,"identity":"keeper","example_selection":"contextual","examples":[{"id":"game_1","priority":10,"enabled":true,"keywords":["比赛"],"messages":[{"role":"user","content":"game-question"},{"role":"assistant","content":"game-answer"}]}]},"sample_message":"比赛 sample-only"}`
	r := call(e, http.MethodPost, charactersTestPath+"/preview", body)
	if r.Code != http.StatusOK || !bytes.Contains(r.Body.Bytes(), []byte("game-answer")) || bytes.Contains(r.Body.Bytes(), []byte("sample-only")) {
		t.Fatalf("contextual preview: %d %s", r.Code, r.Body.String())
	}
	r = call(e, http.MethodPost, charactersTestPath+"/preview", string(bytes.ReplaceAll([]byte(body), []byte("比赛 sample-only"), []byte("你好"))))
	if r.Code != http.StatusOK || !bytes.Contains(r.Body.Bytes(), []byte("no_match")) || bytes.Contains(r.Body.Bytes(), []byte("game-answer")) {
		t.Fatalf("unmatched preview: %d %s", r.Code, r.Body.String())
	}
}
