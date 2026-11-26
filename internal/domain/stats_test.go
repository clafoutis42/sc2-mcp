package domain

import (
	"math"
	"testing"
)

func TestSnapshots_PerMinute(t *testing.T) {
	r := synthReplay() // 310s -> minutes 0..5
	snaps := Snapshots(r, NewUnitTracker(r.Events))
	var p1 []Snapshot
	for _, s := range snaps {
		if s.Player == 1 {
			p1 = append(p1, s)
		}
	}
	if len(p1) != 6 {
		t.Fatalf("p1 snapshots = %d, want 6", len(p1))
	}
	for i, s := range p1 {
		if s.Minute != i {
			t.Errorf("minute[%d] = %d", i, s.Minute)
		}
	}
	s1 := p1[1] // loop 1344: latest stats at loop 1344 (6*224)
	if s1.Workers != 12+6 || s1.Bank != 1344 || s1.ArmyValue != 672 || s1.SupplyCap != 15 {
		t.Errorf("minute 1 = %+v", s1)
	}
	if p1[5].ArmySupply != 2 { // one of two stalkers died at 200s
		t.Errorf("minute 5 army supply = %v", p1[5].ArmySupply)
	}
}

func TestDescribe(t *testing.T) {
	s := Describe([]float64{4, 1, 3, 2})
	want := Summary{Count: 4, Mean: 2.5, Median: 2.5, P25: 1.75, P75: 3.25, Min: 1, Max: 4}
	if s != want {
		t.Errorf("Describe = %+v, want %+v", s, want)
	}
	if e := Describe(nil); e != (Summary{}) {
		t.Errorf("empty = %+v", e)
	}
	if one := Describe([]float64{7}); one.Median != 7 || one.P25 != 7 || math.IsNaN(one.Mean) {
		t.Errorf("single = %+v", one)
	}
}
