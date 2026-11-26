package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/clafoutis/scii-mcp/internal/domain"
	"github.com/clafoutis/scii-mcp/internal/usecase"
)

func TestTimeArg_Unmarshal(t *testing.T) {
	ok := map[string]float64{
		`"1:15"`: 75, `"0:05"`: 5, `"12:00"`: 720, `"1:05.5"`: 65.5, `" 2:30 "`: 150,
		`"75"`: 75, `75`: 75, `0`: 0, `12.25`: 12.25, `"90.5"`: 90.5, `"999:00"`: 59940,
	}
	for in, want := range ok {
		var a TimeArg
		if err := json.Unmarshal([]byte(in), &a); err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		if !a.Set || a.Seconds != want {
			t.Errorf("%s = %+v, want %v", in, a, want)
		}
	}
	for _, in := range []string{`"1:75"`, `"abc"`, `""`, `-5`, `"-1:00"`, `"1:2:3"`, `true`, `"1:"`, `":30"`} {
		var a TimeArg
		err := json.Unmarshal([]byte(in), &a)
		if err == nil {
			t.Errorf("%s: want error, got %+v", in, a)
			continue
		}
		if !strings.Contains(err.Error(), "m:ss") {
			t.Errorf("%s: unhelpful error %q", in, err)
		}
	}
	var a TimeArg
	if err := json.Unmarshal([]byte(`null`), &a); err != nil || a.Set {
		t.Errorf("null = %+v, %v", a, err)
	}
}

func TestTimeOf(t *testing.T) {
	got, _ := json.Marshal(timeOf(domain.LoopFromSeconds(75.04)))
	if string(got) != `{"s":75,"clock":"1:15"}` {
		t.Errorf("timeOf = %s", got)
	}
	got, _ = json.Marshal(timeOf(domain.Loop(1477))) // 65.9375 s
	if string(got) != `{"s":65.9,"clock":"1:05"}` {
		t.Errorf("timeOf = %s", got)
	}
}

func TestToolError(t *testing.T) {
	err := toolError("get_build_order", fmt.Errorf("wrapped: %w", usecase.ErrArcade))
	if err.Error() != "get_build_order is not available for arcade games; only get_game_overview" {
		t.Errorf("arcade error = %q", err)
	}
	if err := toolError("get_signals", errors.New("no player 7")); err.Error() != "no player 7" {
		t.Errorf("plain error = %q", err)
	}
}

func TestWarning(t *testing.T) {
	ov := usecase.Overview{Status: domain.StatusBestEffort, Build: 95841, FallbackBuild: 94137}
	if w := warning(ov); w != "parsed with fallback protocol 94137 for build 95841; data may be incomplete" {
		t.Errorf("warning = %q", w)
	}
	if w := warning(usecase.Overview{Status: domain.StatusOK, Build: 1}); w != "" {
		t.Errorf("ok game warning = %q", w)
	}
}

func TestStatsOut_DropsNaN(t *testing.T) {
	st := usecase.HistoryStats{
		Metric: "townhall_time", Param: "3",
		Overall: domain.Summary{Count: 1, Mean: 300.123456},
		Groups: map[string]domain.Summary{
			"PvZ":                {Count: 1, Mean: 300},
			usecase.MissingGroup: {Count: 2},
		},
		Values: []usecase.MetricValue{{GameID: "a", Value: 300}, {GameID: "b", Value: math.NaN()}},
	}
	out := statsOut(st)
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if out.Missing != 2 || len(out.Values) != 1 || out.Values[0].GameID != "a" {
		t.Errorf("out = %s", b)
	}
	if _, ok := out.Groups[usecase.MissingGroup]; ok {
		t.Errorf("_missing kept as a group: %s", b)
	}
	if out.Overall.Mean != 300.123 || out.Unit != "seconds" {
		t.Errorf("overall/unit = %+v %q", out.Overall, out.Unit)
	}
}
