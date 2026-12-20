package namefixture

import (
	"errors"
	"os"
	"syscall"
	"testing"
)

func TestDeviceFixtureNameFallbackRequiresExactIllegalByteSequence(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want string
	}{
		{"accepted", nil, "/fixture/name\xff"},
		{"illegal bytes", syscall.EILSEQ, "/fixture/name-λ"},
		{"OS path wrapper", &os.PathError{Op: "open", Path: "/fixture/name\xff", Err: syscall.EILSEQ}, "/fixture/name-λ"},
		{"permission", syscall.EACCES, ""},
		{"absent parent", syscall.ENOENT, ""},
		{"other capability", syscall.ENOTSUP, ""},
		{"joined unrelated fault", errors.Join(syscall.EILSEQ, syscall.EACCES), ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := deviceFixtureCreatedPath("/fixture/name\xff", "/fixture/name-λ", test.err)
			if got != test.want || (test.want == "" && !errors.Is(err, test.err)) || (test.want != "" && err != nil) {
				t.Fatalf("fixture fallback changed error or filename: %q, %v", got, err)
			}
		})
	}
}
