package lines

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestLinesOfAGrowingFile(t *testing.T) {
	long := strings.Repeat("x", 3*blockBytes)
	file := []byte("one\n\n" + long + "\nlast")
	finder := NewFinder(bytes.NewReader(file), 0)
	next := func(size int) string {
		t.Helper()
		line, found, err := finder.Next(int64(size))
		if err != nil {
			t.Fatal(err)
		}
		if !found {
			return "none"
		}
		if line.Next != line.End+1 || file[line.End] != '\n' {
			t.Fatalf("line %+v does not end at its newline", line)
		}
		return string(file[line.Start:line.End])
	}
	for _, step := range []struct {
		size int
		want string
	}{{2, "none"}, {4, "one"}, {4, "none"}, {5, ""}, {5 + blockBytes, "none"}, {5 + len(long), "none"}, {6 + len(long), long}, {len(file), "none"}} {
		if got := next(step.size); got != step.want {
			t.Fatalf("first %d bytes: %d characters, want %d", step.size, len(got), len(step.want))
		}
	}
	if line, found := finder.Rest(int64(len(file))); !found || line.End != line.Next || string(file[line.Start:line.End]) != "last" {
		t.Fatalf("rest %+v %v", line, found)
	}
	if _, found := finder.Rest(int64(len(file))); found {
		t.Fatal("the rest was returned twice")
	}
}

// countingReader counts the bytes it is asked for.
type countingReader struct {
	io.ReaderAt
	asked int
}

func (r *countingReader) ReadAt(data []byte, offset int64) (int, error) {
	r.asked += len(data)
	return r.ReaderAt.ReadAt(data, offset)
}

func TestShortLinesAreReadOnce(t *testing.T) {
	const size = 3*blockBytes + 10
	file := &countingReader{ReaderAt: strings.NewReader(strings.Repeat("\n", size))}
	finder, lines := NewFinder(file, 0), 0
	for {
		line, found, err := finder.Next(size)
		if err != nil {
			t.Fatal(err)
		}
		if !found {
			break
		}
		if line != (Line{Start: int64(lines), End: int64(lines), Next: int64(lines) + 1}) {
			t.Fatalf("line %d is %+v", lines, line)
		}
		lines++
	}
	if lines != size || file.asked != size {
		t.Fatalf("%d lines took %d bytes of reading, want %d of both", lines, file.asked, size)
	}
}

func TestTailStartsAtTheLineItLandsIn(t *testing.T) {
	long := strings.Repeat("x", 2*blockBytes+5)
	for _, test := range []struct {
		name, file string
		tail, want int64
	}{
		{"empty", "", 10, 0},
		{"shorter than the tail", "a\nb\n", 10, 0},
		{"exactly the tail", "a\nb\n", 4, 0},
		{"at a line start", "aa\nbb\n", 3, 3},
		{"inside a line", "aa\nbb\ncc\n", 5, 3},
		{"at a newline", "aa\nbb\n", 4, 0},
		{"long line", "first\n" + long, 10, 6},
		{"no newline at all", long, 10, 0},
	} {
		got, err := TailStart(strings.NewReader(test.file), int64(len(test.file)), test.tail)
		if err != nil || got != test.want {
			t.Errorf("%s: %d %v, want %d", test.name, got, err, test.want)
		}
	}
}

func TestAFileThatIsShorterThanItsSizeIsAnError(t *testing.T) {
	if _, _, err := NewFinder(strings.NewReader("abc"), 0).Next(10); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("finder: %v", err)
	}
	if _, err := TailStart(strings.NewReader("abc"), 10, 1); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("tail: %v", err)
	}
}
