package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Keep cleanup in the interactive process. Cancelling a child running "speak"
// would kill it before it could restore Spotify.
func playCarlSpeech(ctx context.Context, text string, args []string) error {
	run := func(name string, argv []string, dir string) error {
		cmd := exec.CommandContext(ctx, name, argv...)
		cmd.Dir = dir
		return cmd.Run()
	}
	return speakWith(args[1:], strings.NewReader(text), exec.LookPath, carlPlayback(ctx, runPactl, run))
}

// Older prompts kill the entire speak process group on interruption. Give
// this subprocess its own volume, but never leave it responsible for music.
func carlSpeak(args []string) error {
	return speakWith(args, os.Stdin, exec.LookPath, carlPlayback(context.Background(), nil, runSpeechCommand))
}

func carlPlayback(ctx context.Context, pactl pactlRunner, run speechRunner) speechRunner {
	return func(name string, argv []string, dir string) error {
		if filepath.Base(name) != "paplay" {
			return run(name, argv, dir)
		}
		// A generic paplay stream can inherit a previously saved zero volume.
		argv = append([]string{"--client-name=Carl", "--stream-name=Carl voice", "--volume=65536"}, argv...)
		if pactl == nil {
			return run(name, argv, dir)
		}
		return duckSpotify(ctx, pactl, 8*time.Second, func() error { return run(name, argv, dir) })
	}
}

type pactlRunner func(context.Context, ...string) ([]byte, error)

func runPactl(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "pactl", args...)
	cmd.WaitDelay = 100 * time.Millisecond
	return cmd.Output()
}

type musicStream struct {
	index  uint32
	serial string
}

func (run pactlRunner) command(parent context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, 350*time.Millisecond)
	defer cancel()
	return run(ctx, args...)
}

func (run pactlRunner) spotify(ctx context.Context, target *musicStream) (musicStream, bool, error) {
	data, err := run.command(ctx, "-f", "json", "list", "sink-inputs")
	if err != nil {
		return musicStream{}, false, err
	}
	var streams []struct {
		Index        *uint32
		Mute, Corked *bool
		Properties   map[string]string
	}
	if err := json.Unmarshal(data, &streams); err != nil {
		return musicStream{}, false, err
	}
	for _, s := range streams {
		p := s.Properties
		if s.Index == nil || s.Mute == nil || p["object.serial"] == "" || !strings.EqualFold(p["application.name"], "Spotify") || p["media.role"] != "music" {
			continue
		}
		id := musicStream{*s.Index, p["object.serial"]}
		if target == nil {
			if !*s.Mute && s.Corked != nil && !*s.Corked {
				return id, true, nil
			}
		} else if *target == id && *s.Mute {
			// Restore even if the listener paused during speech.
			return id, true, nil
		}
	}
	return musicStream{}, false, nil
}

func (run pactlRunner) restore(id musicStream) {
	ctx := context.Background()
	for range 2 {
		_, muted, err := run.spotify(ctx, &id)
		if err != nil {
			continue
		}
		if !muted {
			return
		}
		if _, err = run.command(ctx, "set-sink-input-mute", strconv.FormatUint(uint64(id.index), 10), "0"); err == nil {
			return
		}
	}
	fmt.Fprintln(os.Stderr, "Carl: Spotify may still be muted. Check its playback stream.")
}

func duckSpotify(ctx context.Context, run pactlRunner, limit time.Duration, play func() error) error {
	id, found, _ := run.spotify(ctx, nil)
	if !found {
		return play()
	}
	// A timeout can occur after the server has already applied a mute.
	if _, err := run.command(ctx, "set-sink-input-mute", strconv.FormatUint(uint64(id.index), 10), "1"); err != nil {
		run.restore(id)
		return play()
	}
	done := make(chan struct{})
	timer := time.AfterFunc(limit, func() {
		defer close(done)
		run.restore(id)
	})
	defer func() {
		if timer.Stop() {
			run.restore(id)
		} else {
			<-done
		}
	}()
	return play()
}
