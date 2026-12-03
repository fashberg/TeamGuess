package mailer

import (
	"strings"
	"testing"
)

// Family tenants: invitation and report mails use family wording instead of colleagues / company questions.
func TestFamilyWording(t *testing.T) {
	for _, lang := range []string{"de", "en"} {
		inv := Invitation{Lang: lang, InviterName: "Anna", TenantName: "Familie Weber", Email: "a@example.com", Link: "https://x/invite/t", Days: 14, Family: true}.Message("a@example.com")
		if l := strings.ReplaceAll(strings.ToLower(inv.Text), "teamguess", ""); strings.Contains(l, "kolleg") || strings.Contains(l, "colleague") || strings.Contains(l, "team") {
			t.Errorf("%s family invitation mentions colleagues: %s", lang, inv.Text)
		}
		if co := (Invitation{Lang: lang, InviterName: "Anna", TenantName: "Acme", Email: "a@example.com", Link: "https://x", Days: 14}).Message("a@example.com"); !strings.Contains(strings.ToLower(co.Text), "kolleg") && !strings.Contains(co.Text, "colleague") {
			t.Errorf("%s company invitation lost its wording: %s", lang, co.Text)
		}
		rep := QuestionReport{Lang: lang, TenantName: "Familie Weber", Question: "Wer?", Kind: "company", Reason: "wrong", ReporterName: "Bob", Link: "https://x", Family: true}.Message("a@example.com")
		if strings.Contains(rep.Text, "Firmenfrage") || strings.Contains(rep.Text, "company question") {
			t.Errorf("%s family report mail says company question: %s", lang, rep.Text)
		}
	}
}
