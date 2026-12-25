//go:build windows

package main

import (
	"strings"
	"testing"
)

func Test2236ChangelogIncludesOnlyUnseenReleases(t *testing.T) {
	cases := []struct {
		from  string
		count int
	}{
		{"2.2.3.6.1", 1},
		{"2.2.3.6", 1},
		{"2.2.3.5.1", 2},
		{"2.2.3.5", 3},
		{"2.2.3.5\r\n", 3},
		{"2.2.3.4-hotfix.2", 4},
		{"2.2.3.4-hotfix.2\r\n", 4},
		{"2.2.3.4-hotfix.1", 5},
		{"2.2.3.4", 6},
		{"2.2.3.3", 7},
		{"2.2.3.3-hotfix.1", 7},
		{"2.2.3.2-hotfix.1", 8},
		{"2.2.3.2", 9},
		{"2.2.3.1-hotfix.2", 10},
		{"2.2.3-hotfix.2", 11},
		{"2.2.3-hotfix.1", 12},
		{"2.2.3", 13},
		{"2.2.2.4-hotfix.5", 14},
		{"2.2.2.4-hotfix.4", 15},
		{"2.2.2.4-hotfix.3", 16},
	}
	for _, c := range cases {
		sections := selectLogSections(c.from)
		if len(sections) != c.count {
			t.Fatalf("upgrading from %s: got %d chapters, want %d", c.from, len(sections), c.count)
		}
		for _, lang := range []string{"pt", "en", "de", "es", "fr", "ru"} {
			if !strings.Contains(logL(lang, sections[0].label), "2.2.3.6.1") {
				t.Fatalf("%s is missing the dedicated 2.2.3.6.1 chapter", lang)
			}
		}
	}
	if len(selectLogSections("2.2.2")) <= 4 {
		t.Fatal("an older installation lost its cumulative history")
	}
	if changelogSeenVersion != bridgeVersion {
		t.Fatal("the new Setup would suppress its automatic changelog")
	}
}
