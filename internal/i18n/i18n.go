package i18n

import (
	"fmt"
	"strings"
)

type Lang string

const (
	LangKo Lang = "ko"
	LangEn Lang = "en"
)

// ResolveLang picks the output language. explicit "ko"/"en" wins; "auto"
// (or empty) inspects the usual POSIX locale variables in priority order.
func ResolveLang(explicit string, getenv func(string) string) Lang {
	switch strings.ToLower(strings.TrimSpace(explicit)) {
	case "ko":
		return LangKo
	case "en":
		return LangEn
	}
	if getenv == nil {
		return LangEn
	}
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		v := strings.TrimSpace(getenv(name))
		if v == "" {
			continue
		}
		upper := strings.ToUpper(v)
		if upper == "C" || upper == "POSIX" || strings.HasPrefix(upper, "C.") {
			continue
		}
		if strings.HasPrefix(strings.ToLower(v), "ko") {
			return LangKo
		}
		return LangEn
	}
	return LangEn
}

// T returns the translated message for key, formatted with args when given.
// Unknown keys are returned unchanged so missing text is obvious in output.
func (l Lang) T(key string, args ...any) string {
	msgs, ok := catalog[l]
	if !ok {
		msgs = catalog[LangEn]
	}
	format, ok := msgs[key]
	if !ok {
		return key
	}
	if len(args) == 0 {
		return format
	}
	return fmt.Sprintf(format, args...)
}
