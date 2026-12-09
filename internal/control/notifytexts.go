package control

import (
	"strconv"
	"strings"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/lang"
)

// phrase is a text of the mails about problems, in every language: parts
// read one after the other (each text in noticeTexts brings its own spaces
// and line breaks). A notice is found once and mailed to several admins,
// each in their language (store.Admin.Language).
type phrase []phrasePart

type phrasePart struct {
	key string
	// params are names and values; a value is a string, or a func of the
	// language for what reads differently (days, sizes, dates).
	params []any
}

// words is the phrase of key with params (name, value, …).
func words(key string, params ...any) phrase {
	if _, ok := noticeTexts[key]; !ok {
		panic("notice text " + key + " is missing")
	}
	return phrase{{key: key, params: params}}
}

// and is p followed by o.
func (p phrase) and(o phrase) phrase {
	return append(append(phrase{}, p...), o...)
}

// in is the phrase in t.
func (p phrase) in(t lang.Tag) string {
	var b strings.Builder
	for _, part := range p {
		params := make([]string, len(part.params))
		for i, v := range part.params {
			switch v := v.(type) {
			case string:
				params[i] = v
			case func(lang.Tag) string:
				params[i] = v(t)
			default:
				panic("notice text " + part.key + ": a value that is not a string")
			}
		}
		b.WriteString(noticeTexts.Text(t, part.key, params...))
	}
	return b.String()
}

// days is "1 day", "3 days" in the language ("1 Tag", "3 Tagen": German
// uses it after in/seit/für, all with the dative).
func days(n int) func(lang.Tag) string {
	return func(t lang.Tag) string {
		if t == lang.German {
			return strconv.Itoa(n) + " " + lang.Plural(n, "Tag", "Tagen")
		}
		return strconv.Itoa(n) + " " + lang.Plural(n, "day", "days")
	}
}

// size is a size in the language ("1.5 GB", "1,5 GB").
func size(n int64) func(lang.Tag) string {
	return func(t lang.Tag) string { return t.Size(n) }
}

// day is a date in the language ("2 January 2006", "2. Januar 2006").
func day(d time.Time) func(lang.Tag) string {
	return func(t lang.Tag) string { return t.Date(d) }
}

// messages is "1 message is", "3 messages are" in the language.
func messages(n int) func(lang.Tag) string {
	return func(t lang.Tag) string {
		if t == lang.German {
			return strconv.Itoa(n) + " " + lang.Plural(n, "Mail wartet", "Mails warten")
		}
		return strconv.Itoa(n) + " " + lang.Plural(n, "message is", "messages are")
	}
}

// waitedFor is how long something waited, in hours below two days, else
// in days ("14 hours", "3 days"; German "14 Stunden", "3 Tagen").
func waitedFor(d time.Duration) func(lang.Tag) string {
	if d < 48*time.Hour {
		h := max(int(d.Hours()), 1)
		return func(t lang.Tag) string {
			if t == lang.German {
				return strconv.Itoa(h) + " " + lang.Plural(h, "Stunde", "Stunden")
			}
			return strconv.Itoa(h) + " " + lang.Plural(h, "hour", "hours")
		}
	}
	return days(int(d.Hours() / 24))
}

// tlsResultWords says what a result type of RFC 8460 means, in the
// language (tlsResultText in English).
func tlsResultWords(result string) func(lang.Tag) string {
	return func(t lang.Tag) string {
		key := "tls_result_" + result
		switch result {
		case "tlsa-invalid", "dnssec-invalid", "dane-required":
			key = "tls_result_dane"
		}
		if _, ok := noticeTexts[key]; !ok {
			return "“" + result + "”"
		}
		return noticeTexts.Text(t, key)
	}
}

