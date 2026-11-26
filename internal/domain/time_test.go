package domain

import "testing"

func TestLoopClock(t *testing.T) {
	cases := []struct {
		loop Loop
		want string
	}{
		{0, "0:00"},
		{1344, "1:00"},
		{100868, "75:03"},
	}
	for _, c := range cases {
		if got := c.loop.Clock(); got != c.want {
			t.Errorf("Loop(%d).Clock() = %q, want %q", c.loop, got, c.want)
		}
	}
	if got := Loop(224).Seconds(); got != 10.0 {
		t.Errorf("Seconds() = %v, want 10", got)
	}
	if got := LoopFromSeconds(60); got != 1344 {
		t.Errorf("LoopFromSeconds(60) = %d, want 1344", got)
	}
}
