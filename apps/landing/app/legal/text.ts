// Content, all rights reserved. See NOTICE.

import brand from '../../shared/brand.json' with { type: 'json' }

// The own sections of the privacy page of calbridge, and what the browser stores for the app and
// the documentation beyond the shared text of the library. They describe the code as it is: a change
// of what the service stores, sends or deletes changes this text in both languages. The German text
// is the binding one.

export interface PrivacySection {
  id: string
  title: string
  paragraphs: readonly string[]
}

export const privacySections: Record<'de-DE' | 'en-US', readonly PrivacySection[]> = {
  'de-DE': [
    {
      id: 'scope',
      title: 'Geltungsbereich',
      paragraphs: [
        `Diese Datenschutzerklärung gilt für die Startseite, die App und die Dokumentation von ${brand.app.name}. ${brand.app.name} kopiert Termine aus einem Kalender in einen anderen, auch zwischen Microsoft 365, Google und iCloud. Ein Konto gibt es nur auf Einladung.`,
      ],
    },
    {
      id: 'account',
      title: 'Konto und Einladung',
      paragraphs: [
        'Zu Ihrem Konto speichern wir einen Anzeigenamen, Ihre Sprache, den Zustand des Kontos und die Zeitpunkte, zu denen es angelegt und geändert wurde. Den Namen und die Sprache übernehmen wir bei der Registrierung, soweit der Anbieter der Anmeldung sie nennt. Nennt er keinen Namen, verwenden wir als Anzeigenamen den Teil Ihrer E-Mail-Adresse vor dem @.',
        `Zu einer Einladung speichern wir die eingeladene E-Mail-Adresse, eine Notiz des Betreibers, die Zeitpunkte, zu denen sie erstellt, eingelöst oder widerrufen wurde und zu denen sie abläuft, und einen Hash ihres Tokens, also einen Prüfwert, der das Token nicht enthält. Eine eingelöste Einladung wird mit dem Konto gelöscht. Eine nicht eingelöste Einladung löscht ${brand.app.name} nicht selbst, sie bleibt gespeichert, bis der Betreiber sie auf Ihre Anfrage entfernt.`,
        'Wir verarbeiten diese Daten, um Ihnen das Konto bereitzustellen. Grundlage ist Art. 6 Abs. 1 lit. b DSGVO.',
      ],
    },
    {
      id: 'sign-in',
      title: 'Anmeldung',
      paragraphs: [
        'Sie melden sich mit OpenID Connect, Google, Microsoft, Apple oder einem Passkey an. Jede Anmeldeart ist eine Identität Ihres Kontos. Dazu speichern wir den Anbieter, die Kennung, unter der er Sie führt, Ihre E-Mail-Adresse und die Zeitpunkte, zu denen die Identität hinzugefügt und zuletzt benutzt wurde. Bei OpenID Connect speichern wir den Aussteller, Ihre Kennung bei ihm und Ihre bestätigte E-Mail-Adresse. Wir fragen „openid email“ an. Von Google fragen wir die Berechtigungen „openid email profile“ an, von Microsoft „openid email“ und von Apple „email“. Ein Zugriffstoken der Anmeldung bewahren wir nicht auf.',
        'Zu einem Passkey speichern wir seine Kennung, den öffentlichen Schlüssel, seinen Zähler, die Übertragungswege, die Modellkennung des Geräts (AAGUID) und die Angaben, ob er gesichert werden kann und gesichert ist. Den privaten Schlüssel und biometrische Daten erhalten wir nie.',
        'Für jede Anmeldung speichern wir eine Sitzung mit einem Hash ihres Tokens und ihren Zeitpunkten. Die Sitzung endet nach 30 Tagen, nach 7 Tagen ohne Nutzung oder wenn Sie sich abmelden. Ihr Eintrag bleibt gespeichert, bis das Konto gelöscht wird.',
        'Für eine begonnene Anmeldung und eine begonnene Verbindung eines Kalenderkontos speichern wir Prüfwerte und die Einmalwerte, die wir zur Prüfung der Antwort des Anbieters brauchen; sie gelten 10 Minuten, für einen Passkey 5 Minuten. Bei einer Anmeldung mit einer Einladung speichern wir außerdem das Token der Einladung selbst, bis die Anmeldung endet oder der Eintrag gelöscht wird. Einen abgelaufenen Eintrag löscht der Server, sobald der nächste Vorgang derselben Art beginnt.',
        'Grundlage ist Art. 6 Abs. 1 lit. b DSGVO, für den Schutz Ihres Kontos vor fremdem Zugriff Art. 6 Abs. 1 lit. f DSGVO.',
      ],
    },
    {
      id: 'calendars',
      title: 'Verbundene Kalenderkonten',
      paragraphs: [
        'Wenn Sie ein Kalenderkonto verbinden, speichern wir den Anbieter, die Kennung und die E-Mail-Adresse des Kalenderkontos, die erteilten Berechtigungen, seinen Zustand und die Zugangsdaten, verschlüsselt mit AES-256-GCM. Bei iCloud sind die Zugangsdaten das app-spezifische Passwort.',
        `Zu jedem Kalender speichern wir den Namen, die Farbe, Ihre Rolle und ob ${brand.app.name} ihn liest. Wir speichern, wann wir die Kalenderliste zuletzt angefordert haben und wann ein Kalender erstmals fehlte, als nicht mehr verfügbar galt und wieder auftauchte. Fehlt er in zwei vollständigen Listen hintereinander und nutzt ihn keine Verbindung oder Freigabe, löschen wir seinen Eintrag. Zum Abgleich speichern wir außerdem verschlüsselt das Sync-Token des Anbieters, den Zeitpunkt, einen Fehlercode und die Anzahl der Termine.`,
        `${brand.app.name} liest die Termine von 30 Tagen zurück bis 365 Tagen voraus und hält sie nur im Arbeitsspeicher. Wenn Sie ein Kalenderkonto entfernen, löschen wir diese Einträge. Den Zugriff beim Anbieter widerrufen wir dabei nicht. Grundlage ist Art. 6 Abs. 1 lit. b DSGVO.`,
      ],
    },
    {
      id: 'copies',
      title: 'Kopien von Terminen',
      paragraphs: [
        'Die folgenden Angaben gelten, wenn für Ihr Konto eine Verbindung besteht. Wir speichern dann den Quellkalender, den Zielkalender, die Stufe, die höchste Stufe, den Zustand, Ihre Regeln samt den Wörtern aus Titeln, die Sie darin eingeben, die Kennung des Termins in der Quelle, die Kennung der Kopie und einen Hash der übertragenen Felder. Außerdem speichern wir, wann die Verbindung zuletzt lief und zuletzt gelang, sowie den Code des letzten Fehlers und die betroffene Seite (Quelle oder Ziel).',
        `Wenn Sie eine Verbindung löschen, wählen Sie, ob ${brand.app.name} die Kopien entfernt oder im Zielkalender stehen lässt. Diese Wahl speichern wir, bis die Verbindung gelöscht ist. Stehen gelassene Kopien ändert ${brand.app.name} nicht mehr.`,
        `In den Zielkalender schreibt ${brand.app.name} je nach Stufe: bei „Beschäftigt“ den festen Titel „Busy“ und die Zeiten, bei „Titel“ zusätzlich den Titel, bei „Details“ außerdem Beschreibung und Ort. Teilnehmer schreibt ${brand.app.name} nie. Die Kopie trägt eine unsichtbare Markierung mit einer Kennung.`,
        `Kann ${brand.app.name} die Quelle nicht lesen, löschen wir die betroffenen Kopien nach 14 Tagen. Fehlt ein Kalender in der Liste, halten wir die Frist an. Ist er nicht mehr verfügbar, bleiben die Kopien, bis Sie handeln. Sobald er wieder verfügbar ist, beginnt die Frist von vorn. Grundlage ist Art. 6 Abs. 1 lit. b DSGVO.`,
      ],
    },
    {
      id: 'providers',
      title: 'Empfänger der Anmelde- und Kalenderdaten',
      paragraphs: [
        `Für die Anmeldung und den Abgleich gehen Daten nur an die Anbieter der Kalenderkonten und Anmeldearten, die Sie selbst benutzen. Wenn der Betreiber OpenID Connect anbietet und Sie es wählen, erhält der von ihm gewählte Anbieter Ihre Anmeldeanfrage. Wenn Sie sich mit Google, Microsoft oder Apple anmelden, erfährt der Anbieter, dass Sie sich bei ${brand.app.name} anmelden. Wenn Sie ein Kalenderkonto verbinden, ruft ${brand.app.name} dort Ihre Kalender und Termine ab und schreibt die Kopien dorthin.`,
        `Wenn der Betreiber Push-Benachrichtigungen eingeschaltet hat, meldet Google oder Microsoft ${brand.app.name} eine Änderung in einem Kalender. Dafür speichern wir die Kennungen des Kanals, einen Hash und die Zeitpunkte. Grundlage ist Art. 6 Abs. 1 lit. b DSGVO.`,
      ],
    },
    {
      id: 'shares',
      title: 'Freigaben',
      paragraphs: [
        'Wenn Sie einer anderen Person eine Freigabe anbieten, speichern wir ihre E-Mail-Adresse, die Stufe, den Zustand, die Zeitpunkte und einen Hash des Tokens. Wird das Angebot angenommen, speichern wir außerdem das Konto und die Organisation der anderen Seite, und wird die Freigabe beendet, das Konto, das sie beendet hat. Das Angebot geht als E-Mail über den Mailserver des Betreibers. Sie nennt Ihren Namen, die Stufe, den Link und den letzten Tag, an dem das Angebot gilt.', // spelling-ok: German text
        'Ein Angebot gilt in der Voreinstellung 14 Tage. Wir speichern für jede Seite, wann sie den Eintrag aus ihrer Liste entfernt. Wir löschen die Freigabe 90 Tage nach ihrem Ende oder nach Ablauf des Angebots. Haben alle ihren Eintrag entfernt, löschen wir die Freigabe bereits bei der nächsten stündlichen Prüfung, frühestens 24 Stunden nach dem Angebot. Bei einem Angebot, das niemand angenommen hat, genügt es, wenn Sie den Eintrag entfernen. Wir warten, bis alle Kopien entfernt sind. Wenn wir eines der beteiligten Konten löschen, löschen wir auch die Freigabe. Die andere Seite sieht Ihren Namen, die Stufe, den Zustand, die Zeitpunkte und den Zustand des Abgleichs. Wir speichern die Zuordnung der Freigabe zum Quellkalender und zur Verbindung. Nach Annahme kann die andere Person Kopien gemäß der gewählten Stufe in einem eigenen Kalender erhalten. Beide Seiten sehen nur die eigenen Kalender und Fehlercodes. Beide erfahren, wenn der Quellkalender nicht mehr verfügbar ist. Wenn die Freigabe endet, entfernen wir die Kopien und versuchen es bei Fehlern erneut. Nach sieben Tagen können bei einer Kontolöschung Kopien zurückbleiben. Grundlage ist Art. 6 Abs. 1 lit. b DSGVO.',
      ],
    },
    {
      id: 'third-parties',
      title: 'Daten von Personen ohne Konto',
      paragraphs: [
        'Termine können Angaben über Personen enthalten, die kein Konto bei uns haben. Diese Inhalte liegen nur während eines Abgleichs im Arbeitsspeicher und stehen in den Kopien, die die Stufe zulässt. Von einer Person, der eine Freigabe angeboten wird, speichern wir die E-Mail-Adresse, wie im Abschnitt „Freigaben“ beschrieben.',
        'Grundlage ist Art. 6 Abs. 1 lit. f DSGVO. Das berechtigte Interesse ist, dass eine Person ihre Termine in ihren eigenen Kalendern zusammenführen und einen Kalender mit anderen teilen kann.',
      ],
    },
    {
      id: 'activity',
      title: 'Aktivitätsprotokoll',
      paragraphs: [
        'Änderungen an Freigaben und Identitäten und eine Anmeldung mit einem Passkey, die wir ablehnen, weil sein Zähler nicht gestiegen ist, halten wir fest: wer, was und wann, ohne Inhalte von Terminen. Diese Einträge bleiben, bis das Konto gelöscht wird. Die Einträge der anderen Seite einer Freigabe über ein gelöschtes Konto löschen wir 90 Tage nach der Löschung. Grundlage ist Art. 6 Abs. 1 lit. f DSGVO. Das berechtigte Interesse ist, Änderungen am Zugriff nachvollziehen zu können.',
      ],
    },
    {
      id: 'deletion',
      title: 'Löschen und Export',
      paragraphs: [
        `Der Betreiber löscht Ihr Konto und exportiert Ihre Daten auf Anfrage. Die Löschung dauert höchstens 7 Tage. Dabei entfernt ${brand.app.name} zuerst die Kopien und widerruft den Zugriff bei Google. Bei Microsoft und iCloud entfernen Sie den Zugriff selbst.`,
        'Nach 7 Tagen werden die Daten auch dann gelöscht, wenn sich Kopien nicht entfernen ließen. Diese Kopien bleiben in Ihrem Zielkalender.',
      ],
    },
    {
      id: 'backups-and-logs',
      title: 'Sicherungskopien, Protokolle und IP-Adresse',
      paragraphs: [
        'Sicherungskopien der Datenbank enthalten gelöschte Daten noch, bis die Sicherungskopien ablaufen. Das Protokoll der API enthält Methode, Pfad, Status, Größe, Dauer, eine Kennung der Anfrage, interne Kennungen und Fehlercodes, aber keine IP-Adresse, keine E-Mail-Adresse und keine Inhalte von Terminen.',
        'Um Anmeldungen zu begrenzen, zählt die API die Aufrufe je IP-Adresse. Die Adresse steht dafür nur im Arbeitsspeicher und nicht in der Datenbank. Grundlage ist unser berechtigtes Interesse am Schutz vor Missbrauch nach Art. 6 Abs. 1 lit. f DSGVO.',
      ],
    },
    {
      id: 'cookies',
      title: 'Cookies',
      paragraphs: [
        'Die Startseite setzt keine Cookies. Die API setzt diese Cookies: „__Host-calbridge_session“ hält Sie 30 Tage lang angemeldet und wird beim Abmelden gelöscht. „__Host-calbridge_signin“ und „__Host-calbridge_connect“ gelten 10 Minuten und ordnen die Antwort des Anbieters Ihrer Anmeldung oder der Verbindung eines Kalenderkontos zu. „__Host-calbridge_passkey“ gilt 5 Minuten, während Sie einen Passkey benutzen oder hinzufügen.',
        'Die App setzt „sidebar_state“ erst, wenn Sie die Seitenleiste auf einem breiten Bildschirm ein- oder ausklappen. Es merkt sich, ob sie offen ist, und gilt 7 Tage.',
        'Die Dokumentation setzt schon beim ersten Aufruf „duxt_locale“ mit der Sprache der Seite. Wenn Sie in der API-Referenz eine Auswahl treffen, setzt sie „duxt-request-sample“ für die Programmiersprache der Beispiele und „duxt-request-body-view“ für die Ansicht der Eingabe. Diese drei Cookies gelten 1 Jahr.',
        'Die Cookies sind für die Funktionen nötig, die Sie aufrufen (§ 25 Abs. 2 Nr. 2 TDDDG). Sie können sie in den Einstellungen Ihres Browsers löschen.',
      ],
    },
  ],
  'en-US': [
    {
      id: 'scope',
      title: 'Scope',
      paragraphs: [
        `This privacy policy applies to the landing page, the app and the documentation of ${brand.app.name}. ${brand.app.name} copies events from one calendar into another, also across Microsoft 365, Google and iCloud. Accounts are by invitation.`,
      ],
    },
    {
      id: 'account',
      title: 'Account and invitation',
      paragraphs: [
        'For your account we store a display name, your language, the state of the account and the times at which it was created and changed. We take the name and the language over at registration, as far as the provider of the sign-in names them. If it names no name, we use the part of your email address before the @ as the display name.',
        `For an invitation we store the invited email address, a note of the operator, the times at which it was created, redeemed or revoked and at which it expires, and a hash of its token, a check value that does not contain the token. A redeemed invitation is deleted with the account. ${brand.app.name} does not delete an invitation that nobody redeemed by itself. It stays stored until the operator removes it at your request.`,
        'We process this data to provide the account to you. The basis is Art. 6(1)(b) GDPR.',
      ],
    },
    {
      id: 'sign-in',
      title: 'Sign-in',
      paragraphs: [
        'You sign in with OpenID Connect, Google, Microsoft, Apple or a passkey. Each sign-in method is an identity of your account. For it we store the provider, the ID under which it knows you, your email address and the times at which the identity was added and last used. For OpenID Connect we store the issuer, your subject identifier and your verified email address. We request the scopes "openid email". From Google we ask for the scopes "openid email profile", from Microsoft "openid email" and from Apple "email". We keep no access token of the sign-in.',
        'For a passkey we store its ID, the public key, its counter, the transports, the model ID of the device (AAGUID) and whether it can be backed up and is backed up. We never receive the private key or biometric data.',
        'For each sign-in we store a session with a hash of its token and its times. The session ends after 30 days, after 7 days without use or when you sign out. Its entry stays stored until the account is deleted.',
        'For a started sign-in and a started connect of a calendar account we store check values and the one-time values that we need to check the answer of the provider. They are valid for 10 minutes, for a passkey 5 minutes. For a sign-in with an invitation we also store the token of the invitation itself until the sign-in ends or the entry is deleted. The server deletes an expired entry as soon as the next one of its kind starts.',
        'The basis is Art. 6(1)(b) GDPR, for the protection of your account against access by others Art. 6(1)(f) GDPR.',
      ],
    },
    {
      id: 'calendars',
      title: 'Connected calendar accounts',
      paragraphs: [
        'If you connect a calendar account, we store the provider, the ID and the email address of the calendar account, the permissions you granted, its state and the credential, encrypted with AES-256-GCM. For iCloud the credential is the app-specific password.',
        `For each calendar we store the name, the color, your role and whether ${brand.app.name} reads it. We store when we last requested the list and when a calendar first went missing, became unavailable and returned. If two consecutive complete lists omit a calendar and no connection or share uses it, we delete its entry. For the sync we also store the sync token of the provider in encrypted form, the time, an error code and the number of events.`,
        `${brand.app.name} reads the events from 30 days back to 365 days ahead and holds them in memory only. If you remove a calendar account, we delete these entries. We do not revoke the access at the provider when we do so. The basis is Art. 6(1)(b) GDPR.`,
      ],
    },
    {
      id: 'copies',
      title: 'Copies of events',
      paragraphs: [
        'The following applies if a connection exists for your account. We then store the source calendar, the target calendar, the level, the highest level, the state, your rules with the words of titles you type into them, the ID of the event in the source, the ID of the copy and a hash of the copied fields. We also store when the connection last ran and last worked, the code of the last error and the affected side (source or target).',
        `When you delete a connection, you choose whether ${brand.app.name} removes the copies or leaves them in the target calendar. We store this choice until the connection is deleted. ${brand.app.name} no longer changes copies it left.`,
        `${brand.app.name} writes into the target calendar by level: with "Busy" the fixed title "Busy" and the times, with "Title" also the title, with "Details" also the description and the location. ${brand.app.name} never writes attendees. The copy carries a hidden marker with an ID.`,
        `If ${brand.app.name} cannot read the source, we remove the affected copies after 14 days. The 14 days stop when a calendar is missing from the list. If it becomes unavailable, copies stay until you act. The 14 days start again when it returns. The basis is Art. 6(1)(b) GDPR.`,
      ],
    },
    {
      id: 'providers',
      title: 'Recipients of sign-in and calendar data',
      paragraphs: [
        `For the sign-in and the sync, data goes only to the providers of the calendar accounts and sign-in methods that you use yourself. If the operator offers OpenID Connect and you choose it, the provider selected by the operator receives your sign-in request. If you sign in with Google, Microsoft or Apple, the provider learns that you sign in to ${brand.app.name}. If you connect a calendar account, ${brand.app.name} reads your calendars and events there and writes the copies there.`,
        `If the operator has switched on push notifications, Google or Microsoft tells ${brand.app.name} about a change in a calendar. For this we store the IDs of the channel, a hash and the times. The basis is Art. 6(1)(b) GDPR.`,
      ],
    },
    {
      id: 'shares',
      title: 'Shares',
      paragraphs: [
        'If you offer a share to another person, we store their email address, the level, the state, the times and a hash of the token. If the offer is accepted, we also store the account and the organization of the other side, and if the share is ended, the account that ended it. The offer goes as an email through the mail server of the operator. It names your name, the level, the link and the last day on which the offer is valid.',
        'An offer is valid for 14 days by default. We record when each person removes the entry from their list. We delete the share 90 days after it ends or the offer expires. If everyone removes the entry, we delete it at the next hourly check once the offer is at least 24 hours old. For an unaccepted offer, only the sender needs to remove the entry. We wait until the copies are gone. Deleting either account also deletes the share. The other side sees your name, the level, the state and the times, and whether the sync needs attention. We store the link between the share, source calendar and connection. After acceptance the recipient can receive copies at the chosen level in their own calendar. Each side sees only its own calendars and error codes. Both see when the shared source becomes unavailable. When sharing ends we remove the copies and retry on failure. After seven days copies may remain if either account is deleted. The basis is Art. 6(1)(b) GDPR.',
      ],
    },
    {
      id: 'third-parties',
      title: 'Data of people without an account',
      paragraphs: [
        'Events can hold data about people who have no account with us. This content is in memory during a sync only, and in the copies as far as the level allows it. Of a person who is offered a share we store the email address, as the section "Shares" describes.',
        'The basis is Art. 6(1)(f) GDPR. The legitimate interest is that a person can bring their events together in their own calendars and share a calendar with others.',
      ],
    },
    {
      id: 'activity',
      title: 'Activity log',
      paragraphs: [
        'We record changes of shares and identities, and a sign-in with a passkey that we refuse because its counter did not rise: who, what and when, without content of events. These entries stay until the account is deleted. We delete the entries of the other side of a share about a deleted account 90 days after the deletion. The basis is Art. 6(1)(f) GDPR. The legitimate interest is that changes of access can be traced.',
      ],
    },
    {
      id: 'deletion',
      title: 'Deletion and export',
      paragraphs: [
        `The operator deletes your account and exports your data on request. The deletion takes at most 7 days. ${brand.app.name} first removes the copies and revokes the access at Google. For Microsoft and iCloud you remove the access yourself.`,
        'After 7 days the data is deleted even if copies could not be removed. These copies stay in your target calendar.',
      ],
    },
    {
      id: 'backups-and-logs',
      title: 'Backups, logs and IP address',
      paragraphs: [
        'Backups of the database still hold deleted data until the backups expire. The log of the API holds method, path, status, size, duration, an ID of the request, internal IDs and error codes, but no IP address, no email address and no content of events.',
        'To limit sign-ins, the API counts the requests per IP address. For this the address is only in memory and not in the database. The basis is our legitimate interest in protection against abuse under Art. 6(1)(f) GDPR.',
      ],
    },
    {
      id: 'cookies',
      title: 'Cookies',
      paragraphs: [
        'The landing page sets no cookies. The API sets these cookies: "__Host-calbridge_session" keeps you signed in for 30 days and is deleted when you sign out. "__Host-calbridge_signin" and "__Host-calbridge_connect" last 10 minutes and match the answer of the provider to your sign-in or to the connect of a calendar account. "__Host-calbridge_passkey" lasts 5 minutes while you use or add a passkey.',
        'The app sets "sidebar_state" only when you collapse or expand the sidebar on a wide screen. It remembers whether the sidebar is open and lasts 7 days.',
        'The documentation sets "duxt_locale" with the language of the page on your first visit. If you make a choice in the API reference, it sets "duxt-request-sample" for the programming language of the examples and "duxt-request-body-view" for the view of the input. These three cookies last 1 year.',
        'The cookies are necessary for the functions you call up (Section 25(2) no. 2 TDDDG). You can delete them in the settings of your browser.',
      ],
    },
  ],
}

