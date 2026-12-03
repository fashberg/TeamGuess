package mailer

import (
	"fmt"
	"html"
	"strings"
)

// QuestionReport: notification to moderators/admins of a tenant about a reported question (German/English per
// recipient). Contains the question text, reason, comment, the reporter's name and whether the question was
// taken offline – no other personal data.
type QuestionReport struct {
	Lang         string // de | en
	TenantName   string
	Question     string // question text in the recipient's language
	Kind         string // personalized | company | auto | special
	Reason       string // wrong | offensive | other
	Comment      string
	ReporterName string
	Offline      bool
	Link         string // admin reports tab
	Family       bool   // family edition: "Familienfrage" instead of "Firmenfrage"
}

func (r QuestionReport) Message(to string) Message {
	en := r.Lang == "en"
	reasons := map[string][2]string{
		"wrong":     {"fachlich falsch", "factually wrong"},
		"offensive": {"anstößig", "offensive"},
		"other":     {"sonstiges", "other"},
	}
	kinds := map[string][2]string{
		"personalized": {"Spielerfrage", "player question"},
		"company":      {"Firmenfrage", "company question"},
		"auto":         {"automatische Frage", "auto-generated question"},
		"special":      {"Spezialfrage", "special question"},
	}
	if r.Family {
		kinds["company"] = [2]string{"Familienfrage", "family question"}
	}
	pick := func(m map[string][2]string, k string) string {
		v, ok := m[k]
		if !ok {
			return k
		}
		if en {
			return v[1]
		}
		return v[0]
	}
	comment := strings.TrimSpace(r.Comment)
	if comment == "" {
		comment = "—"
	}
	var subject, intro, status, button string
	var labels [5]string
	if en {
		subject = fmt.Sprintf("Question reported (%s): %s", pick(reasons, r.Reason), truncate(r.Question, 60))
		intro = fmt.Sprintf("A question in TeamGuess (%s) has been reported.", r.TenantName)
		status = "The question is still online – it goes offline automatically at the second report within 4 weeks."
		if r.Offline {
			status = "The question has been taken offline. Please review it and reactivate or confirm."
		}
		labels = [5]string{"Question", "Type", "Reason", "Comment", "Reported by"}
		button = "Open reports"
	} else {
		subject = fmt.Sprintf("Frage gemeldet (%s): %s", pick(reasons, r.Reason), truncate(r.Question, 60))
		intro = fmt.Sprintf("In TeamGuess (%s) wurde eine Frage gemeldet.", r.TenantName)
		status = "Die Frage ist noch online – sie geht bei der zweiten Meldung innerhalb von 4 Wochen automatisch offline."
		if r.Offline {
			status = "Die Frage wurde offline genommen. Bitte prüfen und reaktivieren oder bestätigen."
		}
		labels = [5]string{"Frage", "Art", "Grund", "Kommentar", "Gemeldet von"}
		button = "Meldungen öffnen"
	}
	rows := [][2]string{
		{labels[0], r.Question},
		{labels[1], pick(kinds, r.Kind)},
		{labels[2], pick(reasons, r.Reason)},
		{labels[3], comment},
		{labels[4], r.ReporterName},
	}
	var text strings.Builder
	text.WriteString(intro + "\n\n")
	for _, row := range rows {
		text.WriteString(row[0] + ": " + row[1] + "\n")
	}
	text.WriteString("\n" + status + "\n\n" + r.Link + "\n\n– TeamGuess")
	e := html.EscapeString
	var trs strings.Builder
	for _, row := range rows {
		trs.WriteString(fmt.Sprintf(`<tr><td style="font-size:13px;color:#6b7080;padding:4px 12px 4px 0;vertical-align:top;white-space:nowrap">%s</td>`+
			`<td style="font-size:14px;padding:4px 0;white-space:pre-wrap">%s</td></tr>`, e(row[0]), e(row[1])))
	}
	statusColor := "#6b7080"
	if r.Offline {
		statusColor = "#be123c"
	}
	body := fmt.Sprintf(`<!doctype html><html><body style="margin:0;padding:0;background:#f4f4f7;font-family:-apple-system,Segoe UI,Roboto,Helvetica,Arial,sans-serif;color:#1f2330">
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:#f4f4f7;padding:32px 12px"><tr><td align="center">
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="max-width:560px;background:#ffffff;border-radius:12px;padding:32px">
<tr><td style="font-size:20px;font-weight:700;padding-bottom:16px">TeamGuess</td></tr>
<tr><td style="font-size:15px;line-height:1.5;padding-bottom:20px">%s</td></tr>
<tr><td><table role="presentation" cellpadding="0" cellspacing="0">%s</table></td></tr>
<tr><td style="font-size:14px;line-height:1.5;padding-top:16px;color:%s">%s</td></tr>
<tr><td style="padding-top:24px"><a href="%s" style="display:inline-block;background:#4f46e5;color:#ffffff;text-decoration:none;font-weight:600;padding:12px 24px;border-radius:8px">%s</a></td></tr>
</table></td></tr></table></body></html>`, e(intro), trs.String(), statusColor, e(status), e(r.Link), e(button))
	return Message{To: to, Subject: subject, Text: text.String(), HTML: body}
}

