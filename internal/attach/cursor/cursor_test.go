package cursor

import (
	"encoding/base64"
	"errors"
	"math"
	"strings"
	"testing"
)

func full() Cursor {
	exit := 4
	object := strings.Repeat("a", 64)
	position := Position{Object: object, Size: math.MaxInt64, Offset: math.MaxInt64, Sent: math.MaxInt}
	c := New(strings.Repeat("b", 32), strings.Repeat("c", 32), strings.Repeat("r", 128), true)
	c.Journal, c.Result, c.Ended = math.MaxUint64, math.MaxInt64, &exit
	c.Omitted = Omitted{Stdout: math.MaxInt64, Stderr: math.MaxInt64}
	c.Output, c.NativeStdout, c.NativeStderr = position, position, position
	return c
}

func TestTheLargestCursorSurvivesARoundTrip(t *testing.T) {
	want := full()
	text, err := want.Encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := Resume(text, New(want.RootID, want.TaskID, want.Converter, true))
	if err != nil {
		t.Fatal(err)
	}
	if got.Ended == nil || *got.Ended != 4 {
		t.Fatalf("ended %v", got.Ended)
	}
	got.Ended, want.Ended = nil, nil
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestDamagedCursorsAreRefused(t *testing.T) {
	started := New(strings.Repeat("b", 32), strings.Repeat("c", 32), "r", false)
	encode := func(change func(*Cursor)) string {
		c := started
		change(&c)
		text, err := c.Encode()
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	for name, text := range map[string]string{
		"not base64":         "%%%",
		"not JSON":           base64.RawURLEncoding.EncodeToString([]byte("{")),
		"unknown field":      base64.RawURLEncoding.EncodeToString([]byte(`{"version":1,"root_id":"` + started.RootID + `","task_id":"` + started.TaskID + `","converter":"r","more":1}`)),
		"too long":           strings.Repeat("a", maxBytes+1),
		"another version":    encode(func(c *Cursor) { c.Version = 2 }),
		"negative result":    encode(func(c *Cursor) { c.Result = -1 }),
		"negative omission":  encode(func(c *Cursor) { c.Omitted.Stderr = -1 }),
		"place without file": encode(func(c *Cursor) { c.Output.Offset = 1 }),
		"place behind the end": encode(func(c *Cursor) {
			c.Output = Position{Object: strings.Repeat("a", 64), Size: 1, Offset: 2}
		}),
	} {
		if _, err := Resume(text, started); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Resume(encode(func(*Cursor) {}), started); err != nil {
		t.Fatalf("an unchanged cursor was refused: %v", err)
	}
}
