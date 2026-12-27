//go:build linux && cgo

package main

import "testing"

func TestViewerLifecycle(t *testing.T) {
	for _, tt := range []struct {
		pid  int
		e    event
		want bool
	}{
		{0, event{toggle, 0}, true},
		{17, event{toggle, 0}, false},
		{17, event{show, 0}, true},
		{0, event{show, 0}, true},
		{17, event{minimize, 17}, false},
		{17, event{exited, 17}, false},
		{17, event{minimize, 12}, true},
		{17, event{exited, 12}, true},
		{0, event{exited, 12}, false},
	} {
		if tt.e.next(tt.pid) != tt.want {
			t.Errorf("pid %d event %+v: want visible %v", tt.pid, tt.e, tt.want)
		}
	}
}
