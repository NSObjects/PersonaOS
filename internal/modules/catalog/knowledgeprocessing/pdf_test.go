package knowledgeprocessing

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
)

func TestProcessPDF(t *testing.T) {
	docs, err := ProcessPDF(context.Background(), "rev-pdf", "manual.PDF", testPDF(), DefaultConfig())
	if err != nil || len(docs) != 1 {
		t.Fatalf("PDF docs=%v err=%v", docs, err)
	}
	if !strings.Contains(docs[0].Content, "Hello PDF") || docs[0].MetaData["page_number"] != 1 {
		t.Fatalf("PDF document=%+v", docs[0])
	}
}

func TestPDFPageProvenance(t *testing.T) {
	pages := []*schema.Document{{Content: "First"}, {Content: " "}, {Content: "Third"}}
	docs, err := preparePDFPages(context.Background(), "rev-pdf", "guide.pdf", pages, DefaultConfig())
	if err != nil || len(docs) != 2 || docs[1].MetaData["page_number"] != 3 || docs[0].ID == docs[1].ID {
		t.Fatalf("pages=%v err=%v", docs, err)
	}
}

func TestPDFRejectsInvalidInput(t *testing.T) {
	for _, data := range [][]byte{nil, []byte("not PDF"), []byte("%PDF-broken")} {
		if _, err := ProcessPDF(context.Background(), "rev-bad", "bad.pdf", data, DefaultConfig()); err == nil {
			t.Fatal("invalid PDF accepted")
		}
	}
}

// testPDF builds a small valid text-layer PDF with an exact xref table.
func testPDF() []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	stream := "BT /F1 12 Tf 72 720 Td (Hello PDF) Tj ET\n"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream),
	}
	offsets := make([]int, 0, len(objects))
	for i, object := range objects {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return out.Bytes()
}