// noticeTexts are the texts of the mails about problems (notify.go).
var noticeTexts = lang.Catalog{
	"listed_title": {
		lang.English: "The server's address {address} is on a blocklist",
		lang.German:  "Die Adresse {address} des Servers steht auf einer Liste von Spam-Absendern",
	},
	"listed_text": {
		lang.English: "The address {address} is listed in {lists}. Many receivers refuse mail from listed addresses. The website of each list tells why an address is listed and how to have it removed; the status page shows what the lists answered.",
		lang.German:  "Die Adresse {address} steht auf {lists}. Viele Empfänger lehnen Mails von gelisteten Adressen ab. Auf der Website jeder Liste steht, warum eine Adresse gelistet ist und wie sie wieder entfernt wird; die Statusseite zeigt, was die Listen geantwortet haben.",
	},
	"tls_title": {
		lang.English: "Mail to {domain} could not always be delivered encrypted",
		lang.German:  "Mails an {domain} konnten nicht immer verschlüsselt zugestellt werden",
	},
	"tls_text": {
		lang.English: "Other servers reported that {failed} of {total} connections to {domain} in the last few days could not be encrypted.",
		lang.German:  "Andere Server haben gemeldet, dass {failed} von {total} Verbindungen zu {domain} in den letzten Tagen nicht verschlüsselt werden konnten.",
	},
	"tls_most_often": {
		lang.English: " Most often: {result}.",
		lang.German:  " Am häufigsten: {result}.",
	},
	"tls_enforced": {
		lang.English: " Senders that follow the domain's policy do not deliver mail then.",
		lang.German:  " Absender, die der Richtlinie der Domain folgen, stellen dann keine Mails zu.",
	},
	"tls_settings": {
		lang.English: " The domain's settings list what they reported.",
		lang.German:  " Die Einstellungen der Domain listen, was sie gemeldet haben.",
	},
	"tls_result_starttls-not-supported":    {lang.English: "the server did not offer encryption", lang.German: "der Server hat keine Verschlüsselung angeboten"},
	"tls_result_certificate-host-mismatch": {lang.English: "the certificate was for another name", lang.German: "das Zertifikat galt für einen anderen Namen"},
	"tls_result_certificate-expired":       {lang.English: "the certificate had expired", lang.German: "das Zertifikat war abgelaufen"},
	"tls_result_certificate-not-trusted":   {lang.English: "the certificate was not trusted", lang.German: "dem Zertifikat wurde nicht vertraut"},
	"tls_result_validation-failure":        {lang.English: "the certificate could not be checked", lang.German: "das Zertifikat konnte nicht geprüft werden"},
	"tls_result_sts-policy-fetch-error":    {lang.English: "the policy for encrypted delivery could not be fetched", lang.German: "die Richtlinie für verschlüsselte Zustellung konnte nicht abgerufen werden"},
	"tls_result_sts-policy-invalid":        {lang.English: "the policy for encrypted delivery was not valid", lang.German: "die Richtlinie für verschlüsselte Zustellung war nicht gültig"},
	"tls_result_sts-webpki-invalid":        {lang.English: "the policy for encrypted delivery was served with a certificate that is not trusted", lang.German: "die Richtlinie für verschlüsselte Zustellung kam mit einem Zertifikat, dem nicht vertraut wird"},
	"tls_result_dane":                      {lang.English: "the server's DANE records did not fit", lang.German: "die DANE-Einträge des Servers passten nicht"},
	"since": {
		lang.English: "\n\nThis has been the case since {date}.",
		lang.German:  "\n\nDas ist seit dem {date} so.",
	},
	"cert_expired_title": {
		lang.English: "The certificate of {host} has expired",
		lang.German:  "Das Zertifikat von {host} ist abgelaufen",
	},
	"cert_expired_title_server": {
		lang.English: "The certificate of the mail server has expired",
		lang.German:  "Das Zertifikat des Mailservers ist abgelaufen",
	},
	"cert_expired_text": {
		lang.English: "Mail programs cannot connect securely any more, and other servers may stop delivering mail. The status page shows what stands in the way of a new certificate.",
		lang.German:  "Mailprogramme können sich nicht mehr sicher verbinden, und andere Server stellen vielleicht keine Mails mehr zu. Die Statusseite zeigt, was einem neuen Zertifikat im Weg steht.",
	},
	"cert_expiring_title": {
		lang.English: "The certificate of {host} expires in {days}",
		lang.German:  "Das Zertifikat von {host} läuft in {days} ab",
	},
	"cert_expiring_title_server": {
		lang.English: "The certificate of the mail server expires in {days}",
		lang.German:  "Das Zertifikat des Mailservers läuft in {days} ab",
	},
	"cert_expiring_text": {
		lang.English: "It should have been renewed already. Once it expires, mail programs cannot connect securely. The status page shows what stands in the way of a new certificate.",
		lang.German:  "Es hätte schon erneuert werden sollen. Sobald es abläuft, können sich Mailprogramme nicht mehr sicher verbinden. Die Statusseite zeigt, was einem neuen Zertifikat im Weg steht.",
	},
	"disk_full_title": {
		lang.English: "The server's disk is full: new mail is refused",
		lang.German:  "Die Festplatte des Servers ist voll: Neue Mails werden abgelehnt",
	},
	"disk_full_text": {
		lang.English: "Only {free} are free; the server needs at least {need} to accept mail. Other servers keep trying for a few days, then they give up and the mail is lost. Free space on the server or give it a larger disk.",
		lang.German:  "Nur {free} sind frei; der Server braucht mindestens {need}, um Mails anzunehmen. Andere Server versuchen es ein paar Tage lang weiter, dann geben sie auf und die Mails sind verloren. Schaff Platz auf dem Server oder gib ihm eine größere Festplatte.",
	},
	"disk_low_title": {
		lang.English: "The server's disk is nearly full",
		lang.German:  "Die Festplatte des Servers ist fast voll",
	},
	"disk_low_text": {
		lang.English: "Only {free} are free. Below {need} the server refuses new mail. Free space on the server or give it a larger disk.",
		lang.German:  "Nur {free} sind frei. Unter {need} lehnt der Server neue Mails ab. Schaff Platz auf dem Server oder gib ihm eine größere Festplatte.",
	},
	"backup_failed_title": {
		lang.English: "A backup to {target} failed",
		lang.German:  "Eine Sicherung an {target} ist fehlgeschlagen",
	},
	"backup_failed_text": {
		lang.English: "The newest backup did not work. Until a backup works, the server's data is not backed up to this place.",
		lang.German:  "Die neueste Sicherung hat nicht funktioniert. Bis eine Sicherung funktioniert, werden die Daten des Servers nicht an diesen Ort gesichert.",
	},
	"backup_failed_text_reason": {
		lang.English: "The newest backup did not work: {reason}. Until a backup works, the server's data is not backed up to this place.",
		lang.German:  "Die neueste Sicherung hat nicht funktioniert: {reason}. Bis eine Sicherung funktioniert, werden die Daten des Servers nicht an diesen Ort gesichert.",
	},
	"backup_overdue_title": {
		lang.English: "No backup to {target} for {days}",
		lang.German:  "Seit {days} keine Sicherung an {target}",
	},
	"backup_overdue_text": {
		lang.English: "No backup to this place has worked for more than {days}.",
		lang.German:  "Seit mehr als {days} hat keine Sicherung an diesen Ort funktioniert.",
	},
	"backup_overdue_last": {
		lang.English: " The last one that worked was on {date}.",
		lang.German:  " Die letzte, die funktioniert hat, war am {date}.",
	},
	"backup_overdue_none": {
		lang.English: " None has worked yet.",
		lang.German:  " Bisher hat noch keine funktioniert.",
	},
	"blocked_title": {
		lang.English: "Sending from {address} was blocked",
		lang.German:  "Das Senden von {address} wurde gesperrt",
	},
	"blocked_text": {
		lang.English: "OwnMail stopped it from sending. Mail to it still arrives. If its password may have been stolen, change it; then allow sending again on the mailbox's page.",
		lang.German:  "OwnMail hat das Senden gestoppt. Mails an das Postfach kommen weiter an. Wenn sein Passwort gestohlen worden sein könnte, ändere es; erlaube dann auf der Seite des Postfachs wieder das Senden.",
	},
	"blocked_text_reason": {
		lang.English: "OwnMail stopped it from sending: it {reason}. Mail to it still arrives. If its password may have been stolen, change it; then allow sending again on the mailbox's page.",
		lang.German:  "OwnMail hat das Senden gestoppt (Grund: {reason}). Mails an das Postfach kommen weiter an. Wenn sein Passwort gestohlen worden sein könnte, ändere es; erlaube dann auf der Seite des Postfachs wieder das Senden.",
	},
	"own_cert_expired_text": {
		lang.English: "Mail programs of {domain} are told to use {server} until there is a new one; programs set up with {host} cannot connect securely.",
		lang.German:  "Mailprogrammen von {domain} wird gesagt, {server} zu nutzen, bis es ein neues gibt; Programme, die mit {host} eingerichtet sind, können sich nicht sicher verbinden.",
	},
	"own_cert_expiring_text": {
		lang.English: "It should have been renewed already. Check that {host} still points to this server; once the certificate expires, programs set up with that name cannot connect securely.",
		lang.German:  "Es hätte schon erneuert werden sollen. Prüfe, ob {host} noch auf diesen Server zeigt; sobald das Zertifikat abläuft, können sich Programme, die mit diesem Namen eingerichtet sind, nicht mehr sicher verbinden.",
	},
	"dns_title": {
		lang.English: "DNS records of {domain} need attention",
		lang.German:  "Die DNS-Einträge von {domain} brauchen Aufmerksamkeit",
	},
	"dns_text": {
		lang.English: "Some records at the domain's DNS provider are missing or have another value than this server needs.\n",
		lang.German:  "Einige Einträge beim DNS-Anbieter der Domain fehlen oder haben einen anderen Wert, als dieser Server braucht.\n",
	},
	"dns_text_list": {
		lang.English: "Some records at the domain's DNS provider are missing or have another value than this server needs:\n",
		lang.German:  "Einige Einträge beim DNS-Anbieter der Domain fehlen oder haben einen anderen Wert, als dieser Server braucht:\n",
	},
	"dns_missing": {
		lang.English: "  - {type} record {name}: missing\n",
		lang.German:  "  - {type}-Eintrag {name}: fehlt\n",
	},
	"dns_different": {
		lang.English: "  - {type} record {name}: another value\n",
		lang.German:  "  - {type}-Eintrag {name}: anderer Wert\n",
	},
	"dns_text_end": {
		lang.English: "Until they are right, mail to or from the domain may not arrive or may be taken for spam. The domain's page lists the values to enter.",
		lang.German:  "Solange sie nicht stimmen, kommen Mails an oder von der Domain vielleicht nicht an oder werden für Spam gehalten. Die Seite der Domain listet die einzutragenden Werte.",
	},
	"reason": {
		lang.English: " ({reason})",
		lang.German:  " ({reason})",
	},
	"mail_host_title": {
		lang.English: "DNS records of the mail server {host} need attention",
		lang.German:  "Die DNS-Einträge des Mailservers {host} brauchen Aufmerksamkeit",
	},
	"mail_host_text": {
		lang.English: "Some records of {host} at its DNS provider are missing or have another value than this server needs:\n",
		lang.German:  "Einige Einträge von {host} bei seinem DNS-Anbieter fehlen oder haben einen anderen Wert, als dieser Server braucht:\n",
	},
	"mail_host_text_end": {
		lang.English: "Until they are right, mail programs and other servers may not find this server, and mail from it may be refused or taken for spam. The status page lists the values to enter.",
		lang.German:  "Solange sie nicht stimmen, finden Mailprogramme und andere Server diesen Server vielleicht nicht, und Mails von ihm werden vielleicht abgelehnt oder für Spam gehalten. Die Statusseite listet die einzutragenden Werte.",
	},
	"ptr_title": {
		lang.English: "The server's address does not answer with the name {host}",
		lang.German:  "Die Adresse des Servers antwortet nicht mit dem Namen {host}",
	},
	"ptr_text": {
		lang.English: "The address {addresses} answers with another name than {host} (its reverse name). Many receivers refuse mail from such an address or take it for spam. Only the hosting provider can set it; this sometimes changes when the server moves or is set up again. Ask your hosting provider to set the reverse name of {addresses} to {host}.",
		lang.German:  "Die Adresse {addresses} antwortet mit einem anderen Namen als {host} (ihr Reverse-Name). Viele Empfänger lehnen Mails von einer solchen Adresse ab oder halten sie für Spam. Nur der Hosting-Anbieter kann ihn setzen; das ändert sich manchmal, wenn der Server umzieht oder neu aufgesetzt wird. Bitte deinen Hosting-Anbieter, den Reverse-Namen von {addresses} auf {host} zu setzen.",
	},
	"outbound_title": {
		lang.English: "Outgoing port 25 is blocked: mail cannot leave the server",
		lang.German:  "Ausgehender Port 25 ist gesperrt: Mails können den Server nicht verlassen",
	},
	"outbound_text": {
		lang.English: "Connections from this server to port 25 of other mail servers do not get through, so mail to other servers waits in the queue and goes back to its sender after 5 days. Hosting providers block the port, sometimes later after a complaint or a change of plan. Ask yours to unblock it, or send through a relay (in the settings).",
		lang.German:  "Verbindungen von diesem Server zu Port 25 anderer Mailserver kommen nicht durch, deshalb warten Mails an andere Server in der Warteschlange und gehen nach 5 Tagen an ihren Absender zurück. Hosting-Anbieter sperren den Port, manchmal auch später nach einer Beschwerde oder einem Tarifwechsel. Bitte deinen Anbieter, ihn freizugeben, oder sende über ein Relay (in den Einstellungen).",
	},
	"relay_title": {
		lang.English: "Mail cannot get through the relay {relay}",
		lang.German:  "Mails kommen nicht über das Relay {relay} hinaus",
	},
	"relay_text": {
		lang.English: "This server could not connect and sign in to the relay {relay}. Mail to other servers waits in the queue until it can, and goes back to its sender after 5 days. A wrong or expired password is the usual reason; check the relay in the settings and test it there.",
		lang.German:  "Dieser Server konnte sich nicht mit dem Relay {relay} verbinden und anmelden. Mails an andere Server warten in der Warteschlange, bis das geht, und gehen nach 5 Tagen an ihren Absender zurück. Meist ist das Passwort falsch oder abgelaufen; prüfe das Relay in den Einstellungen und teste es dort.",
	},
	"queue_title": {
		lang.English: "Mail to other servers is piling up in the queue",
		lang.German:  "Mails an andere Server stauen sich in der Warteschlange",
	},
	"queue_text": {
		lang.English: "{count} waiting to be delivered to other servers.",
		lang.German:  "{count} darauf, an andere Server zugestellt zu werden.",
	},
	"queue_oldest": {
		lang.English: " The oldest has been waiting for {waited}.",
		lang.German:  " Die älteste wartet seit {waited}.",
	},
	"queue_text_end": {
		lang.English: " Mail that cannot be delivered within 5 days goes back to its sender. The status page shows whether outgoing port 25, the relay or the server's reverse name stands in the way.",
		lang.German:  " Mails, die nicht innerhalb von 5 Tagen zugestellt werden können, gehen an ihren Absender zurück. Die Statusseite zeigt, ob ausgehender Port 25, das Relay oder der Reverse-Name des Servers im Weg steht.",
	},
	"listeners_title": {
		lang.English: "Some ports of the mail service do not work",
		lang.German:  "Einige Ports des Mail-Dienstes funktionieren nicht",
	},
	"listeners_text": {
		lang.English: "The mail service could not open these ports: {ports}. Mail programs or other servers cannot connect there. Another program may be using the port, or the server was started with other settings; the status page shows the details.",
		lang.German:  "Der Mail-Dienst konnte diese Ports nicht öffnen: {ports}. Mailprogramme oder andere Server können sich dort nicht verbinden. Vielleicht nutzt ein anderes Programm den Port, oder der Server wurde mit anderen Einstellungen gestartet; die Statusseite zeigt die Einzelheiten.",
	},
	"subject_many": {
		lang.English: "{count} things on {host} need your attention",
		lang.German:  "{count} Dinge auf {host} brauchen deine Aufmerksamkeit",
	},
	"hello": {
		lang.English: "Hello,\n\n",
		lang.German:  "Hallo,\n\n",
	},
	"intro_one": {
		lang.English: "something on {host} needs your attention.\n\n",
		lang.German:  "etwas auf {host} braucht deine Aufmerksamkeit.\n\n",
	},
	"intro_many": {
		lang.English: "some things on {host} need your attention.\n\n",
		lang.German:  "einige Dinge auf {host} brauchen deine Aufmerksamkeit.\n\n",
	},
	"footer_server": {
		lang.English: "You get this mail because you manage {host}. While a problem lasts, you are reminded once a week. To get no more of these mails, turn them off here:\n",
		lang.German:  "Du bekommst diese Mail, weil du {host} verwaltest. Solange ein Problem besteht, wirst du einmal pro Woche erinnert. Wenn du diese Mails nicht mehr bekommen möchtest, schalte sie hier aus:\n",
	},
	"footer_domains": {
		lang.English: "You get this mail because you manage {domains} on {host}. While a problem lasts, you are reminded once a week. To get no more of these mails, turn them off here:\n",
		lang.German:  "Du bekommst diese Mail, weil du {domains} auf {host} verwaltest. Solange ein Problem besteht, wirst du einmal pro Woche erinnert. Wenn du diese Mails nicht mehr bekommen möchtest, schalte sie hier aus:\n",
	},
}

