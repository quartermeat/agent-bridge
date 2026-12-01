package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// DesktopStatus is a read-only snapshot. Cell indices are row-major, zero based.
type DesktopStatus struct {
	Version        int             `json:"version"`
	Available      bool            `json:"available"`
	Error          string          `json:"error,omitempty"`
	Display        string          `json:"display"`
	CurrentDesktop int             `json:"current_desktop"`
	Screen         Rect            `json:"screen"`
	WorkArea       Rect            `json:"work_area"`
	Columns        int             `json:"columns"`
	Rows           int             `json:"rows"`
	Cells          []GridCell      `json:"cells"`
	Windows        []DesktopWindow `json:"windows"`
	OccupiedCells  []int           `json:"occupied_cells"`
	FreeCells      []int           `json:"free_cells"`
	CanOpenOneCell bool            `json:"can_open_one_cell"`
}
type Rect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}
type GridCell struct {
	Index  int  `json:"index"`
	Bounds Rect `json:"bounds"`
}
type DesktopWindow struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Geometry Rect   `json:"geometry"`
	Cells    []int  `json:"cells"`
}
type x11Query func(context.Context, string, ...string) (string, error)

func systemX11Query(ctx context.Context, name string, args ...string) (string, error) {
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(qctx, name, args...).Output()
	if err != nil {
		return "", fmt.Errorf("%s query: %w", name, err)
	}
	return string(out), nil
}

var x11Number = regexp.MustCompile(`0x[0-9a-fA-F]+|[0-9]+`)

