package refstorage

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitfixture"
)

func TestClassifyRefStorage(t *testing.T) {
	tests := []struct {
		name   string
		stdout string
		stderr string
		runErr error
		want   Backend
	}{
		{name: "unset", runErr: gitfixture.ExitError(1), want: Files},
		{name: "files", stdout: "files\n", want: Files},
		{name: "reftable", stdout: "reftable\n", want: Reftable},
		{name: "ambiguous", stdout: "files\nreftable\n"},
		{name: "repeated", stdout: "files\nfiles\n"},
		{name: "payload", stdout: "files://elsewhere\n"},
		{name: "case", stdout: "Files\n"},
		{name: "reftable with stderr", stdout: "reftable\n", stderr: "warning: x\n"},
		{name: "unset with stderr", stderr: "warning: x\n", runErr: gitfixture.ExitError(1)},
		{name: "unset with joined close", runErr: errors.Join(gitfixture.ExitError(1), gitfixture.ErrJoinedStreamClose)},
		{name: "fatal", runErr: gitfixture.ExitError(128)},
		{name: "files with stderr", stdout: "files\n", stderr: "warning: x\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			storage, err := Classify([]byte(test.stdout), []byte(test.stderr), test.runErr)
			if test.want != 0 {
				if err != nil || storage != test.want {
					t.Fatalf("ref storage = %v, %v; want %v", storage, err, test.want)
				}
				return
			}
			gitfixture.AssertErrorsIs(t, err, []error{ErrUnprovable})
		})
	}
}

func TestInheritedRefBackendOverrideMatchesExactNames(t *testing.T) {
	if _, set := Override([]string{"GIT_REFERENCE_BACKEND_X=1", "XGIT_REF_STORAGE_FORMAT=1", "PATH=/bin"}); set {
		t.Fatal("unrelated variable selected a backend override")
	}
	if variable, set := Override([]string{"GIT_REFERENCE_BACKEND="}); !set || variable != "GIT_REFERENCE_BACKEND" {
		t.Fatalf("empty inherited override = %q, %v; want refused", variable, set)
	}
}
