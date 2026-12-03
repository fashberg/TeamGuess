package mailer

import (
	"fmt"
	"html"
	"strings"
)

// LoginCode: email with a 6-digit code and sign-in link (first sign-in or password reset).
type LoginCode struct {
	Lang       string // de | en
	TenantName string
	PIN        string
	Link       string
	Minutes    int
	Reset      bool // password reset (account already has a password)
	// Purpose: "" = sign-in / setup code (with link); CodeLogin = second step of a password login with a weak
	// password; CodeConfirm = confirming a security change in the profile. Both without a link.
	Purpose string
}

const (
	CodeLogin   = "login"
	CodeConfirm = "confirm"
)

func (l LoginCode) Message(to string) Message {
	en := l.Lang == "en"
	var subject, intro, codeLabel, linkLabel, button, validity, ignore string
	if en {
		subject = fmt.Sprintf("Your TeamGuess code: %s", l.PIN)
		intro = fmt.Sprintf("Use this code to sign in to TeamGuess (%s).", l.TenantName)
		switch l.Purpose {
		case CodeLogin:
			subject = fmt.Sprintf("Your TeamGuess sign-in code: %s", l.PIN)
			intro = fmt.Sprintf("You signed in to TeamGuess (%s) with your password. Because the password is weak, please also enter this code.", l.TenantName)
		case CodeConfirm:
			subject = fmt.Sprintf("Confirm your TeamGuess security settings – code %s", l.PIN)
			intro = fmt.Sprintf("Use this code to confirm a change to your sign-in settings in TeamGuess (%s).", l.TenantName)
		}
		if l.Reset {
			subject = fmt.Sprintf("Reset your TeamGuess password – code %s", l.PIN)
			intro = fmt.Sprintf("Use this code to reset your TeamGuess password (%s).", l.TenantName)
		}
		codeLabel, linkLabel, button = "Your code", "Or open this link:", "Continue"
		validity = fmt.Sprintf("The code is valid for %d minutes and can only be used once.", l.Minutes)
		ignore = "If you did not request this, you can ignore this email."
	} else {
		subject = fmt.Sprintf("Dein TeamGuess-Code: %s", l.PIN)
		intro = fmt.Sprintf("Mit diesem Code meldest du dich bei TeamGuess (%s) an.", l.TenantName)
		switch l.Purpose {
		case CodeLogin:
			subject = fmt.Sprintf("Dein TeamGuess-Anmeldecode: %s", l.PIN)
			intro = fmt.Sprintf("Du hast dich bei TeamGuess (%s) mit deinem Passwort angemeldet. Weil das Passwort schwach ist, gib bitte zusätzlich diesen Code ein.", l.TenantName)
		case CodeConfirm:
			subject = fmt.Sprintf("TeamGuess-Sicherheitseinstellungen bestätigen – Code %s", l.PIN)
			intro = fmt.Sprintf("Mit diesem Code bestätigst du eine Änderung deiner Anmeldeeinstellungen bei TeamGuess (%s).", l.TenantName)
		}
		if l.Reset {
			subject = fmt.Sprintf("TeamGuess-Passwort zurücksetzen – Code %s", l.PIN)
			intro = fmt.Sprintf("Mit diesem Code setzt du dein TeamGuess-Passwort (%s) zurück.", l.TenantName)
		}
		codeLabel, linkLabel, button = "Dein Code", "Oder öffne diesen Link:", "Weiter"
		validity = fmt.Sprintf("Der Code ist %d Minuten gültig und kann nur einmal verwendet werden.", l.Minutes)
		ignore = "Falls du das nicht angefordert hast, kannst du diese E-Mail ignorieren."
	}
	e := html.EscapeString
	if l.Link == "" { // code only
		text := strings.Join([]string{intro, "", codeLabel + ": " + l.PIN, "", validity, ignore, "", "– TeamGuess"}, "\n")
		body := cardHTML(fmt.Sprintf(`<tr><td style="font-size:15px;line-height:1.5;padding-bottom:20px">%s</td></tr>
<tr><td style="font-size:13px;color:#6b7080;padding-bottom:6px">%s</td></tr>
<tr><td style="font-size:32px;font-weight:700;letter-spacing:8px;font-family:Consolas,Menlo,monospace;padding-bottom:24px">%s</td></tr>
<tr><td style="font-size:12px;color:#6b7080;line-height:1.5">%s<br>%s</td></tr>`, e(intro), e(codeLabel), e(l.PIN), e(validity), e(ignore)))
		return Message{To: to, Subject: subject, Text: text, HTML: body}
	}
	text := strings.Join([]string{intro, "", codeLabel + ": " + l.PIN, "", linkLabel, l.Link, "", validity, ignore, "", "– TeamGuess"}, "\n")
	body := cardHTML(fmt.Sprintf(`<tr><td style="font-size:15px;line-height:1.5;padding-bottom:20px">%s</td></tr>
<tr><td style="font-size:13px;color:#6b7080;padding-bottom:6px">%s</td></tr>
<tr><td style="font-size:32px;font-weight:700;letter-spacing:8px;font-family:Consolas,Menlo,monospace;padding-bottom:24px">%s</td></tr>
%s
<tr><td style="font-size:12px;color:#6b7080;line-height:1.5">%s<br>%s<br><br>%s<br><a href="%s" style="color:#4f46e5;word-break:break-all">%s</a></td></tr>`,
		e(intro), e(codeLabel), e(l.PIN), buttonRow(l.Link, button), e(validity), e(ignore), e(linkLabel), e(l.Link), e(l.Link)))
	return Message{To: to, Subject: subject, Text: text, HTML: body}
}

