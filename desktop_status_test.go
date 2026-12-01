package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fakeGridQuery(ctx context.Context, name string, args ...string) (string, error) {
	if name == "xprop" && len(args) > 0 && args[0] == "-root" {
		return `_NET_CURRENT_DESKTOP(CARDINAL) = 0
_NET_DESKTOP_GEOMETRY(CARDINAL) = 400, 200
_NET_WORKAREA(CARDINAL) = 0, 0, 400, 200
_NET_CLIENT_LIST_STACKING(WINDOW): window id # 0x1, 0x2, 0x3, 0x4, 0x5
`, nil
	}
	if name == "xprop" && len(args) > 1 {
		switch args[1] {
		case "0x1":
			return `_NET_WM_DESKTOP(CARDINAL) = 0
_NET_WM_STATE(ATOM) =
_NET_WM_WINDOW_TYPE(ATOM) = _NET_WM_WINDOW_TYPE_NORMAL
_NET_WM_NAME(UTF8_STRING) = "One"
`, nil
		case "0x2":
			return `_NET_WM_DESKTOP(CARDINAL) = 1
`, nil
		case "0x3":
			return `_NET_WM_DESKTOP(CARDINAL) = 0
_NET_WM_STATE(ATOM) = _NET_WM_STATE_SKIP_TASKBAR
`, nil
		case "0x4":
			return `_NET_WM_DESKTOP(CARDINAL) = 0
_NET_WM_WINDOW_TYPE(ATOM) = _NET_WM_WINDOW_TYPE_DOCK
`, nil
		case "0x5":
			return `_NET_WM_DESKTOP(CARDINAL) = 0
_NET_WM_STATE(ATOM) =
_NET_WM_WINDOW_TYPE(ATOM) = _NET_WM_WINDOW_TYPE_NORMAL
WM_NAME(STRING) = "Span"
`, nil
		}
	}
	if name == "xdotool" && len(args) > 2 {
		switch args[2] {
		case "0x1":
			return "X=0\nY=0\nWIDTH=100\nHEIGHT=100\n", nil
		case "0x5":
			return "X=100\nY=0\nWIDTH=200\nHEIGHT=100\n", nil
		}
	}
	return "", errors.New("unexpected query")
}
func TestDesktopStatusFiltersAndOccupancy(t *testing.T) {
	t.Setenv("DISPLAY", ":0")
	s := collectDesktopStatus(context.Background(), fakeGridQuery)
	if !s.Available || s.Error != "" {
		t.Fatalf("unavailable: %+v", s)
	}
	if s.Screen.Width != 400 || s.WorkArea.Height != 200 || len(s.Cells) != 8 {
		t.Fatalf("geometry: %+v", s)
	}
	if len(s.Windows) != 2 || s.Windows[0].Name != "One" || s.Windows[1].Name != "Span" {
		t.Fatalf("windows: %+v", s.Windows)
	}
	if !reflect.DeepEqual(s.OccupiedCells, []int{0, 1, 2}) || !reflect.DeepEqual(s.FreeCells, []int{3, 4, 5, 6, 7}) || !s.CanOpenOneCell {
		t.Fatalf("occupancy: %+v", s)
	}
}
func TestDesktopUnavailable(t *testing.T) {
	t.Setenv("DISPLAY", ":0")
	q := func(context.Context, string, ...string) (string, error) { return "", errors.New("X11 denied") }
	s := collectDesktopStatus(context.Background(), q)
	if s.Available || s.CanOpenOneCell || !strings.Contains(s.Error, "X11 denied") {
		t.Fatalf("status: %+v", s)
	}
	t.Setenv("DISPLAY", "")
	s = collectDesktopStatus(context.Background(), fakeGridQuery)
	if s.Available || !strings.Contains(s.Error, "DISPLAY") {
		t.Fatalf("unset display: %+v", s)
	}
}
func TestGUILaunchPreflightAndDetached(t *testing.T) {
	t.Setenv("DISPLAY", ":0")
	state := t.TempDir()
	t.Setenv("AGENT_BRIDGE_STATE_DIR", state)
	var output bytes.Buffer
	if err := launchGUI([]string{"--", "/bin/sh", "-c", "printf gui-started"}, &output, fakeGridQuery); err != nil {
		t.Fatal(err)
	}
	var result GUILaunchResult
	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Version != 1 || result.PID <= 0 || !result.Preflight.CanOpenOneCell {
		t.Fatalf("result: %+v", result)
	}
	if !strings.HasPrefix(result.LogPath, filepath.Join(state, "carl", "gui-logs")) {
		t.Fatal(result.LogPath)
	}
	info, err := os.Stat(result.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("log mode: %o", info.Mode().Perm())
	}
	if err := launchGUI([]string{"/bin/true"}, &bytes.Buffer{}, fakeGridQuery); err == nil {
		t.Fatal("missing -- accepted")
	}
	full := func(ctx context.Context, name string, args ...string) (string, error) {
		if name == "xprop" && len(args) > 0 && args[0] == "-root" {
			return `_NET_CURRENT_DESKTOP(CARDINAL) = 0
_NET_DESKTOP_GEOMETRY(CARDINAL) = 400, 200
_NET_WORKAREA(CARDINAL) = 0, 0, 400, 200
_NET_CLIENT_LIST_STACKING(WINDOW): window id # 0x1
`, nil
		}
		if name == "xprop" {
			return "_NET_WM_DESKTOP(CARDINAL) = 0\n", nil
		}
		return "X=0\nY=0\nWIDTH=400\nHEIGHT=200\n", nil
	}
	if err := launchGUI([]string{"--", "/bin/true"}, &bytes.Buffer{}, full); err == nil || !strings.Contains(err.Error(), "full") {
		t.Fatalf("full grid: %v", err)
	}
}
