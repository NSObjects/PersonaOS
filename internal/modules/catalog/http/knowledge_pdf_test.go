package cataloghttp

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReadKnowledgePDF(t *testing.T) {
	raw := []byte{'%', 'P', 'D', 'F', '-', 0, 255}
	req := knowledgePDFRequest(t, "guide.PDF", raw, false)
	name, data, err := readKnowledgePDF(req)
	if err != nil || name != "guide.PDF" || !bytes.Equal(data, raw) {
		t.Fatalf("name=%s data=%x err=%v", name, data, err)
	}
}

func TestReadKnowledgePDFRejectsInvalidParts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		data  []byte
		extra bool
	}{
		{name: "guide.txt", data: []byte("text")},
		{name: "guide.pdf"},
		{name: "guide.pdf", data: []byte("data"), extra: true},
	} {
		if _, _, err := readKnowledgePDF(knowledgePDFRequest(t, tc.name, tc.data, tc.extra)); err == nil {
			t.Fatal("invalid file accepted")
		}
	}
}

func knowledgePDFRequest(t *testing.T, filename string, data []byte, extra bool) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if extra {
		if err := writer.WriteField("extra", "unexpected"); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return req
}