// backupReason is the stored reason of a failed backup run (English, from
// backupRunMessage) in the language: the reasons are a fixed set, so they
// are looked up; anything else stays as it is.
func backupReason(english string) func(lang.Tag) string {
	return func(t lang.Tag) string {
		if t != lang.German {
			return english
		}
		if de, ok := germanBackupReason(english); ok {
			return de
		}
		if rest, ok := strings.CutPrefix(english, pruneFailedPrefix); ok {
			if de, ok := germanBackupReason(rest); ok {
				return "Die Sicherung hat funktioniert, aber alte Sicherungen konnten nicht entfernt werden: " + de
			}
		}
		return english
	}
}

// pruneFailedPrefix starts the message of a run whose clean-up failed for a
// known reason (backupRunMessage).
const pruneFailedPrefix = "the backup worked, but old backups could not be removed: "

func germanBackupReason(english string) (string, bool) {
	switch english {
	case backupRunMessage(codeUnknown, ""):
		return "Die Sicherung ist fehlgeschlagen; die Einzelheiten stehen im Server-Log", true
	case backupRunMessage(codePruneFailed, ""):
		return "Die Sicherung hat funktioniert, aber alte Sicherungen konnten nicht entfernt werden; die Einzelheiten stehen im Server-Log", true
	}
	for code, p := range targetProblems {
		if p.msg == english {
			de, ok := germanTargetProblems[code]
			return de, ok
		}
	}
	if _, msg := targetProblem(codeUnknown); msg == english {
		return germanTargetProblems[codeUnknown], true
	}
	return "", false
}

