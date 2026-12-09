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
