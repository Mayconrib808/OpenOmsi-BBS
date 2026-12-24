package main

import (
	"strings"
	"time"
)

const bridgeVersion = "2.2.3.6"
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
	return bugReportNotice(lang) + localText(lang,
		"\nMODO RECOMENDADO NO BCS/BBS: selecione OpenOMSI (Beta) e use a pasta PeDePeAdapter deste pacote como caminho do OpenOMSI. O BBS passa mapa, ônibus, horário, motorista e finalização diretamente; a 2.1.0 acrescenta somente o multiplayer da empresa quando necessário. Não use F9 para finalizar no modo nativo.\n\nMODO LEGADO: a ativação antiga por Omsi.exe continua disponível apenas como fallback. Nesse modo, mantenha \"Iniciar o OMSI mais depressa\" desmarcado e siga o procedimento legado de finalização.\n",
		"\nRECOMMENDED BCS/BBS MODE: select OpenOMSI (Beta) and use this package's PeDePeAdapter folder as the OpenOMSI path. BBS supplies the map, bus, time, driver and trip completion directly; 2.1.0 only adds company multiplayer when needed. Do not use F9 to finish a native-mode trip.\n\nLEGACY MODE: the old Omsi.exe interception remains only as a fallback. In that mode keep \"Start OMSI faster\" unchecked and use the legacy completion procedure.\n",
		"\nEMPFOHLENER BBS-MODUS: Wähle OpenOMSI (Beta) und den Ordner PeDePeAdapter dieses Pakets als OpenOMSI-Pfad. BBS übergibt Karte, Bus, Zeit, Fahrer und Fahrtabschluss direkt; 2.1.0 ergänzt nur bei Bedarf den Firmen-Multiplayer. Im nativen Modus ist F9 zum Beenden nicht erforderlich.\n\nLEGACY-MODUS: Die alte Umleitung über Omsi.exe bleibt nur als Fallback erhalten. Dort \"OMSI schneller starten\" deaktiviert lassen und den alten Abschlussablauf verwenden.\n")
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
