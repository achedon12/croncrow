package api

import (
	"crypto/rand"
	"encoding/base64"
	"html/template"
	"net/http"
	"strings"
)

// Public pages (the acknowledgement links and the status pages) are
// rendered by the server, without the app's JavaScript, under a strict
// policy of their own: no script at all, the one inline style allowed by
// its nonce, no frame, no form but to the page itself.

// publicLangs are the languages of the public pages, as the app's.
var publicLangs = []string{"en", "fr", "it", "es", "de", "pt", "nl"}

// publicText holds the public pages' words in every language.
var publicText = map[string]map[string]string{
	"en": {
		"verify.title": "Confirm your email address", "verify.lead": "Confirming lets Croncrow send the alerts you chose to this address.", "verify.button": "Confirm",
		"verify.done": "Address confirmed: personal email can be turned on in your settings.", "verify.invalid": "This link is not valid, it was already used, it has expired, or the account’s email changed since.",
		"ack.status": "Status", "ack.title": "Acknowledge an incident", "ack.lead": "Acknowledging tells the others that someone is on it: no further escalation is sent for this incident.",
		"ack.button": "Acknowledge", "ack.done": "Incident acknowledged. Thank you.", "ack.already": "This incident is already acknowledged.",
		"ack.resolved": "This incident is resolved.", "ack.used": "This link was already used.", "ack.invalid": "This link is not valid, or it has expired.",
		"ack.open": "Open in Croncrow", "ack.failures": "Failures", "ack.missed": "Missed runs", "ack.since": "Since",
		"status.open": "Open", "status.acknowledged": "Acknowledged", "status.resolved": "Resolved",
		"page.allOk": "Everything runs as expected", "page.someDown": "Some jobs need attention", "page.noData": "No data yet",
		"state.ok": "Running", "state.failing": "Failing", "state.missed": "Missed a run", "state.unknown": "No data",
		"page.days": "Last {n} days", "page.success": "{p} successful", "page.updated": "Updated {t} UTC", "page.powered": "Monitored with Croncrow",
		"day.none": "no run", "day.runs": "runs", "day.failed": "failed", "day.missed": "missed", "page.notFound": "This status page does not exist.",
	},
	"fr": {
		"verify.title": "Confirmer votre adresse email", "verify.lead": "Confirmer permet à Croncrow d’envoyer les alertes choisies à cette adresse.", "verify.button": "Confirmer",
		"verify.done": "Adresse confirmée : l’email personnel peut être activé dans vos paramètres.", "verify.invalid": "Ce lien n’est pas valide, il a déjà servi, il a expiré, ou l’email du compte a changé depuis.",
		"ack.status": "État", "ack.title": "Prendre en charge un incident", "ack.lead": "Prendre en charge indique aux autres que quelqu’un s’en occupe : plus aucune escalade n’est envoyée pour cet incident.",
		"ack.button": "Prendre en charge", "ack.done": "Incident pris en charge. Merci.", "ack.already": "Cet incident est déjà pris en charge.",
		"ack.resolved": "Cet incident est résolu.", "ack.used": "Ce lien a déjà servi.", "ack.invalid": "Ce lien n’est pas valide, ou il a expiré.",
		"ack.open": "Ouvrir dans Croncrow", "ack.failures": "Échecs", "ack.missed": "Exécutions manquées", "ack.since": "Depuis",
		"status.open": "Ouvert", "status.acknowledged": "Pris en charge", "status.resolved": "Résolu",
		"page.allOk": "Tout tourne comme prévu", "page.someDown": "Certaines tâches demandent de l’attention", "page.noData": "Pas encore de données",
		"state.ok": "En marche", "state.failing": "En échec", "state.missed": "Exécution manquée", "state.unknown": "Pas de données",
		"page.days": "{n} derniers jours", "page.success": "{p} de réussite", "page.updated": "Mis à jour à {t} UTC", "page.powered": "Surveillé avec Croncrow",
		"day.none": "aucune exécution", "day.runs": "exécutions", "day.failed": "en échec", "day.missed": "manquées", "page.notFound": "Cette page d’état n’existe pas.",
	},
	"it": {
		"verify.title": "Conferma il tuo indirizzo email", "verify.lead": "Confermando, Croncrow potrà inviare a questo indirizzo gli avvisi che hai scelto.", "verify.button": "Conferma",
		"verify.done": "Indirizzo confermato: puoi attivare l’email personale nelle impostazioni.", "verify.invalid": "Questo link non è valido, è già stato usato, è scaduto, oppure l’email dell’account è cambiata nel frattempo.",
		"ack.status": "Stato", "ack.title": "Prendi in carico un incidente", "ack.lead": "Prendere in carico dice agli altri che qualcuno se ne occupa: per questo incidente non parte più nessuna escalation.",
		"ack.button": "Prendi in carico", "ack.done": "Incidente preso in carico. Grazie.", "ack.already": "Questo incidente è già stato preso in carico.",
		"ack.resolved": "Questo incidente è risolto.", "ack.used": "Questo link è già stato usato.", "ack.invalid": "Questo link non è valido, oppure è scaduto.",
		"ack.open": "Apri in Croncrow", "ack.failures": "Errori", "ack.missed": "Esecuzioni mancate", "ack.since": "Dal",
		"status.open": "Aperto", "status.acknowledged": "Preso in carico", "status.resolved": "Risolto",
		"page.allOk": "Tutto funziona come previsto", "page.someDown": "Alcuni job richiedono attenzione", "page.noData": "Ancora nessun dato",
		"state.ok": "In funzione", "state.failing": "In errore", "state.missed": "Esecuzione mancata", "state.unknown": "Nessun dato",
		"page.days": "Ultimi {n} giorni", "page.success": "{p} riuscite", "page.updated": "Aggiornato alle {t} UTC", "page.powered": "Monitorato con Croncrow",
		"day.none": "nessuna esecuzione", "day.runs": "esecuzioni", "day.failed": "fallite", "day.missed": "mancate", "page.notFound": "Questa pagina di stato non esiste.",
	},
	"es": {
		"verify.title": "Confirma tu dirección de correo", "verify.lead": "Al confirmar, Croncrow podrá enviar a esta dirección las alertas que elegiste.", "verify.button": "Confirmar",
		"verify.done": "Dirección confirmada: puedes activar el correo personal en tus ajustes.", "verify.invalid": "Este enlace no es válido, ya se usó, ha caducado o el correo de la cuenta ha cambiado desde entonces.",
		"ack.status": "Estado", "ack.title": "Atender un incidente", "ack.lead": "Atenderlo avisa a los demás de que alguien se encarga: ya no se envía ninguna escalada para este incidente.",
		"ack.button": "Atender", "ack.done": "Incidente atendido. Gracias.", "ack.already": "Alguien ya atiende este incidente.",
		"ack.resolved": "Este incidente está resuelto.", "ack.used": "Este enlace ya se usó.", "ack.invalid": "Este enlace no es válido o ha caducado.",
		"ack.open": "Abrir en Croncrow", "ack.failures": "Fallos", "ack.missed": "Ejecuciones perdidas", "ack.since": "Desde",
		"status.open": "Abierto", "status.acknowledged": "Atendido", "status.resolved": "Resuelto",
		"page.allOk": "Todo funciona como se espera", "page.someDown": "Algunas tareas necesitan atención", "page.noData": "Aún no hay datos",
		"state.ok": "Funcionando", "state.failing": "Fallando", "state.missed": "Ejecución perdida", "state.unknown": "Sin datos",
		"page.days": "Últimos {n} días", "page.success": "{p} con éxito", "page.updated": "Actualizado a las {t} UTC", "page.powered": "Vigilado con Croncrow",
		"day.none": "ninguna ejecución", "day.runs": "ejecuciones", "day.failed": "fallidas", "day.missed": "perdidas", "page.notFound": "Esta página de estado no existe.",
	},
	"de": {
		"verify.title": "E-Mail-Adresse bestätigen", "verify.lead": "Nach der Bestätigung kann Croncrow die gewählten Warnungen an diese Adresse senden.", "verify.button": "Bestätigen",
		"verify.done": "Adresse bestätigt: Persönliche E-Mails lassen sich in deinen Einstellungen einschalten.", "verify.invalid": "Dieser Link ist ungültig, wurde schon benutzt, ist abgelaufen, oder die E-Mail des Kontos hat sich seitdem geändert.",
		"ack.status": "Status", "ack.title": "Vorfall übernehmen", "ack.lead": "Mit dem Übernehmen sehen die anderen, dass sich jemand darum kümmert: Für diesen Vorfall wird nicht weiter eskaliert.",
		"ack.button": "Übernehmen", "ack.done": "Vorfall übernommen. Danke.", "ack.already": "Dieser Vorfall wurde bereits übernommen.",
		"ack.resolved": "Dieser Vorfall ist behoben.", "ack.used": "Dieser Link wurde bereits verwendet.", "ack.invalid": "Dieser Link ist ungültig oder abgelaufen.",
		"ack.open": "In Croncrow öffnen", "ack.failures": "Fehlschläge", "ack.missed": "Verpasste Läufe", "ack.since": "Seit",
		"status.open": "Offen", "status.acknowledged": "Übernommen", "status.resolved": "Behoben",
		"page.allOk": "Alles läuft wie erwartet", "page.someDown": "Einige Jobs brauchen Aufmerksamkeit", "page.noData": "Noch keine Daten",
		"state.ok": "Läuft", "state.failing": "Schlägt fehl", "state.missed": "Lauf verpasst", "state.unknown": "Keine Daten",
		"page.days": "Letzte {n} Tage", "page.success": "{p} erfolgreich", "page.updated": "Aktualisiert um {t} UTC", "page.powered": "Überwacht mit Croncrow",
		"day.none": "kein Lauf", "day.runs": "Läufe", "day.failed": "fehlgeschlagen", "day.missed": "verpasst", "page.notFound": "Diese Statusseite gibt es nicht.",
	},
	"pt": {
		"verify.title": "Confirme o seu endereço de email", "verify.lead": "Ao confirmar, o Croncrow pode enviar para este endereço os alertas que escolheu.", "verify.button": "Confirmar",
		"verify.done": "Endereço confirmado: pode ativar o email pessoal nas suas definições.", "verify.invalid": "Esta ligação não é válida, já foi usada, expirou, ou o email da conta mudou entretanto.",
		"ack.status": "Status", "ack.title": "Assumir um incidente", "ack.lead": "Assumir avisa os outros de que alguém está tratando dele: nenhuma escalação é mais enviada para este incidente.",
		"ack.button": "Assumir", "ack.done": "Incidente assumido. Obrigado.", "ack.already": "Este incidente já foi assumido.",
		"ack.resolved": "Este incidente está resolvido.", "ack.used": "Este link já foi usado.", "ack.invalid": "Este link não é válido ou expirou.",
		"ack.open": "Abrir no Croncrow", "ack.failures": "Falhas", "ack.missed": "Execuções perdidas", "ack.since": "Desde",
		"status.open": "Aberto", "status.acknowledged": "Assumido", "status.resolved": "Resolvido",
		"page.allOk": "Tudo funciona como esperado", "page.someDown": "Algumas tarefas precisam de atenção", "page.noData": "Ainda sem dados",
		"state.ok": "Funcionando", "state.failing": "Falhando", "state.missed": "Execução perdida", "state.unknown": "Sem dados",
		"page.days": "Últimos {n} dias", "page.success": "{p} com sucesso", "page.updated": "Atualizado às {t} UTC", "page.powered": "Monitorado com o Croncrow",
		"day.none": "nenhuma execução", "day.runs": "execuções", "day.failed": "com falha", "day.missed": "perdidas", "page.notFound": "Esta página de status não existe.",
	},
	"nl": {
		"verify.title": "Bevestig je e-mailadres", "verify.lead": "Na bevestiging kan Croncrow de gekozen waarschuwingen naar dit adres sturen.", "verify.button": "Bevestigen",
		"verify.done": "Adres bevestigd: persoonlijke e-mail kun je aanzetten in je instellingen.", "verify.invalid": "Deze link is ongeldig, al gebruikt, verlopen, of het e-mailadres van het account is sindsdien gewijzigd.",
		"ack.status": "Status", "ack.title": "Incident oppakken", "ack.lead": "Door het op te pakken zien de anderen dat iemand ermee bezig is: voor dit incident wordt niet verder geëscaleerd.",
		"ack.button": "Oppakken", "ack.done": "Incident opgepakt. Bedankt.", "ack.already": "Dit incident is al opgepakt.",
		"ack.resolved": "Dit incident is opgelost.", "ack.used": "Deze link is al gebruikt.", "ack.invalid": "Deze link is ongeldig of verlopen.",
		"ack.open": "Openen in Croncrow", "ack.failures": "Mislukt", "ack.missed": "Gemiste runs", "ack.since": "Sinds",
		"status.open": "Open", "status.acknowledged": "Opgepakt", "status.resolved": "Opgelost",
		"page.allOk": "Alles draait zoals verwacht", "page.someDown": "Sommige taken hebben aandacht nodig", "page.noData": "Nog geen gegevens",
		"state.ok": "Draait", "state.failing": "Mislukt", "state.missed": "Run gemist", "state.unknown": "Geen gegevens",
		"page.days": "Laatste {n} dagen", "page.success": "{p} geslaagd", "page.updated": "Bijgewerkt om {t} UTC", "page.powered": "Bewaakt met Croncrow",
		"day.none": "geen run", "day.runs": "runs", "day.failed": "mislukt", "day.missed": "gemist", "page.notFound": "Deze statuspagina bestaat niet.",
	},
}

