package knowledgeprocessing

import (
	"context"
	"strings"
	"testing"
)

func TestDelimitedTableProcessing(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
	}{
		{"guide.CSV", "\ufeff商品,说明\n甲,\"支持,配置\"\n乙,第二行"},
		{"guide.tsv", "\ufeff商品\t说明\n甲\t支持,配置\n乙\t第二行"},
	} {
		docs, err := ProcessText(context.Background(), "rev-table", tc.name, tc.text, DefaultConfig())
		if err != nil || len(docs) != 2 {
			t.Fatalf("%s docs=%v err=%v", tc.name, docs, err)
		}
		if docs[0].Content != "商品: 甲\n说明: 支持,配置" ||
			docs[1].Content != "商品: 乙\n说明: 第二行" {
			t.Fatalf("table content: %v", docs)
		}
		if docs[0].ID == docs[1].ID || docs[0].MetaData["record_number"] != 2 ||
			docs[1].MetaData["record_number"] != 3 {
			t.Fatalf("table provenance: %v", docs)
		}
	}
}

func TestDelimitedTableRejectsInvalidInput(t *testing.T) {
	for _, value := range []string{
		"a,b\n1",
		"a,a\n1,2",
		"a,\n1,2",
		"a,b",
		"a,b\n\"unfinished",
		"a\n" + strings.Repeat("value\n", maxTableRecords+1),
	} {
		if _, err := ProcessText(context.Background(), "rev-invalid", "input.csv", value, DefaultConfig()); err == nil {
			t.Fatal("invalid table accepted")
		}
	}
}

func TestFormatKey(t *testing.T) {
	if FormatKey("notes.md") != FormatKey("notes.txt") || FormatKey("table.CSV") == FormatKey("table.tsv") {
		t.Fatal("incorrect parser equivalence")
	}
}
