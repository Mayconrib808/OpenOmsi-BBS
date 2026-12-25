package main

import (
	"strings"
	"time"
)

const bridgeVersion = "2.2.3.6.1"
const bridgeAuthor = "Mayconrib808"

// Large maps can take several minutes on first load. All startup watchers share one limit.
const startupTimeout = 60 * time.Minute

func normalizeLanguage(s string) string {
	s = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "_", "-")
	base, _, _ := strings.Cut(s, "-")
	switch base {
	case "en", "de", "es", "fr", "ru":
		return base
	default:
		return "pt"
	}
}

func localText(lang, pt, en, de string) string {
	switch normalizeLanguage(lang) {
	case "en":
		return en
	case "de":
		return de
	case "es", "fr", "ru":
		// Legacy messages still use three translations. Do not silently
		// switch Spanish, French or Russian users back to Portuguese.
		return en
	default:
		return pt
	}
}

// The standalone updater and elevation helper do not link the Setup UI tables.
func localText6(lang, pt, en, de, es, fr, ru string) string {
	switch normalizeLanguage(lang) {
	case "es":
		return es
	case "fr":
		return fr
	case "ru":
		return ru
	default:
		return localText(lang, pt, en, de)
	}
}

func affirmativeAnswer(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "s", "sim", "y", "yes", "j", "ja", "sí", "si", "oui", "да":
		return true
	default:
		return false
	}
}

// PeDePe added native openOMSI support on 2026-10-09. The preferred 2.1 flow
// uses PeDePeAdapter/openomsi.exe as the OpenOMSI path in BBS. The historical
// IFEO bridge remains in the package only as a compatibility fallback.
func usageNotices(lang string) string {
	return bugReportNotice(lang) + localText6(lang,
		"\nNo BCS/BBS, selecione OpenOMSI (Beta) e escolha a pasta PeDePeAdapter do pacote. O BCS gerencia a viagem e o encerramento. No modo nativo, não use F9 para concluir a viagem.\n\nNo modo legado, deixe “Iniciar o OMSI mais rápido” desmarcado e finalize pelo procedimento anterior.\n",
		"\nIn BCS/BBS, select OpenOMSI (Beta) and choose the package’s PeDePeAdapter folder. BCS handles the trip and its completion. In native mode, do not press F9 to end a trip.\n\nIn legacy mode, leave “Start OMSI faster” unchecked and use the original completion procedure.\n",
		"\nWähle im BBS OpenOMSI (Beta) und den Ordner PeDePeAdapter aus dem Paket. Der BBS verwaltet Fahrt und Fahrtabschluss. Beende die Fahrt im nativen Modus nicht mit F9.\n\nIm alten Modus lasse „OMSI schneller starten“ deaktiviert und nutze den bisherigen Fahrtabschluss.\n",
		"\nEn BCS/BBS, selecciona OpenOMSI (Beta) y la carpeta PeDePeAdapter del paquete. BCS gestiona el viaje y su finalización. En modo nativo, no uses F9 para terminar el viaje.\n\nEn el modo anterior, deja sin marcar «Iniciar OMSI más rápido» y finaliza el viaje como antes.\n",
		"\nDans BCS/BBS, sélectionnez OpenOMSI (Beta) et le dossier PeDePeAdapter du paquet. BCS gère le trajet et sa fin. En mode natif, n’utilisez pas F9 pour terminer un trajet.\n\nDans l’ancien mode, décochez « Démarrer OMSI plus vite » et terminez le trajet comme auparavant.\n",
		"\nВ BCS/BBS выберите OpenOMSI (Beta) и папку PeDePeAdapter из комплекта. BCS управляет поездкой и её завершением. В штатном режиме не нажимайте F9 для завершения поездки.\n\nВ старом режиме отключите «Ускорить запуск OMSI» и завершайте поездку как раньше.\n")
}

func bugReportNotice(lang string) string {
	switch normalizeLanguage(lang) {
	case "es":
		return "\nEl diagnóstico se guarda en tu equipo. Puede contener rutas e identificadores privados. Revisa los archivos antes de compartirlos.\n"
	case "fr":
		return "\nLe diagnostic reste sur votre ordinateur. Il peut contenir des chemins et des identifiants privés. Vérifiez les fichiers avant tout partage.\n"
	case "ru":
		return "\nДиагностика сохраняется на этом компьютере. Файлы могут содержать личные пути и идентификаторы. Проверьте их перед передачей.\n"
	}
	return localText(lang,
		"\nO diagnóstico é salvo apenas no seu computador. Os arquivos podem conter caminhos e identificadores pessoais. Revise o conteúdo antes de compartilhar.\n",
		"\nDiagnostics stay on your computer. Files may contain local paths and personal identifiers. Review them before sharing.\n",
		"\nDie Diagnose bleibt auf deinem Computer. Dateien können lokale Pfade und persönliche Kennungen enthalten. Prüfe sie vor der Weitergabe.\n")
}

func setupDefaultLanguage(id uintptr) string {
	switch id & 0x3ff {
	case 7:
		return "de"
	case 9:
		return "en"
	case 10:
		return "es"
	case 12:
		return "fr"
	case 25:
		return "ru"
	default:
		return "pt"
	}
}
