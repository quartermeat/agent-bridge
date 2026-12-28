package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"unicode/utf8"

	"golang.org/x/term"
)

// Only the interactive prompt owns the terminal. The model, admin confirmations
// and /restart always see the original terminal settings.
type carlPrompt struct {
	in, out *os.File
	scan    *bufio.Scanner
	keys    *carlKeys
	editor  *term.Terminal
	saved   *syscall.Termios
	signals chan os.Signal
}

func newCarlPrompt(in, out *os.File) *carlPrompt {
	p := &carlPrompt{in: in, out: out}
	if harnessIsTTY(in) && harnessIsTTY(out) {
		p.signals = make(chan os.Signal, 4)
		p.keys = &carlKeys{Reader: bufio.NewReader(in)}
		p.clearHistory()
	} else {
		p.scan = bufio.NewScanner(in)
		p.scan.Buffer(make([]byte, 4096), 1<<20)
	}
	return p
}

func (p *carlPrompt) clearHistory() {
	if p.keys == nil {
		return
	}
	// A new editor discards both the 100-line in-memory ring and any draft.
	p.editor = term.NewTerminal(struct {
		io.Reader
		io.Writer
	}{p.keys, p.out}, "carl> ")
	p.editor.AutoCompleteCallback = editCarlKey
}

func (p *carlPrompt) begin() error {
	if p.editor == nil {
		fmt.Fprint(p.out, "carl> ")
		return nil
	}
	fd := int(p.in.Fd())
	old, err := getTermios(fd)
	if err != nil {
		return err
	}
	// Keep ISIG so Ctrl-C can still cancel an asynchronous timer callback.
	mode := old
	mode.Lflag &^= syscall.ECHO | syscall.ICANON | syscall.IEXTEN
	mode.Iflag &^= syscall.ICRNL | syscall.IXON
	mode.Oflag &^= syscall.OPOST
	mode.Cc[syscall.VMIN], mode.Cc[syscall.VTIME] = 1, 0
	signal.Notify(p.signals, syscall.SIGWINCH, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGTSTP, syscall.SIGQUIT)
	if err := setTermios(fd, mode); err != nil {
		signal.Stop(p.signals)
		return err
	}
	p.saved = &old
	p.resize()
	p.editor.SetBracketedPasteMode(true)
	return nil
}

func (p *carlPrompt) resize() {
	if w, h, err := term.GetSize(int(p.in.Fd())); err == nil && w > 0 {
		p.editor.SetSize(w, h)
	}
}

func (p *carlPrompt) suspend() error {
	if err := p.end(); err != nil {
		return err
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGSTOP); err != nil {
		return err
	}
	if err := p.begin(); err != nil {
		return err
	}
	_, err := fmt.Fprintln(p.editor)
	return err
}

func (p *carlPrompt) end() error {
	if p.saved == nil {
		return nil
	}
	p.editor.SetBracketedPasteMode(false)
	defer signal.Stop(p.signals)
	if err := setTermios(int(p.in.Fd()), *p.saved); err != nil {
		return err
	}
	p.saved = nil
	return nil
}

func (p *carlPrompt) read() (string, error) {
	if p.editor != nil {
		p.keys.remaining = 1 << 20
		line, err := p.editor.ReadLine()
		if errors.Is(err, term.ErrPasteIndicator) {
			err = nil
		}
		return line, err
	}
	if p.scan.Scan() {
		return p.scan.Text(), nil
	}
	if err := p.scan.Err(); err != nil {
		return "", err
	}
	return "", io.EOF
}

// While editing, route asynchronous messages through the terminal's
// synchronized Writer. It repaints both the current draft and its cursor.
func (p *carlPrompt) notify(s *harnessSession, work func(io.Writer) bool) {
	if p.editor == nil {
		if work(p.out) {
			fmt.Fprint(p.out, "carl> ")
		}
		return
	}
	out, warnings := s.Output, s.Warnings
	s.Output, s.Warnings = p.editor, p.editor
	defer func() { s.Output, s.Warnings = out, warnings }()
	work(p.editor)
}

// Normalize escape variants across terminal emulators. Flatten bracketed
// pastes so an embedded return can never submit the line or run a command.
type carlKeys struct {
	*bufio.Reader
	paste     bool
	pending   bytes.Buffer
	remaining int
}

const deleteAtCursor = 24

func editCarlKey(line string, pos int, key rune) (string, int, bool) {
	if key == deleteAtCursor {
		_, n := utf8.DecodeRuneInString(line[pos:])
		return line[:pos] + line[pos+n:], pos, true
	}
	return "", 0, false
}

func (r *carlKeys) Read(b []byte) (int, error) {
	if r.pending.Len() > 0 {
		return r.pending.Read(b)
	}
	// Group printable input into literal spans. This avoids copying the draft
	// for every autocomplete callback and x/term's 4096 typed-rune cut-off.
	literal := false
	stopText := func() {
		if literal {
			r.pending.WriteString("\x1b[201~")
			literal = false
		}
	}
	for r.pending.Len() == 0 || (r.Buffered() > 0 && r.pending.Len() < 224) {
		c, size, err := r.ReadRune()
		if err != nil {
			return 0, err
		}
		r.remaining -= size
		if r.remaining < 0 {
			return 0, errors.New("prompt exceeds 1 MiB")
		}
		if c == '\x1b' {
			key := r.escape()
			if key == "[201~" && r.paste {
				r.paste = false
				continue
			} else if r.paste {
				continue
			} else if key == "[200~" {
				r.paste = true
				continue
			} else {
				switch key {
				case "[3~":
					c = deleteAtCursor
				case "[1~", "[7~", "OH":
					c = 1
				case "[4~", "[8~", "OF":
					c = 5
				case "OA", "OB", "OC", "OD":
					key = "[" + key[1:]
				case "[A", "[B", "[C", "[D", "[F", "[H", "[1;3C", "[1;3D":
				default:
					continue
				}
			}
			if c == '\x1b' {
				stopText()
				r.pending.WriteString("\x1b" + key)
				continue
			}
		}
		if r.paste && (c < ' ' || c == 127) {
			c = ' '
		}
		if c == utf8.RuneError {
			c = '?'
		}
		if c < ' ' || c == 127 {
			stopText()
		} else if !literal {
			r.pending.WriteString("\x1b[200~")
			literal = true
		}
		r.pending.WriteRune(c)
		if c == '\r' || c == '\n' {
			break
		}
	}
	stopText()
	return r.pending.Read(b)
}

func (r *carlKeys) escape() string {
	prefix, err := r.ReadByte()
	if err != nil {
		return ""
	}
	if prefix != '[' && prefix != 'O' {
		r.UnreadByte()
		return ""
	}
	var seq strings.Builder
	seq.WriteByte(prefix)
	for seq.Len() < 16 {
		c, err := r.ReadByte()
		if err != nil {
			return ""
		}
		if c < 0x20 {
			r.UnreadByte()
			return ""
		}
		seq.WriteByte(c)
		if c >= 0x40 {
			break
		}
	}
	return seq.String()
}
