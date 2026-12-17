package i18n

import "testing"

func TestResolveLang(t *testing.T) {
	cases := []struct {
		explicit string
		env      map[string]string
		want     Lang
	}{
		{"ko", map[string]string{"LANG": "en_US.UTF-8"}, LangKo},
		{"en", map[string]string{"LANG": "ko_KR.UTF-8"}, LangEn},
		{"", map[string]string{"LC_ALL": "ko_KR.UTF-8"}, LangKo},
		{"", map[string]string{"LANG": "ko_KR.UTF-8"}, LangKo},
		{"", map[string]string{"LC_ALL": "C", "LANG": "ko_KR.UTF-8"}, LangKo},
		{"", map[string]string{"LC_ALL": "en_US.UTF-8", "LANG": "ko_KR.UTF-8"}, LangEn},
		{"", map[string]string{}, LangEn},
	}
	for _, tc := range cases {
		getenv := func(k string) string { return tc.env[k] }
		if got := ResolveLang(tc.explicit, getenv); got != tc.want {
			t.Errorf("ResolveLang(%q, %v) = %q, want %q", tc.explicit, tc.env, got, tc.want)
		}
	}
}

func TestCatalogParity(t *testing.T) {
	ko, en := catalog[LangKo], catalog[LangEn]
	if len(ko) == 0 || len(en) == 0 {
		t.Fatal("catalogs must not be empty")
	}
	for k, v := range ko {
		if v == "" {
			t.Errorf("ko message %q is empty", k)
		}
		if ev, ok := en[k]; !ok || ev == "" {
			t.Errorf("en catalog missing/empty key %q", k)
		}
	}
	for k, v := range en {
		if v == "" {
			t.Errorf("en message %q is empty", k)
		}
		if _, ok := ko[k]; !ok {
			t.Errorf("ko catalog missing key %q", k)
		}
	}
}

func TestTFormatsArgs(t *testing.T) {
	if got := LangKo.T("common.ok"); got == "" || got == "common.ok" {
		t.Errorf("expected translated message, got %q", got)
	}
	if got := LangEn.T("missing.key"); got != "missing.key" {
		t.Errorf("unknown key = %q, want key itself", got)
	}
}
