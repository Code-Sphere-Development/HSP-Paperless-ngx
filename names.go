package main

import "strings"

// defaultLocale is used when the core sends no or an unknown language.
const defaultLocale = "de"

// normalizeLocale reduces the system language ("de", "en", perhaps "de-DE")
// to a supported one; anything else becomes "de".
func normalizeLocale(locale string) string {
	l := strings.ToLower(strings.TrimSpace(locale))
	if i := strings.IndexAny(l, "-_"); i > 0 {
		l = l[:i]
	}
	if l == "de" || l == "en" {
		return l
	}
	return defaultLocale
}

var textDE = map[string]string{
	"online": "Erreichbar", "documents": "Dokumente", "inbox": "Posteingang", "characters": "Zeichen gesamt",
	"doc_types": "Dokumenttypen", "correspondents": "Korrespondenten", "tags": "Tags", "storage_paths": "Speicherpfade",
	"asn": "Aktuelle ASN", "storage_free": "Speicher frei", "storage_total": "Speicher gesamt", "storage_used": "Speicher belegt",
	"health": "Zustand", "database": "Datenbank", "redis": "Redis", "celery": "Celery", "index": "Suchindex", "classifier": "Klassifikator",
	"version": "Version", "latest_version": "Neueste Version", "update_available": "Update verfügbar",
	"tasks_pending": "Aufgaben offen", "tasks_failed": "Aufgaben fehlgeschlagen",
	"last_document": "Letztes Dokument", "last_document_added": "Letztes Dokument hinzugefügt", "new_document": "Neues Dokument",
	"ok": "In Ordnung", "warning": "Warnung", "error": "Fehler",
	// reasons shown for unavailable states
	"reason.unreachable": "Server nicht erreichbar", "reason.tls": "Zertifikat nicht vertrauenswürdig",
	"reason.auth_failed": "Anmeldung abgelehnt (Token ungültig)", "reason.forbidden": "Keine Berechtigung",
	"reason.not_found": "Nicht verfügbar in dieser Version", "reason.not_paperless": "Antwort stammt nicht von Paperless-ngx",
	"reason.server_error": "Serverfehler", "reason.too_large": "Antwort zu groß", "reason.redirect": "Weiterleitung abgelehnt",
	"reason.disabled": "Update-Prüfung am Server aus", "reason.unknown": "Kein Wert", "reason.no_inbox": "Kein Posteingangs-Tag eingerichtet",
}

var textEN = map[string]string{
	"online": "Reachable", "documents": "Documents", "inbox": "Inbox", "characters": "Total characters",
	"doc_types": "Document types", "correspondents": "Correspondents", "tags": "Tags", "storage_paths": "Storage paths",
	"asn": "Current ASN", "storage_free": "Storage free", "storage_total": "Storage total", "storage_used": "Storage used",
	"health": "Health", "database": "Database", "redis": "Redis", "celery": "Celery", "index": "Search index", "classifier": "Classifier",
	"version": "Version", "latest_version": "Latest version", "update_available": "Update available",
	"tasks_pending": "Tasks pending", "tasks_failed": "Tasks failed",
	"last_document": "Latest document", "last_document_added": "Latest document added", "new_document": "New document",
	"ok": "OK", "warning": "Warning", "error": "Error",
	"reason.unreachable": "Server not reachable", "reason.tls": "Certificate not trusted",
	"reason.auth_failed": "Login rejected (invalid token)", "reason.forbidden": "No permission",
	"reason.not_found": "Not available in this version", "reason.not_paperless": "Response is not from Paperless-ngx",
	"reason.server_error": "Server error", "reason.too_large": "Response too large", "reason.redirect": "Redirect refused",
	"reason.disabled": "Update check off on the server", "reason.unknown": "No value", "reason.no_inbox": "No inbox tag configured",
}

// text returns the text with the given key in the locale (normalized here).
func text(locale, key string) string {
	if normalizeLocale(locale) == "en" {
		return textEN[key]
	}
	return textDE[key]
}

// reasonText is the reason shown for a failure code.
func reasonText(locale, code string) string {
	if t := text(locale, "reason."+code); t != "" {
		return t
	}
	return text(locale, "reason.unreachable")
}
