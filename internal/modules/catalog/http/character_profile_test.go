package cataloghttp_test

import (
	"bytes"
	"net/http"
	"testing"
)

func TestStructuredCharacterHTTPRevisionGuard(t *testing.T) {
	e := testEcho()
	const path = charactersTestPath + "/1"
	r := call(e, http.MethodPost, charactersTestPath, `{"code":"profile_role","name":"守护者","profile":{"schema_version":1,"identity":"灯塔管理员"}}`)
	if r.Code != http.StatusCreated || !bytes.Contains(r.Body.Bytes(), []byte(`"revision":1`)) {
		t.Fatalf("create status=%d body=%s", r.Code, r.Body.String())
	}
	r = call(e, http.MethodPatch, path, `{"name":"守护者","profile":{"schema_version":1,"identity":"新身份"}}`)
	if r.Code != http.StatusBadRequest {
		t.Fatalf("missing revision status=%d body=%s", r.Code, r.Body.String())
	}
	const update = `{"name":"守护者","expected_revision":1,"profile":{"schema_version":1,"identity":"新身份"}}`
	r = call(e, http.MethodPatch, path, update)
	if r.Code != http.StatusOK || !bytes.Contains(r.Body.Bytes(), []byte(`"revision":2`)) {
		t.Fatalf("update status=%d body=%s", r.Code, r.Body.String())
	}
	r = call(e, http.MethodPatch, path, update)
	if r.Code != http.StatusConflict {
		t.Fatalf("stale update status=%d body=%s", r.Code, r.Body.String())
	}
	r = call(e, http.MethodPatch, path, `{"name":"守护者","persona":"legacy","expected_revision":2}`)
	if r.Code != http.StatusConflict {
		t.Fatalf("downgrade status=%d body=%s", r.Code, r.Body.String())
	}
	r = call(e, http.MethodGet, path, "")
	if r.Code != http.StatusOK || !bytes.Contains(r.Body.Bytes(), []byte("新身份")) {
		t.Fatalf("read status=%d body=%s", r.Code, r.Body.String())
	}
}

func TestCharacterHTTPRejectsUnknownProfileFields(t *testing.T) {
	e := testEcho()
	r := call(e, http.MethodPost, charactersTestPath, `{"code":"invalid_role","name":"角色","profile":{"schema_version":1,"identity":"灯塔管理员","tools":["forged"]}}`)
	if r.Code != http.StatusBadRequest {
		t.Fatalf("unknown profile field status=%d body=%s", r.Code, r.Body.String())
	}
}