func atomNumbers(s, key string) ([]int, error) {
	for _, line := range strings.Split(s, "\n") {
		if strings.HasPrefix(line, key+"(") || strings.HasPrefix(line, key+" =") || strings.HasPrefix(line, key+":") {
			p := strings.IndexAny(line, "=:")
			if p < 0 {
				return nil, fmt.Errorf("missing %s", key)
			}
			tokens := x11Number.FindAllString(line[p+1:], -1)
			out := make([]int, 0, len(tokens))
			for _, t := range tokens {
				n, e := strconv.ParseInt(t, 0, 64)
				if e != nil {
					return nil, e
				}
				out = append(out, int(n))
			}
			return out, nil
		}
	}
	return nil, fmt.Errorf("missing %s", key)
}
func atomText(s, key string) string {
	for _, line := range strings.Split(s, "\n") {
		if strings.HasPrefix(line, key+"(") || strings.HasPrefix(line, key+" =") {
			p := strings.Index(line, "=")
			if p < 0 {
				return ""
			}
			return strings.Trim(strings.TrimSpace(line[p+1:]), `"`)
		}
	}
	return ""
}
func shellGeometry(s string) (Rect, error) {
	fields := map[string]int{}
	for _, line := range strings.Split(s, "\n") {
		p := strings.IndexByte(line, '=')
		if p < 0 {
			continue
		}
		n, e := strconv.Atoi(strings.TrimSpace(line[p+1:]))
		if e == nil {
			fields[line[:p]] = n
		}
	}
	for _, k := range []string{"X", "Y", "WIDTH", "HEIGHT"} {
		if _, ok := fields[k]; !ok {
			return Rect{}, fmt.Errorf("missing geometry %s", k)
		}
	}
	r := Rect{fields["X"], fields["Y"], fields["WIDTH"], fields["HEIGHT"]}
	if r.Width <= 0 || r.Height <= 0 {
		return Rect{}, errors.New("invalid window geometry")
	}
	return r, nil
}
func intersects(a, b Rect) bool {
	return a.X < b.X+b.Width && b.X < a.X+a.Width && a.Y < b.Y+b.Height && b.Y < a.Y+a.Height
}
func collectDesktopStatus(ctx context.Context, query x11Query) DesktopStatus {
	s := DesktopStatus{Version: 1, Display: os.Getenv("DISPLAY"), Columns: 4, Rows: 2, Cells: []GridCell{}, Windows: []DesktopWindow{}, OccupiedCells: []int{}, FreeCells: []int{}}
	fail := func(err error) DesktopStatus {
		s.Error = err.Error()
		s.Available = false
		s.CanOpenOneCell = false
		s.FreeCells = []int{}
		return s
	}
	if s.Display == "" {
		return fail(errors.New("DISPLAY is unset"))
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	root, err := query(ctx, "xprop", "-root", "_NET_CURRENT_DESKTOP", "_NET_DESKTOP_GEOMETRY", "_NET_WORKAREA", "_NET_CLIENT_LIST_STACKING")
	if err != nil {
		return fail(err)
	}
	current, err := atomNumbers(root, "_NET_CURRENT_DESKTOP")
	if err != nil || len(current) < 1 {
		return fail(errors.New("current desktop unavailable"))
	}
	s.CurrentDesktop = current[0]
	screen, err := atomNumbers(root, "_NET_DESKTOP_GEOMETRY")
	if err != nil || len(screen) < 2 || screen[0] <= 0 || screen[1] <= 0 {
		return fail(errors.New("screen geometry unavailable"))
	}
	s.Screen = Rect{Width: screen[0], Height: screen[1]}
	areas, err := atomNumbers(root, "_NET_WORKAREA")
	off := s.CurrentDesktop * 4
	if err != nil || off < 0 || len(areas) < off+4 {
		return fail(errors.New("work area unavailable"))
	}
	s.WorkArea = Rect{areas[off], areas[off+1], areas[off+2], areas[off+3]}
	if s.WorkArea.Width <= 0 || s.WorkArea.Height <= 0 {
		return fail(errors.New("invalid work area"))
	}
	for row := 0; row < 2; row++ {
		for col := 0; col < 4; col++ {
			x0 := s.WorkArea.X + col*s.WorkArea.Width/4
			x1 := s.WorkArea.X + (col+1)*s.WorkArea.Width/4
			y0 := s.WorkArea.Y + row*s.WorkArea.Height/2
			y1 := s.WorkArea.Y + (row+1)*s.WorkArea.Height/2
			s.Cells = append(s.Cells, GridCell{row*4 + col, Rect{x0, y0, x1 - x0, y1 - y0}})
		}
	}
	ids, err := atomNumbers(root, "_NET_CLIENT_LIST_STACKING")
	if err != nil {
		return fail(err)
	}
	occupied := make([]bool, 8)
	for _, id := range ids {
		hexID := fmt.Sprintf("0x%x", id)
		props, e := query(ctx, "xprop", "-id", hexID, "_NET_WM_DESKTOP", "_NET_WM_STATE", "_NET_WM_WINDOW_TYPE", "_NET_WM_NAME", "WM_NAME")
		if e != nil {
			return fail(e)
		}
		desktop, e := atomNumbers(props, "_NET_WM_DESKTOP")
		if e != nil || len(desktop) < 1 {
			return fail(fmt.Errorf("window %s desktop unavailable", hexID))
		}
		if desktop[0] != s.CurrentDesktop && desktop[0] != int(^uint32(0)) {
			continue
		}
		if strings.Contains(props, "_NET_WM_STATE_HIDDEN") || strings.Contains(props, "_NET_WM_STATE_SKIP_TASKBAR") || strings.Contains(props, "_NET_WM_WINDOW_TYPE_DESKTOP") || strings.Contains(props, "_NET_WM_WINDOW_TYPE_DOCK") {
			continue
		}
		geomText, e := query(ctx, "xdotool", "getwindowgeometry", "--shell", hexID)
		if e != nil {
			return fail(e)
		}
		geom, e := shellGeometry(geomText)
		if e != nil {
			return fail(e)
		}
		if !intersects(geom, s.WorkArea) {
			continue
		}
		w := DesktopWindow{ID: hexID, Name: atomText(props, "_NET_WM_NAME"), Geometry: geom, Cells: []int{}}
		if w.Name == "" {
			w.Name = atomText(props, "WM_NAME")
		}
		for _, cell := range s.Cells {
			if intersects(geom, cell.Bounds) {
				w.Cells = append(w.Cells, cell.Index)
				occupied[cell.Index] = true
			}
		}
		s.Windows = append(s.Windows, w)
	}
	for i, used := range occupied {
		if used {
			s.OccupiedCells = append(s.OccupiedCells, i)
		} else {
			s.FreeCells = append(s.FreeCells, i)
		}
	}
	s.Available = true
	s.CanOpenOneCell = len(s.FreeCells) > 0
	return s
}
func carlDesktopCommand(args []string, out io.Writer) error {
	if len(args) != 0 {
		return errors.New("usage: carl desktop")
	}
	s := collectDesktopStatus(context.Background(), systemX11Query)
	if err := json.NewEncoder(out).Encode(s); err != nil {
		return err
	}
	if !s.Available {
		return errors.New(s.Error)
	}
	return nil
}

type GUILaunchResult struct {
	Version   int           `json:"version"`
	PID       int           `json:"pid"`
	LogPath   string        `json:"log_path"`
	Preflight DesktopStatus `json:"preflight"`
}

func launchGUI(args []string, out io.Writer, query x11Query) error {
	if len(args) < 2 || args[0] != "--" || args[1] == "" {
		return errors.New("usage: carl gui -- PROGRAM [ARG...]")
	}
	s := collectDesktopStatus(context.Background(), query)
	if !s.Available {
		return fmt.Errorf("desktop status unavailable: %s", s.Error)
	}
	if !s.CanOpenOneCell {
		return errors.New("desktop grid is full; ask the owner to free or select space")
	}
	state, err := root()
	if err != nil {
		return err
	}
	dir := filepath.Join(state, "carl", "gui-logs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	log, err := os.CreateTemp(dir, "gui-*.log")
	if err != nil {
		return err
	}
	defer log.Close()
	if err := log.Chmod(0600); err != nil {
		return err
	}
	cmd := exec.Command(args[1], args[2:]...)
	cmd.Stdin = nil
	cmd.Stdout = log
	cmd.Stderr = log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	result := GUILaunchResult{Version: 1, PID: cmd.Process.Pid, LogPath: log.Name(), Preflight: s}
	if err := json.NewEncoder(out).Encode(result); err != nil {
		return err
	}
	return cmd.Process.Release()
}
func carlGUICommand(args []string, out io.Writer) error { return launchGUI(args, out, systemX11Query) }