// truncate shortens s to n runes (with an ellipsis), single line.
func truncate(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n-1]) + "…"
}

// ReportReply: notification to moderators/admins that a reporter answered in the conversation on their report
// (German/English per recipient). Contains the question text, the reporter's name, the outcome and the reply.
type ReportReply struct {
	Lang         string // de | en
	TenantName   string
	Question     string // question text in the recipient's language
	ReporterName string
	Outcome      string // message | resolved | still_broken
	Body         string
	Link         string // admin reports tab
}

func (r ReportReply) Message(to string) Message {
	en := r.Lang == "en"
	outcomes := map[string][2]string{
		"message":      {"Antwort", "reply"},
		"resolved":     {"Problem behoben", "problem fixed"},
		"still_broken": {"Problem besteht weiterhin", "problem persists"},
	}
	o, ok := outcomes[r.Outcome]
	if !ok {
		o = outcomes["message"]
	}
	outcome := o[0]
	if en {
		outcome = o[1]
	}
	body := strings.TrimSpace(r.Body)
	if body == "" {
		body = "—"
	}
	var subject, intro, button string
	var labels [4]string
	if en {
		subject = fmt.Sprintf("Reply to a question report (%s): %s", outcome, truncate(r.Question, 60))
		intro = fmt.Sprintf("%s replied to the follow-up on a question report in TeamGuess (%s).", r.ReporterName, r.TenantName)
		labels = [4]string{"Question", "Outcome", "Message", "From"}
		button = "Open reports"
	} else {
		subject = fmt.Sprintf("Antwort auf eine Fragenmeldung (%s): %s", outcome, truncate(r.Question, 60))
		intro = fmt.Sprintf("%s hat in TeamGuess (%s) auf die Rückfrage zu einer Fragenmeldung geantwortet.", r.ReporterName, r.TenantName)
		labels = [4]string{"Frage", "Ergebnis", "Nachricht", "Von"}
		button = "Meldungen öffnen"
	}
	rows := [][2]string{{labels[0], r.Question}, {labels[1], outcome}, {labels[2], body}, {labels[3], r.ReporterName}}
	var text strings.Builder
	text.WriteString(intro + "\n\n")
	for _, row := range rows {
		text.WriteString(row[0] + ": " + row[1] + "\n")
	}
	text.WriteString("\n" + r.Link + "\n\n– TeamGuess")
	e := html.EscapeString
	var trs strings.Builder
	for _, row := range rows {
		trs.WriteString(fmt.Sprintf(`<tr><td style="font-size:13px;color:#6b7080;padding:4px 12px 4px 0;vertical-align:top;white-space:nowrap">%s</td>`+
			`<td style="font-size:14px;padding:4px 0;white-space:pre-wrap">%s</td></tr>`, e(row[0]), e(row[1])))
	}
	htmlBody := fmt.Sprintf(`<!doctype html><html><body style="margin:0;padding:0;background:#f4f4f7;font-family:-apple-system,Segoe UI,Roboto,Helvetica,Arial,sans-serif;color:#1f2330">
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:#f4f4f7;padding:32px 12px"><tr><td align="center">
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="max-width:560px;background:#ffffff;border-radius:12px;padding:32px">
<tr><td style="font-size:20px;font-weight:700;padding-bottom:16px">TeamGuess</td></tr>
<tr><td style="font-size:15px;line-height:1.5;padding-bottom:20px">%s</td></tr>
<tr><td><table role="presentation" cellpadding="0" cellspacing="0">%s</table></td></tr>
<tr><td style="padding-top:24px"><a href="%s" style="display:inline-block;background:#4f46e5;color:#ffffff;text-decoration:none;font-weight:600;padding:12px 24px;border-radius:8px">%s</a></td></tr>
</table></td></tr></table></body></html>`, e(intro), trs.String(), e(r.Link), e(button))
	return Message{To: to, Subject: subject, Text: text.String(), HTML: htmlBody}
}
