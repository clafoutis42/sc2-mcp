package domain

import "testing"

func TestNormalizeName(t *testing.T) {
	cases := map[string]string{
		"&lt;ABC&gt;<sp/>TossOfACliff": "tossofacliff",
		"[ABC] TossOfACliff":           "tossofacliff",
		" tossofacliff ":               "tossofacliff",
		"정윤종":                          "정윤종",
		// Exact format stored by the s2prot parser (clan tag kept, unescaped).
		"<DeVoid>ClapYouToss": "clapyoutoss",
		"<VNGRĐ>Insane":       "insane",
		"<ABC><sp/>Name":      "name",
		"&lt;ABC&gt;Name":     "name",
		"ÉLAZER":              "élazer",
		"":                    "",
	}
	for in, want := range cases {
		if got := NormalizeName(in); got != want {
			t.Errorf("NormalizeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMatchesAny(t *testing.T) {
	mine := []string{"clafoutoss", "[XYZ] Alt"}
	if !MatchesAny("<G3STRL>clafoutoss", mine) {
		t.Error("clan-tagged name should match")
	}
	if !MatchesAny("ALT", mine) {
		t.Error("bracket-tagged configured name should match case-insensitively")
	}
	if MatchesAny("clafoutoss2", mine) {
		t.Error("different name must not match")
	}
	if MatchesAny("anyone", nil) {
		t.Error("no configured names must match nothing")
	}
	if MatchesAny("", []string{""}) {
		t.Error("empty names must never match")
	}
}
