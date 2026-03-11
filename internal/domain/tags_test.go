package domain

import (
	"reflect"
	"testing"
)

func TestNormalizeTag(t *testing.T) {
	tests := map[string]string{
		"Market Analysis":      "market-analysis",
		"AI Assistant":         "ai-assistant",
		"dev/ai":               "dev/ai",
		" life/learning ":      "life/learning",
		"Business & Strategy":  "business-strategy",
		"тестовый тег":         "тестовый-тег",
		"market   saturation ": "market-saturation",
	}

	for input, want := range tests {
		if got := NormalizeTag(input); got != want {
			t.Fatalf("NormalizeTag(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestNormalizeTags(t *testing.T) {
	got := NormalizeTags([]string{"Market Analysis", "market-analysis", "AI Assistant", "", "dev/ai"})
	want := []string{"market-analysis", "ai-assistant", "dev/ai"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("NormalizeTags() = %#v, want %#v", got, want)
	}
}