// publicLang picks the language of a public page from Accept-Language.
func publicLang(r *http.Request) string {
	for _, part := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		tag := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
		base := strings.SplitN(tag, "-", 2)[0]
		for _, l := range publicLangs {
			if base == l {
				return l
			}
		}
	}
	return "en"
}

// tr returns a public page's word in lang, with {name} placeholders
// replaced.
func tr(lang, key string, vars ...string) string {
	s, ok := publicText[lang][key]
	if !ok {
		s = publicText["en"][key]
	}
	for i := 0; i+1 < len(vars); i += 2 {
		s = strings.ReplaceAll(s, "{"+vars[i]+"}", vars[i+1])
	}
	return s
}

// publicStyle is the one style sheet of the public pages: light and dark
// with the system, the house colours.
const publicStyle = `
:root{color-scheme:light dark;--bg:#f7f6f3;--panel:#fff;--fg:#1c1b19;--fg2:#5c5a55;--line:#e4e1da;--ok:#1f8a4c;--bad:#c2410c;--warn:#b7791f;--none:#d6d3cc;--accent:#f5a524}
@media (prefers-color-scheme:dark){:root{--bg:#141412;--panel:#1d1c1a;--fg:#f2f0eb;--fg2:#a8a49b;--line:#33312d;--ok:#3fb871;--bad:#f0723c;--warn:#e0a23a;--none:#3a3833}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--fg);font:15px/1.5 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}
main{max-width:760px;margin:0 auto;padding:40px 20px}
h1{font-size:24px;margin:0 0 6px}p{margin:0 0 12px;color:var(--fg2)}
.panel{background:var(--panel);border:1px solid var(--line);border-radius:12px;padding:20px;margin:18px 0}
.banner{display:flex;align-items:center;gap:10px;font-weight:600;font-size:17px;color:var(--fg)}
.dot{width:12px;height:12px;border-radius:50%;flex:none;background:var(--none)}
.dot.ok{background:var(--ok)}.dot.failing{background:var(--bad)}.dot.missed{background:var(--warn)}
.item{padding:14px 0;border-top:1px solid var(--line)}.item:first-child{border-top:0;padding-top:0}
.row{display:flex;justify-content:space-between;align-items:center;gap:12px;flex-wrap:wrap}
.name{font-weight:600;color:var(--fg);overflow-wrap:anywhere}.state{font-size:14px;color:var(--fg2);display:flex;align-items:center;gap:8px}
.bars{display:flex;gap:2px;margin:10px 0 4px;height:30px}
.bars span{flex:1;border-radius:2px;background:var(--none);min-width:3px}
.bars .ok{background:var(--ok)}.bars .failing{background:var(--bad)}.bars .missed{background:var(--warn)}
.legend{display:flex;justify-content:space-between;font-size:12px;color:var(--fg2)}
dl{display:grid;grid-template-columns:auto 1fr;gap:4px 16px;margin:12px 0 0}dt{color:var(--fg2)}dd{margin:0}
button{font:inherit;font-weight:600;background:var(--accent);color:#1c1b19;border:0;border-radius:8px;padding:10px 18px;cursor:pointer;margin-top:16px}
button:focus-visible,a:focus-visible{outline:2px solid var(--accent);outline-offset:2px}
a{color:inherit}footer{font-size:13px;color:var(--fg2);text-align:center;margin-top:24px}
`

var publicLayout = template.Must(template.New("layout").Parse(`<!DOCTYPE html>
<html lang="{{.Lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex, nofollow">
<title>{{.Title}}</title><style nonce="{{.Nonce}}">{{.Style}}</style></head>
<body><main>{{.Body}}</main></body></html>`))

type publicPage struct {
	Lang, Title, Nonce string
	Style              template.CSS
	Body               template.HTML
}

// writePublicPage sends a public page with its own strict security policy,
// and the given referrer policy.
func writePublicPage(w http.ResponseWriter, status int, lang, title string, body template.HTML, referrer string) {
	var b [18]byte
	_, _ = rand.Read(b[:])
	nonce := base64.StdEncoding.EncodeToString(b[:])
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'nonce-"+nonce+"'; img-src 'none'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("Referrer-Policy", referrer)
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	w.WriteHeader(status)
	_ = publicLayout.Execute(w, publicPage{Lang: lang, Title: title, Nonce: nonce, Style: template.CSS(publicStyle), Body: body})
}
