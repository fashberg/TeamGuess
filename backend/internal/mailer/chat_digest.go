package mailer

import (
	"fmt"
	"html"
	"strings"
)

// ChatDigest: the daily email about unread chat messages (at most one per day and user, api/chat_mail.go). It
// contains the number of unread messages and the senders' names only – never message contents. The wording works
// for both editions (no colleague/family terms).
type ChatDigest struct {
	Lang         string // de | en
	TenantName   string
	Count        int      // unread messages
	Senders      []string // display names, most recent first
	Link         string   // the chat list (<tenant URL>/chat)
	SettingsLink string   // settings page (turn the email off)
}

// chatDigestMaxNames: names listed before "and N more".
const chatDigestMaxNames = 5

func (d ChatDigest) Message(to string) Message {
	en := d.Lang == "en"
	names := d.Senders
	more := 0
	if len(names) > chatDigestMaxNames {
		more = len(names) - chatDigestMaxNames
		names = names[:chatDigestMaxNames]
	}
	var subject, intro, button, footer, settingsLabel string
	list := joinNames(names, en)
	if more > 0 {
		list = strings.Join(names, ", ")
	}
	if en {
		if more > 0 {
			list += fmt.Sprintf(" and %d more", more)
		}
		if d.Count == 1 {
			subject = "You have an unread message on TeamGuess"
			intro = fmt.Sprintf("You have 1 unread chat message in TeamGuess (%s) from %s.", d.TenantName, list)
		} else {
			subject = fmt.Sprintf("You have %d unread messages on TeamGuess", d.Count)
			intro = fmt.Sprintf("You have %d unread chat messages in TeamGuess (%s) from %s.", d.Count, d.TenantName, list)
		}
		button = "Open chat"
		footer = "You get this email at most once a day while chat messages are waiting for you."
		settingsLabel = "Turn it off in the settings"
	} else {
		if more > 0 {
			list += fmt.Sprintf(" und %d weiteren", more)
		}
		if d.Count == 1 {
			subject = "Du hast eine ungelesene Nachricht bei TeamGuess"
			intro = fmt.Sprintf("Du hast 1 ungelesene Chat-Nachricht bei TeamGuess (%s) von %s.", d.TenantName, list)
		} else {
			subject = fmt.Sprintf("Du hast %d ungelesene Nachrichten bei TeamGuess", d.Count)
			intro = fmt.Sprintf("Du hast %d ungelesene Chat-Nachrichten bei TeamGuess (%s) von %s.", d.Count, d.TenantName, list)
		}
		button = "Zum Chat"
		footer = "Du bekommst diese E-Mail höchstens einmal am Tag, solange Chat-Nachrichten auf dich warten."
		settingsLabel = "In den Einstellungen abschalten"
	}
	text := strings.Join([]string{intro, "", button + ": " + d.Link, "", footer, settingsLabel + ": " + d.SettingsLink, "", "– TeamGuess"}, "\n")
	e := html.EscapeString
	body := cardHTML(fmt.Sprintf(`<tr><td style="font-size:15px;line-height:1.5;padding-bottom:20px">%s</td></tr>
%s
<tr><td style="font-size:12px;color:#6b7080;line-height:1.5">%s<br><a href="%s" style="color:#4f46e5">%s</a></td></tr>`,
		e(intro), buttonRow(d.Link, button), e(footer), e(d.SettingsLink), e(settingsLabel)))
	return Message{To: to, Subject: subject, Text: text, HTML: body}
}

// joinNames: "A", "A and B", "A, B and C" (German: "und").
func joinNames(names []string, en bool) string {
	and := " und "
	if en {
		and = " and "
	}
	switch len(names) {
	case 0:
		return "—"
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + and + names[len(names)-1]
}