export const browserStorage: Record<'de-DE' | 'en-US', readonly string[]> = {
  'de-DE': [
    `Die App und die Dokumentation von ${brand.app.name} setzen außerdem die Cookies, die im Abschnitt „Cookies“ stehen.`,
    'Nach einer Anmeldung speichert die App die Sprache Ihres Kontos unter „ui-locale“, auch ohne dass Sie den Schalter benutzen. Im Sitzungsspeicher legt sie „calbridge_signed_in“ an, bis die App das nächste Mal lädt, und „calbridge_pending_share“ mit dem Token aus einem Link zu einem Angebot, bis es verwendet wird oder Sie den Tab schließen.',
    'Die Dokumentation legt eigene Einträge im lokalen Speicher an. Schon beim ersten Aufruf speichert Ihr Browser unter „nuxt-color-mode“ die Farbdarstellung, unter „duxt:recent-pages“ die Adressen und Titel der Seiten, die Sie zuletzt gelesen haben, und unter „duxt:announcements“ die Hinweise, die Sie geschlossen haben. Wenn Sie die Suche öffnen, speichert Ihr Browser den Suchindex unter Schlüsseln, die mit „content_“ beginnen. Die Suche läuft in Ihrem Browser, und Ihre Suchbegriffe werden nicht an unseren Server gesendet. Die Einträge bleiben gespeichert, bis Sie sie in den Einstellungen Ihres Browsers löschen.',
  ],
  'en-US': [
    `The app and the documentation of ${brand.app.name} also set the cookies named in the section "Cookies".`,
    'After a sign-in the app stores the language of your account under "ui-locale", also without your using the switch. In the session storage it creates "calbridge_signed_in", until the app loads the next time, and "calbridge_pending_share" with the token from a link to an offer, until it is used or you close the tab.',
    'The documentation creates entries of its own in the local storage. From the first visit on, your browser stores the color scheme under "nuxt-color-mode", the addresses and titles of the pages you read last under "duxt:recent-pages", and the notices you have closed under "duxt:announcements". If you open the search, your browser stores the search index under keys that start with "content_". The search runs in your browser, and your search terms are not sent to our server. The entries stay stored until you delete them in the settings of your browser.',
  ],
}
