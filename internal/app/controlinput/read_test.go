package controlinput

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"testing"
)

func TestConnectorJSONAcceptsPipeEOF(t *testing.T) {
	input, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := input.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		if closeErr := writer.Close(); closeErr != nil && !errors.Is(closeErr, os.ErrClosed) {
			t.Error(closeErr)
		}
	})
	if _, err := io.WriteString(writer, `{"value":"pipe"}`); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Value string `json:"value"`
	}
	if err := ReadJSON(t.Context(), "-", input, &decoded); err != nil {
		t.Fatalf("valid JSON ending at pipe EOF was rejected: %v", err)
	}
	if decoded.Value != "pipe" {
		t.Fatalf("decoded value = %q, want %q", decoded.Value, "pipe")
	}
	if _, err := input.Stat(); err != nil {
		t.Fatalf("command closed borrowed input: %v", err)
	}
}

// What is wrong with the input never hides a fault beside it.
func TestAnUnusableInputIsTheWholeError(t *testing.T) {
	path := t.TempDir()
	refused := ReadJSON(t.Context(), path, nil, &struct{}{})
	if got := Of(fmt.Errorf("read request: %w", refused)); got == nil || got.ReasonCode != "input_file_not_regular" {
		t.Fatalf("the refusal alone is not named: %v", refused)
	}
	closing := errors.New("close")
	if Of(nil) != nil || Of(errors.Join(refused, closing)) != nil {
		t.Fatal("the refusal hides a failed close")
	}
	for name, cause := range map[string]error{"denied": fs.ErrPermission, "not regular": errNotRegular} {
		got := Of(unreadable(errors.Join(cause, closing)))
		if got == nil || got.ReasonCode != "input_unreadable" || !errors.Is(got, closing) {
			t.Errorf("%s: a failed close reads as %+v", name, got)
		}
	}
}
