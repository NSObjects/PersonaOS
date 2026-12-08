package cataloghttp

import (
	"io"
	"mime"
	"net/http"

	"github.com/NSObjects/PersonaOS/internal/modules/catalog/knowledgeprocessing"
	"github.com/NSObjects/PersonaOS/internal/platform/apperr"
)

func isKnowledgeMultipart(request *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	return err == nil && mediaType == "multipart/form-data"
}

// readKnowledgePDF accepts exactly one bounded file part. No temporary
// multipart files, external URLs or base64 conversion are needed.
func readKnowledgePDF(request *http.Request) (string, []byte, error) {
	request.Body = http.MaxBytesReader(nil, request.Body, knowledgeprocessing.MaxPDFBytes+(64<<10))
	reader, err := request.MultipartReader()
	if err != nil {
		return "", nil, apperr.NewBadRequest("invalid knowledge file upload")
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" || !knowledgeprocessing.IsPDF(part.FileName()) {
		return "", nil, apperr.NewBadRequest("one PDF file is required")
	}
	data, err := io.ReadAll(io.LimitReader(part, knowledgeprocessing.MaxPDFBytes+1))
	if err != nil || len(data) == 0 || len(data) > knowledgeprocessing.MaxPDFBytes {
		return "", nil, apperr.NewBadRequest("invalid PDF size")
	}
	if _, err := reader.NextPart(); err != io.EOF {
		return "", nil, apperr.NewBadRequest("one PDF file is required")
	}
	return part.FileName(), data, nil
}
