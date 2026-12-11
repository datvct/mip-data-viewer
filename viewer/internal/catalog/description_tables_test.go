package catalog

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestPrepareDescriptionTablesKeepsValuesAndPosition(t *testing.T) {
	const intro = "⚙️ Thiết bị\n"
	const flat = "Model Điện áp Dòng điện\nMPB-1 0~100V -170~170A\nMPB-2 0~300V 150~150A"
	const conclusion = "\nGhi chú sau bảng."
	const metadata = `{"tables":[{"rows":[
		{"cells":[{"text":"Model"},{"text":"Điện áp"},{"text":"Dòng điện"}]},
		{"cells":[{"text":"MPB-1"},{"text":"0~100V"},{"text":"-170~170A"}]},
		{"cells":[{"text":"MPB-2"},{"text":"0~300V"},{"text":"150~150A"}]}
	]}]}`
	body := catalogSourceBody{Body: intro + flat + conclusion}
	if err := json.Unmarshal([]byte(metadata), &body.Metadata); err != nil {
		t.Fatal(err)
	}
	table := &body.Metadata.Tables[0]
	table.Start = len(utf16.Encode([]rune(intro)))
	table.End = table.Start + len(utf16.Encode([]rune(flat)))
	evidence := catalogEvidence{Description: strings.TrimSpace(body.Body), SourceBody: body.Body}
	evidence.prepareDescriptionTables(body)
	if len(evidence.TableMarkers) != 1 || !strings.Contains(evidence.Description, "[[BANG_NGUON_1]]") ||
		strings.Contains(evidence.Description, "MPB-1") || strings.Contains(evidence.SourceBody, "MPB-2") {
		t.Fatalf("expected a marker in both inputs, got %+v", evidence)
	}
	const row = "| MPB-2 | 0&#126;300V | 150&#126;150A |"
	restored := evidence.restoreDescriptionTables(evidence.Description)
	if !strings.Contains(restored, row) || strings.Index(restored, row) > strings.Index(restored, conclusion) ||
		strings.Contains(restored, "[[BANG_NGUON_1]]") {
		t.Fatalf("expected unmodified table data before the note, got %q", restored)
	}
	if fallback := evidence.restoreDescriptionTables("Mô tả mới."); !strings.Contains(fallback, row) {
		t.Fatalf("missing marker must preserve table: %q", fallback)
	}
}
