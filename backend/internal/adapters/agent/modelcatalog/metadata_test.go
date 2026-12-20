package modelcatalog

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestCatalogMetadataUsesOnlyReportedValues(t *testing.T) {
	var models []map[string]any
	err := json.Unmarshal([]byte(`[
 {"id":"rich","contextWindow":200000,"input":["text","image","audio","text"]},
 {"id":"unknown"},
 {"id":"invalid","contextWindow":-1,"inputs":["audio"]},
 {"id":"nested","limit":{"context":1000000},"modalities":{"input":["text"]}}
 ]`), &models)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range models {
		window, inputs := catalogContextWindow(m), catalogInputs(m)
		switch m["id"] {
		case "rich":
			if window != 200000 || !reflect.DeepEqual(inputs, []string{"text", "image"}) {
				t.Fatalf("rich: %+v", m)
			}
		case "nested":
			if window != 1000000 || !reflect.DeepEqual(inputs, []string{"text"}) {
				t.Fatalf("nested: %+v", m)
			}
		default:
			if window != 0 || len(inputs) != 0 {
				t.Fatalf("guessed: %+v", m)
			}
		}
	}
}
func TestCatalogTokenUnits(t *testing.T) {
	for _, tc := range []struct {
		value any
		want  int64
	}{
		{"1.0M", 1000000}, {"272K", 272000}, {float64(200000), 200000}, {"unknown", 0}, {"Infinity", 0}, {"NaN", 0}, {-1.0, 0}, {"200.5", 0},
	} {
		if got := catalogTokenCount(tc.value); got != tc.want {
			t.Fatalf("%v: %d, want %d", tc.value, got, tc.want)
		}
	}
}
