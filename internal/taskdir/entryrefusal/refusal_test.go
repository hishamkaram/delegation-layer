package entryrefusal_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"

	"golang.org/x/sys/unix"
)

var root = strings.Repeat("0a", 16)

func entry(name string) entryrefusal.Entry {
	return entryrefusal.Entry{RootID: root, Folder: "tasks", Kind: "task", Name: name}
}

// Each reason gives the one step that helps. An entry of the wrong kind may be
// moved, one that could not be checked may not.
func TestRefusalNamesTheEntryAndTheNextStep(t *testing.T) {
	for name, tc := range map[string]struct {
		refused error
		reason  string
		advice  string
	}{
		"unexpected":   {entry("odd").Unexpected(errors.New("private cause /Users/someone")), entryrefusal.Unexpected, "move it out of the state root"},
		"no directory": {entry("odd").Unopened(unix.ENOTDIR), entryrefusal.Unexpected, "move it out of the state root"},
		"link":         {entry("odd").Unopened(unix.ELOOP), entryrefusal.Unexpected, "move it out of the state root"},
		"unreadable":   {entry("odd").Unreadable(fs.ErrPermission), entryrefusal.Unreadable, "run the command again"},
		"vanished":     {entry("odd").Unopened(unix.ENOENT), entryrefusal.Unreadable, "run the command again"},
		"mixed":        {entry("odd").Unopened(errors.Join(unix.ENOTDIR, io.ErrClosedPipe)), entryrefusal.Unreadable, "run the command again"},
	} {
		t.Run(name, func(t *testing.T) {
			fact := entryrefusal.Of(tc.refused)
			if fact == nil || !entryrefusal.IsReason(fact.ReasonCode) {
				t.Fatalf("refusal = %v, want a named entry", tc.refused)
			}
			if fact.ReasonCode != tc.reason || fact.ResourceKind != "root" || fact.ResourceID != root || fact.Name != "tasks/odd" || fact.NextAction != "check_root" {
				t.Fatalf("fact = %+v", fact)
			}
			message := tc.refused.Error()
			if !strings.Contains(message, `task entry "odd" at tasks/odd`) || !strings.Contains(message, tc.advice) || strings.Contains(message, "private cause") {
				t.Fatalf("message = %q", message)
			}
			if !errors.Is(tc.refused, task.ErrEvidenceFault) || task.RecordAbsent(tc.refused) {
				t.Fatalf("class of %v, want an evidence fault that is no absence", tc.refused)
			}
		})
	}
}

// Another fault beside the refusal would still be there after the entry is
// corrected, so the caller keeps its own message.
func TestRefusalIsNamedOnlyWhenItIsTheWholeError(t *testing.T) {
	refused := entry("odd").Unexpected(nil)
	if entryrefusal.Of(prooferr.Classify(task.ErrEvidenceFault, refused)) == nil {
		t.Fatal("a reader's class hid the refusal")
	}
	if fact := entryrefusal.Of(errors.Join(refused, io.ErrClosedPipe)); fact != nil {
		t.Fatalf("joined fault = %+v, want no refusal", fact)
	}
	if fact := entryrefusal.Of(task.ErrEvidenceFault); fact != nil {
		t.Fatalf("other fault = %+v, want no refusal", fact)
	}
}

// An interruption says nothing about the entry, and a failed proof keeps its
// own class.
func TestRefusalLeavesUndecidedFailuresAlone(t *testing.T) {
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded, prooferr.ErrUncertainDurability} {
		for _, err := range []error{entry("odd").Unopened(cause), entryrefusal.Folder(root, "tasks", cause)} {
			if !errors.Is(err, cause) || entryrefusal.Of(err) != nil || errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("%v became %v", cause, err)
			}
		}
	}
}

func TestRefusalShowsAnySafeBoundedName(t *testing.T) {
	for name, tc := range map[string]struct{ raw, shown string }{
		"control":   {"a\nb\x1b[31m\x00", `a\nb\x1b[31m\x00`},
		"invisible": {"a\u202eb\u200b", `a\u202eb\u200b`},
		"quoted":    {`a"b\c`, `a\"b\\c`},
		"invalid":   {"a\xffb", `a\xffb`},
		"printable": {"Notizen für später.txt", "Notizen für später.txt"},
		"long":      {strings.Repeat("é", 127), strings.Repeat("é", 80) + "..."},
		"escapes":   {strings.Repeat("\x01", 255), strings.Repeat(`\x01`, 40) + "..."},
	} {
		t.Run(name, func(t *testing.T) {
			longest := entryrefusal.Entry{RootID: root, Folder: "gateway-origins/" + strings.Repeat("0", 64), Kind: "task", Name: tc.raw}
			fact := entryrefusal.Of(longest.Unexpected(nil))
			if fact == nil || fact.Name != longest.Folder+"/"+tc.shown {
				t.Fatalf("fact = %+v, want %q", fact, tc.shown)
			}
			if len(fact.Name) > 256 || !utf8.ValidString(fact.Message) || strings.IndexFunc(fact.Message, unicode.IsControl) >= 0 {
				t.Fatalf("name of %d bytes or message %q cannot be reported", len(fact.Name), fact.Message)
			}
		})
	}
}
