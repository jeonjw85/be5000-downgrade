package cli

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeonjw85/be5000-downgrade/internal/i18n"
	"github.com/jeonjw85/be5000-downgrade/internal/runner"
)

func TestParseDefaults(t *testing.T) {
	cfg, err := Parse(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Stage != "all" || cfg.WithXmir || cfg.DHCP != "builtin" || cfg.Lang != "auto" || cfg.Cut1 != 12*time.Second || cfg.Cut2 != 5*time.Second || cfg.ReadyTimeout != 8*time.Minute {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.Help || cfg.Version || cfg.Doctor {
		t.Fatalf("unexpected booleans: %+v", cfg)
	}
}

func TestParseAllFlags(t *testing.T) {
	cfg, err := Parse([]string{
		"--stage", "3", "--with-xmir", "--xmir-dir", "/x/xmir", "--break-fw", "/a/91.bin", "--target-fw", "/a/53.bin",
		"--iface", "en5", "--service", "USB LAN", "--dhcp", "dnsmasq", "--lang", "en",
		"--cut1", "10s", "--cut2", "3s", "--ready-timeout", "5m",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Stage != "3" || !cfg.WithXmir || cfg.XmirDir != "/x/xmir" || cfg.BreakFW != "/a/91.bin" || cfg.TargetFW != "/a/53.bin" ||
		cfg.Iface != "en5" || cfg.Service != "USB LAN" || cfg.DHCP != "dnsmasq" || cfg.Lang != "en" ||
		cfg.Cut1 != 10*time.Second || cfg.Cut2 != 3*time.Second || cfg.ReadyTimeout != 5*time.Minute {
		t.Fatalf("parsed = %+v", cfg)
	}
	cfg, err = Parse([]string{"doctor", "--stage", "xmir", "--with-xmir"})
	if err != nil || !cfg.Doctor || cfg.Stage != "xmir" || !cfg.WithXmir {
		t.Fatalf("doctor parse = %+v, %v", cfg, err)
	}
}

func TestParseRejectsInvalid(t *testing.T) {
	bad := [][]string{
		{"--stage", "9"},
		{"--dhcp", "foo"},
		{"--lang", "fr"},
		{"--cut1", "abc"},
		{"--unknown-flag"},
		{"--cut2", "-1s"},
		{"--ready-timeout", "0s"},
		{"--iface"},
	}
	for _, args := range bad {
		if _, err := Parse(args); err == nil {
			t.Errorf("Parse(%v) accepted invalid args", args)
		}
	}
	cfg, err := Parse([]string{"--help"})
	if err != nil || !cfg.Help {
		t.Fatalf("--help = %+v, %v", cfg, err)
	}
	cfg, err = Parse([]string{"-h"})
	if err != nil || !cfg.Help {
		t.Fatalf("-h = %+v, %v", cfg, err)
	}
	cfg, err = Parse([]string{"--version"})
	if err != nil || !cfg.Version {
		t.Fatalf("--version = %+v, %v", cfg, err)
	}
}

func TestStagesMapping(t *testing.T) {
	cases := []struct {
		stage  string
		with   bool
		want   []runner.Stage
		single bool
	}{
		{"all", false, []runner.Stage{runner.Stage1, runner.Stage2, runner.Stage3}, false},
		{"all", true, []runner.Stage{runner.Stage1, runner.Stage2, runner.Stage3, runner.Stage4Xmir}, false},
		{"1", false, []runner.Stage{runner.Stage1}, true},
		{"2", false, []runner.Stage{runner.Stage2}, true},
		{"3", true, []runner.Stage{runner.Stage3}, true},
		{"xmir", false, []runner.Stage{runner.Stage4Xmir}, true},
	}
	for _, tc := range cases {
		got, single, err := Stages(Config{Stage: tc.stage, WithXmir: tc.with})
		if err != nil || single != tc.single || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Stages(%q, %v) = %v, %v, %v; want %v, %v", tc.stage, tc.with, got, single, err, tc.want, tc.single)
		}
	}
	if _, _, err := Stages(Config{Stage: "nope"}); err == nil {
		t.Fatal("unknown stage accepted")
	}
}

func TestUsageBothLanguages(t *testing.T) {
	for _, l := range []i18n.Lang{i18n.LangKo, i18n.LangEn} {
		u := Usage(l)
		if !strings.Contains(u, "--stage") || !strings.Contains(u, "--with-xmir") || !strings.Contains(u, "be5000-downgrade") {
			t.Errorf("usage missing flags (%s):\n%s", l, u)
		}
	}
}

func TestParseHelpHonorsLang(t *testing.T) {
	cfg, err := Parse([]string{"--lang", "ko", "--help"})
	if err != nil || !cfg.Help || cfg.Lang != "ko" {
		t.Fatalf("--lang ko --help = %+v, %v", cfg, err)
	}
	cfg, err = Parse([]string{"--lang=en", "-h"})
	if err != nil || !cfg.Help || cfg.Lang != "en" {
		t.Fatalf("--lang=en -h = %+v, %v", cfg, err)
	}
}
