package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

const musicFixture = `[{"index":4,"mute":%t,"corked":false,"properties":{"application.name":"Spotify","media.role":"music","object.serial":"100"}}]`

func TestCarlSpeechPlayback(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls []string
	muted := false
	pactl := func(c context.Context, args ...string) ([]byte, error) {
		if _, ok := c.Deadline(); !ok || c.Err() != nil {
			t.Fatal("missing deadline or cancelled restore")
		}
		switch op := strings.Join(args, " "); op {
		case "-f json list sink-inputs":
			return []byte(fmt.Sprintf(musicFixture, muted)), nil
		case "set-sink-input-mute 4 1":
			muted = true
		case "set-sink-input-mute 4 0":
			muted = false
		default:
			t.Fatal(op)
		}
		calls = append(calls, args[2])
		return nil, nil
	}
	run := carlPlayback(ctx, pactl, func(name string, args []string, dir string) error {
		calls = append(calls, name)
		if name == "/bin/paplay" {
			if !muted || strings.Join(args, " ") != "--client-name=Carl --stream-name=Carl voice --volume=65536 speech.wav" {
				t.Fatal(muted, args)
			}
			cancel()
			return ctx.Err()
		}
		return nil
	})
	err := speakWith([]string{"--voice", "rms", "--gain", "0"}, strings.NewReader("hello"), func(name string) (string, error) { return "/bin/" + name, nil }, run)
	if !errors.Is(err, context.Canceled) || muted || strings.Join(calls, " ") != "/bin/ffmpeg 1 /bin/paplay 0" {
		t.Fatal(err, calls)
	}
}

func TestDuckSkip(t *testing.T) {
	active := fmt.Sprintf(musicFixture, false)
	for _, data := range []string{"", "bad", fmt.Sprintf(musicFixture, true), strings.Replace(active, "Spotify", "Other", 1), strings.Replace(active, "music", "video", 1), strings.Replace(active, "100", "", 1), strings.Replace(active, `"corked":false`, `"corked":true`, 1)} {
		played := false
		err := duckSpotify(t.Context(), func(ctx context.Context, args ...string) ([]byte, error) {
			if args[0] != "-f" {
				t.Fatal(data, args)
			}
			if data == "" {
				return nil, errors.New("missing pactl")
			}
			return []byte(data), nil
		}, time.Second, func() error { played = true; return nil })
		if !played || err != nil {
			t.Fatal(data, err)
		}
	}
}

func TestDuckRestore(t *testing.T) {
	for _, scenario := range []string{"reused", "paused", "timeout", "retry", "manual unmute", "long", "error"} {
		t.Run(scenario, func(t *testing.T) {
			restored := make(chan struct{})
			muted := false
			attempts := 0
			pactl := func(ctx context.Context, args ...string) ([]byte, error) {
				switch strings.Join(args, " ") {
				case "-f json list sink-inputs":
					data := fmt.Sprintf(musicFixture, muted)
					if muted {
						switch scenario {
						case "reused":
							data = strings.Replace(data, "100", "101", 1)
						case "paused":
							data = strings.Replace(data, `"corked":false`, `"corked":true`, 1)
						case "manual unmute":
							data = fmt.Sprintf(musicFixture, false)
						}
					}
					return []byte(data), nil
				case "set-sink-input-mute 4 1":
					muted = true
					if scenario == "timeout" {
						<-ctx.Done()
						return nil, ctx.Err()
					}
				case "set-sink-input-mute 4 0":
					attempts++
					if scenario == "retry" && attempts == 1 {
						return nil, errors.New("temporary")
					}
					muted = false
					close(restored)
				default:
					t.Error(args)
				}
				return nil, nil
			}
			limit := time.Second
			if scenario == "long" {
				limit = time.Millisecond
			}
			failure := errors.New("paplay failed")
			err := duckSpotify(t.Context(), pactl, limit, func() error {
				if scenario == "long" || scenario == "timeout" {
					select {
					case <-restored:
					case <-time.After(time.Second):
						t.Error("music not restored during playback")
					}
				}
				return failure
			})
			skip := scenario == "reused" || scenario == "manual unmute"
			if err != failure || muted != skip || (skip && attempts != 0) {
				t.Fatal(err, muted, attempts)
			}
		})
	}
}

func TestCarlSpeechLegacyPlayback(t *testing.T) {
	var got string
	run := carlPlayback(t.Context(), nil, func(name string, args []string, dir string) error {
		got = strings.Join(args, " ")
		return nil
	})
	if err := run("/bin/paplay", []string{"speech.wav"}, "."); err != nil || got != "--client-name=Carl --stream-name=Carl voice --volume=65536 speech.wav" {
		t.Fatal(err, got)
	}
}
