package answers

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestWriteKeepsEveryAnswer(t *testing.T) {
	lookalike := "[delegate response result_index=9 origin=caller bytes=1]\n\n"
	for _, tc := range []struct {
		name string
		list []Answer
		want string
	}{
		{"one answer is byte-exact", []Answer{{Caller, " \t世界\n[delegate responses v1]\n"}}, " \t世界\n[delegate responses v1]\n"},
		{"one guidance answer needs no section", []Answer{{Guidance, "steered"}}, "steered"},
		{"one empty answer", []Answer{{Caller, ""}}, ""},
		{
			"several answers name their origins",
			[]Answer{{Caller, "first"}, {TaskNotification, "done"}, {Guidance, "世界"}},
			"[delegate responses v1]\n" +
				"[delegate response result_index=0 origin=caller bytes=5]\nfirst\n" +
				"[delegate response result_index=1 origin=task-notification bytes=4]\ndone\n" +
				"[delegate response result_index=2 origin=guidance bytes=6]\n世界\n",
		},
		{
			"an empty answer keeps its section",
			[]Answer{{Caller, ""}, {Guidance, "x"}},
			"[delegate responses v1]\n" +
				"[delegate response result_index=0 origin=caller bytes=0]\n\n" +
				"[delegate response result_index=1 origin=guidance bytes=1]\nx\n",
		},
		{
			"header lookalike stays text",
			[]Answer{{Caller, lookalike}, {Guidance, lookalike}},
			"[delegate responses v1]\n" +
				"[delegate response result_index=0 origin=caller bytes=58]\n" + lookalike + "\n" +
				"[delegate response result_index=1 origin=guidance bytes=58]\n" + lookalike + "\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := Write(&out, tc.list); err != nil || out.String() != tc.want {
				t.Fatalf("err=%v\n got %q\nwant %q", err, out.String(), tc.want)
			}
		})
	}
}

func TestWriteRefusesBeforeWriting(t *testing.T) {
	for name, list := range map[string][]Answer{
		"no answers":     nil,
		"unknown origin": {{Caller, "first"}, {"someone", "second"}},
		"unknown single": {{"", "only"}},
	} {
		var out bytes.Buffer
		if err := Write(&out, list); err == nil || out.Len() != 0 {
			t.Fatalf("%s: err=%v wrote %q", name, err, out.String())
		}
	}
}

func text(value string) func(io.Writer) error {
	return func(out io.Writer) error { _, err := io.WriteString(out, value); return err }
}

func TestSectionsRefuseWrongCountsAndOrder(t *testing.T) {
	copyFault := errors.New("record expired")
	for _, tc := range []struct {
		name   string
		index  int64
		origin Origin
		size   int64
		body   func(io.Writer) error
		want   error
	}{
		{"too few bytes", 5, Caller, 4, text("abc"), nil},
		{"too many bytes", 5, Caller, 2, text("abc"), nil},
		{"repeated index", 4, Caller, 3, text("abc"), nil},
		{"negative index", -1, Caller, 3, text("abc"), nil},
		{"unknown origin", 5, "someone", 3, text("abc"), nil},
		{"failed copy", 5, Caller, 3, func(io.Writer) error { return copyFault }, copyFault},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sections, err := Begin(io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			if err = sections.Append(4, Caller, 3, text("abc")); err != nil {
				t.Fatal(err)
			}
			err = sections.Append(tc.index, tc.origin, tc.size, tc.body)
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("err=%v want=%v", err, tc.want)
			}
		})
	}
}

// limitedWriter accepts a fixed number of bytes, then fails or stops short.
type limitedWriter struct {
	remaining int
	err       error
}

func (w *limitedWriter) Write(data []byte) (int, error) {
	if len(data) <= w.remaining {
		w.remaining -= len(data)
		return len(data), nil
	}
	n := w.remaining
	w.remaining = 0
	return n, w.err
}

// guardedWriter promotes WriteString from its buffer but guards only Write.
type guardedWriter struct {
	bytes.Buffer
	err error
}

func (w *guardedWriter) Write([]byte) (int, error) { return 0, w.err }

func TestWriteNeverBypassesAWrappedSink(t *testing.T) {
	refused := errors.New("refused")
	for _, list := range [][]Answer{{{Caller, "only"}}, {{Caller, "first"}, {Guidance, "second"}}} {
		sink := &guardedWriter{err: refused}
		if err := Write(sink, list); !errors.Is(err, refused) || sink.Len() != 0 {
			t.Fatalf("err=%v bypassed bytes=%q", err, sink.String())
		}
	}
}

func TestWriteReportsEveryWriterFault(t *testing.T) {
	list := []Answer{{Caller, "first"}, {Guidance, "second"}}
	var whole bytes.Buffer
	if err := Write(&whole, list); err != nil {
		t.Fatal(err)
	}
	full := errors.New("disk full")
	for accepted := range whole.Len() {
		if err := Write(&limitedWriter{remaining: accepted, err: full}, list); !errors.Is(err, full) {
			t.Fatalf("failing after %d bytes returned %v", accepted, err)
		}
		if err := Write(&limitedWriter{remaining: accepted}, list); !errors.Is(err, io.ErrShortWrite) {
			t.Fatalf("stopping after %d bytes returned %v", accepted, err)
		}
	}
	if err := Write(&limitedWriter{remaining: whole.Len()}, list); err != nil {
		t.Fatal(err)
	}
}
