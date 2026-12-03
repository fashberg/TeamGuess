package ai

import (
	"context"
	"strings"
	"testing"
)

func TestTranslateDocument(t *testing.T) {
	out, err := TranslateDocument(context.Background(), fakeProvider{}, "Wir speichern nur Name und Abteilung.\n\nKontakt: datenschutz@example.com", "de", "en", "")
	if err != nil || !strings.Contains(out, "datenschutz@example.com") || !strings.Contains(out, "\n\nKontakt") || strings.Contains(out, `\n`) {
		t.Fatalf("got %q, %v", out, err)
	}
	for _, c := range []struct{ text, from, to string }{{"", "de", "en"}, {"x", "de", "de"}, {"x", "fr", "en"}, {strings.Repeat("a", MaxDocumentInput+1), "de", "en"}} {
		if _, err := TranslateDocument(context.Background(), fakeProvider{}, c.text, c.from, c.to, ""); err != ErrTranslateInput {
			t.Errorf("%q %s→%s: expected input error, got %v", c.text[:min(len(c.text), 5)], c.from, c.to, err)
		}
	}
}
