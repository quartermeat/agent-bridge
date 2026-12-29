package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"
)

// The interactive prompt owns all state. Only playback runs in the background.
type carlSpeech struct {
	enabled bool
	play    func(context.Context, string, []string) error
	cancel  context.CancelFunc
	done    <-chan error
}

func (s *carlSpeech) finish() {
	s.cancel()
	s.cancel, s.done = nil, nil
}

func (s *carlSpeech) stop() {
	if s.done != nil {
		s.cancel()
		<-s.done
		s.cancel, s.done = nil, nil
	}
}

func (s *carlSpeech) submit(ctx context.Context, line string, out io.Writer) bool {
	s.stop()
	fields := strings.Fields(line)
	if len(fields) == 0 || fields[0] != "/voice" {
		return false
	}
	wasOn := s.enabled
	switch strings.Join(fields[1:], " ") {
	case "":
		s.enabled = !s.enabled
	case "on":
		s.enabled = true
	case "off":
		s.enabled = false
	case "status":
	default:
		fmt.Fprintln(out, "Carl: use /voice [on|off|status].")
		return true
	}
	if !s.enabled {
		fmt.Fprintln(out, "Carl: voice is off.")
	} else {
		fmt.Fprintln(out, "Carl: voice is on.")
		if !wasOn {
			s.say(ctx, "It's Carl. Voice is on.")
		}
	}
	return true
}

func (s *carlSpeech) say(parent context.Context, reply string) {
	if !s.enabled {
		return
	}
	text := carlSpeechText(reply)
	if text == "" {
		return
	}
	s.stop()
	ctx, cancel := context.WithTimeout(parent, 3*time.Minute)
	done := make(chan error, 1)
	s.cancel, s.done = cancel, done
	go func() {
		done <- s.play(ctx, text, []string{"speak", "--voice", "rms", "--gain", "0"})
	}()
}

func carlSpeechText(reply string) string {
	var text strings.Builder
	var fence string
	for line := range strings.SplitSeq(reply, "\n") {
		line = strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(line, fence) && strings.Trim(line, fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			fence = line[:len(line)-len(strings.TrimLeft(line, line[:1]))]
			continue
		}
		if line == "" {
			continue
		}
		if text.Len() > 0 && text.Len() < maxSpeechBytes {
			text.WriteByte(' ')
		}
		for _, r := range line {
			if r == 0 {
				continue
			}
			if text.Len()+len(string(r)) > maxSpeechBytes {
				return strings.TrimSpace(text.String())
			}
			text.WriteRune(r)
		}
	}
	return strings.TrimSpace(text.String())
}