// cardHTML: the shared mail layout (grey background, white 480 px card, "TeamGuess" heading); rows are <tr>s.
func cardHTML(rows string) string {
	return `<!doctype html><html><body style="margin:0;padding:0;background:#f4f4f7;font-family:-apple-system,Segoe UI,Roboto,Helvetica,Arial,sans-serif;color:#1f2330">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#f4f4f7;padding:32px 12px"><tr><td align="center">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:480px;background:#ffffff;border-radius:12px;padding:32px">
<tr><td style="font-size:20px;font-weight:700;padding-bottom:16px">TeamGuess</td></tr>
` + rows + `
</table></td></tr></table></body></html>`
}

// buttonRow: a call-to-action button row (link and label are escaped here).
func buttonRow(link, label string) string {
	return fmt.Sprintf(`<tr><td style="padding-bottom:24px"><a href="%s" style="display:inline-block;background:#4f46e5;color:#ffffff;text-decoration:none;font-weight:600;padding:12px 24px;border-radius:8px">%s</a></td></tr>`,
		html.EscapeString(link), html.EscapeString(label))
}

// Invitation: an admin added a person (manual tenant) and invites them – button to the personal one-time link,
// where they set their password and are signed in (no extra email code).
type Invitation struct {
	Lang        string // de | en
	InviterName string
	TenantName  string
	Email       string // the invited address (they sign in with it)
	Link        string // personal invite link (<tenant URL>/invite/<token>)
	Days        int    // validity of the link
	Family      bool   // family edition: family wording instead of colleagues
}

func (v Invitation) Message(to string) Message {
	var subject, intro, about, how, button, linkLabel, ignore string
	if v.Lang == "en" {
		subject = fmt.Sprintf("%s invited you to TeamGuess (%s)", v.InviterName, v.TenantName)
		about = "TeamGuess is a quiz game for getting to know your colleagues – names, faces, teams and more."
		if v.Family {
			about = "TeamGuess is a quiz game for getting to know your family and relatives – names, faces, family ties and more."
		}
		how = fmt.Sprintf("Open your personal link and choose a password – that's it, no extra code needed. Afterwards you sign in with your email address %s and this password. The link works once and is valid for %d days.", v.Email, v.Days)
		button, linkLabel = "Accept invitation", "Or open this link:"
		ignore = "If you don't know what this is about, you can ignore this email."
	} else {
		subject = fmt.Sprintf("%s hat dich zu TeamGuess (%s) eingeladen", v.InviterName, v.TenantName)
		about = "TeamGuess ist ein Quiz, mit dem du deine Kolleginnen und Kollegen besser kennenlernst – Namen, Gesichter, Teams und mehr."
		if v.Family {
			about = "TeamGuess ist ein Quiz, mit dem du deine Familie und Verwandtschaft besser kennenlernst – Namen, Gesichter, Verwandtschaft und mehr."
		}
		how = fmt.Sprintf("Öffne deinen persönlichen Link und lege ein Passwort fest – fertig, ganz ohne zusätzlichen Code. Danach meldest du dich mit deiner E-Mail-Adresse %s und diesem Passwort an. Der Link funktioniert einmal und ist %d Tage gültig.", v.Email, v.Days)
		button, linkLabel = "Einladung annehmen", "Oder öffne diesen Link:"
		ignore = "Falls du nicht weißt, worum es geht, kannst du diese E-Mail ignorieren."
	}
	intro = subject + "."
	text := strings.Join([]string{intro, "", about, "", how, "", v.Link, "", ignore, "", "– TeamGuess"}, "\n")
	e := html.EscapeString
	body := cardHTML(fmt.Sprintf(`<tr><td style="font-size:15px;line-height:1.5;padding-bottom:12px;font-weight:600">%s</td></tr>
<tr><td style="font-size:15px;line-height:1.5;padding-bottom:12px">%s</td></tr>
<tr><td style="font-size:15px;line-height:1.5;padding-bottom:20px">%s</td></tr>
%s
<tr><td style="font-size:12px;color:#6b7080;line-height:1.5">%s<br><a href="%s" style="color:#4f46e5;word-break:break-all">%s</a><br><br>%s</td></tr>`,
		e(intro), e(about), e(how), buttonRow(v.Link, button), e(linkLabel), e(v.Link), e(v.Link), e(ignore)))
	return Message{To: to, Subject: subject, Text: text, HTML: body}
}