// germanTargetProblems are targetProblems in German (the web words the
// same codes in its catalog, servertexts/api.ts).
var germanTargetProblems = map[string]string{
	"bucket":          "Den Bucket gibt es nicht; prüfe seinen Namen und die Region",
	"connection_lost": "Die Verbindung zum Sicherungsort ist abgebrochen; versuch es später noch einmal",
	"damaged":         "Daten am Sicherungsort sind beschädigt oder stammen nicht von einer Sicherung dieser Art",
	"denied":          "Der Sicherungsort erlaubt das nicht; prüfe die Rechte des Kontos, Schlüssels oder Ordners",
	"exists":          "An diesem Ort liegen schon Sicherungen",
	"folder":          "Den Ordner gibt es nicht; lege ihn zuerst an oder prüfe den Pfad",
	"full":            "Am Sicherungsort ist kein Platz mehr frei",
	"host_key":        "Der Host-Schlüssel des Servers passt nicht zum angegebenen; prüfe den Host-Schlüssel",
	"locked":          "Gerade nutzt eine Sicherung oder Bereinigung den Sicherungsort; versuch es später noch einmal",
	"no_mail":         "Diese Sicherung enthält keine Mails dieses Postfachs",
	"no_repository":   "Dort liegen keine Sicherungen: Der Ort ist nicht eingerichtet (oder die Einstellungen zeigen auf einen anderen Ort)",
	"not_found":       "Diese Sicherung liegt nicht mehr am Sicherungsort",
	"objects_removed": "Eine Bereinigung hat während der Sicherung Daten entfernt; nichts wurde gespeichert, die nächste Sicherung versucht es erneut",
	"other_backups":   "Am Sicherungsort liegen andere Sicherungen als beim Einrichten; wurden seine Einstellungen geändert?",
	"read_data":       "Die Daten des Servers konnten für die Sicherung nicht gelesen werden",
	"refused":         "Der Sicherungsort hat die Anfrage abgelehnt; prüfe seine Einstellungen",
	"server_full":     "Auf der Festplatte dieses Servers ist nicht genug Platz für die Wiederherstellung frei",
	"sign_in":         "Der Sicherungsort hat die Anmeldung abgelehnt; prüfe Benutzernamen, Passwort oder Schlüssel",
	"stopped":         "Die Sicherung wurde angehalten, bevor sie fertig war (der Server wurde beendet)",
	"timeout":         "Der Sicherungsort hat nicht rechtzeitig geantwortet",
	"tls":             "Das Zertifikat des Sicherungsorts gilt nicht für seine Adresse",
	"too_large":       "Die Mails dieses Postfachs sind größer, als eine Wiederherstellung aufnehmen kann",
	"unknown":         "Der Sicherungsort konnte nicht genutzt werden; die Einzelheiten stehen im Server-Log",
	"unreachable":     "Die Adresse des Sicherungsorts ist nicht erreichbar; prüfe Hostnamen oder Adresse und den Port",
	"wrong_key":       "Die Sicherungen dort wurden mit einem anderen Wiederherstellungsschlüssel gemacht",
}
