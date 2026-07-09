package weather

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestRenderNotFoundText(t *testing.T) {
	var b bytes.Buffer
	if err := RenderNotFound(&b, "nowhere-zzz", false); err != nil {
		t.Fatalf("RenderNotFound(text): %v", err)
	}
	if !strings.Contains(b.String(), `No location found for "nowhere-zzz"`) {
		t.Errorf("text = %q, want a 'No location found' message", b.String())
	}
}

func TestRenderNotFoundJSON(t *testing.T) {
	var b bytes.Buffer
	if err := RenderNotFound(&b, "nowhere-zzz", true); err != nil {
		t.Fatalf("RenderNotFound(json): %v", err)
	}
	var got struct {
		Query string `json:"query"`
		Found bool   `json:"found"`
	}
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal %q: %v", b.String(), err)
	}
	if got.Query != "nowhere-zzz" || got.Found {
		t.Errorf("got %+v, want query=nowhere-zzz found=false", got)
	}
}
