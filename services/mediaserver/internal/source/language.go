package source

import (
	"strings"

	"golang.org/x/text/language"
)

// LanguageRank is how early language comes in languages, higher for earlier, zero where it is none of them.
func LanguageRank(language string, languages []string) int {
	for i, preferred := range languages {
		if SameLanguage(language, preferred) {
			return len(languages) - i
		}
	}
	return 0
}

// SameLanguage compares two language codes on their primary subtag, so en matches en-US; an empty code matches nothing.
func SameLanguage(a, b string) bool {
	a = Primary(a)
	return a != "" && a == Primary(b)
}

// Primary is a language code's primary subtag in its shortest ISO 639 form, so fra, fre and fr-FR are all fr.
func Primary(code string) string {
	head, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(code)), "-")
	if head == "" {
		return ""
	}
	if tag, err := language.Parse(head); err == nil {
		// Base guesses a likely language for "und", even when the file declares none.
		base, _, _ := tag.Raw()
		return base.String()
	}
	return head
}
