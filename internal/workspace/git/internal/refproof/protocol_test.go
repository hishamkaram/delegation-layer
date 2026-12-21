package refproof

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitresult"
)

var errTestBrokenPipe = &os.PathError{Op: "write", Path: "|0", Err: errors.New("broken pipe")}

type refAbsenceBatchCase struct {
	name            string
	stdout          string
	stderr          string
	runErr          error
	wantProven      bool
	wantUnsupported bool
	wantErr         []error
}

func TestClassifyRefAbsenceBatch(t *testing.T) {
	unknown := "fatal: unknown command: symref-verify " + gitfixture.MissingRef + "\n"
	tests := []refAbsenceBatchCase{
		{name: "proven", stdout: refAbsenceProvenStdout, wantProven: true},
		{name: "unsupported", stdout: "start: ok\n", stderr: unknown, runErr: gitfixture.ExitError(128), wantUnsupported: true},
		{name: "success stderr", stdout: refAbsenceProvenStdout, stderr: "warning: x\n", wantErr: []error{ownedref.ErrRefUnreadable, errUnexpectedRefAbsenceOutput}},
		{name: "success stdout wrong", stdout: "start: ok\nprepare: ok\n", wantErr: []error{ownedref.ErrRefUnreadable, errUnexpectedRefAbsenceOutput}},
		{name: "existing ref refused", stdout: "start: ok\n", stderr: "fatal: cannot lock ref\n", runErr: gitfixture.ExitError(128), wantErr: []error{ownedref.ErrRefUnreadable}},
		{name: "unknown with extra text", stdout: "start: ok\n", stderr: unknown + "hint: x\n", runErr: gitfixture.ExitError(128), wantErr: []error{ownedref.ErrRefUnreadable}},
		{name: "unknown different ref", stdout: "start: ok\n", stderr: "fatal: unknown command: symref-verify " + gitfixture.MissingRef + "-other\n", runErr: gitfixture.ExitError(128), wantErr: []error{ownedref.ErrRefUnreadable}},
		{name: "unknown localized", stdout: "start: ok\n", stderr: "fatal: unbekannter Befehl: symref-verify " + gitfixture.MissingRef + "\n", runErr: gitfixture.ExitError(128), wantErr: []error{ownedref.ErrRefUnreadable}},
		{name: "unknown stdout empty", stderr: unknown, runErr: gitfixture.ExitError(128), wantErr: []error{ownedref.ErrRefUnreadable}},
		{name: "unknown other exit", stdout: "start: ok\n", stderr: unknown, runErr: gitfixture.ExitError(129), wantErr: []error{ownedref.ErrRefUnreadable, gitfixture.ExitError(129)}},
		{name: "unknown bounded output", stdout: "start: ok\n", stderr: unknown, runErr: errors.Join(gitfixture.ExitError(128), errors.New("git command output exceeded the scalar bound")), wantErr: []error{ownedref.ErrRefUnreadable}},
		{name: "unknown joined close", stdout: "start: ok\n", stderr: unknown, runErr: errors.Join(gitfixture.ExitError(128), gitfixture.ErrJoinedStreamClose), wantErr: []error{ownedref.ErrRefUnreadable, gitfixture.ErrJoinedStreamClose}},
		{name: "unknown context", stdout: "start: ok\n", stderr: unknown, runErr: errors.Join(gitfixture.ExitError(128), context.Canceled), wantErr: []error{ownedref.ErrRefUnreadable, context.Canceled}},
		{name: "unknown EPIPE", stdout: "start: ok\n", stderr: unknown, runErr: errors.Join(gitfixture.ExitError(128), errTestBrokenPipe), wantErr: []error{ownedref.ErrRefUnreadable, errTestBrokenPipe}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := Classify([]byte(test.stdout), []byte(test.stderr), test.runErr, gitfixture.MissingRef)
			switch {
			case test.wantProven:
				if err != nil {
					t.Fatalf("proven batch: %v", err)
				}
			case test.wantUnsupported:
				if !errors.Is(err, ErrUnsupported) || errors.Is(err, ownedref.ErrRefUnreadable) {
					t.Fatalf("error = %v, want only unsupported", err)
				}
			default:
				if errors.Is(err, ErrUnsupported) {
					t.Fatalf("near-miss selected the legacy fallback: %v", err)
				}
				gitfixture.AssertErrorsIs(t, err, test.wantErr)
			}
		})
	}
}

// The promotion predicate is exact: any drift from native Git's refusal of a
// submitted name keeps the batch's own classification and cause.
func TestClassifyOwnedRefAbsenceBatch(t *testing.T) {
	refs := []string{gitfixture.DanglingPrefix + "a", gitfixture.DanglingPrefix + "b"}
	refused := gitfixture.ExitError(gitresult.FatalExit)
	tests := map[string]struct {
		stdout, stderr string
		runErr         error
		hidden         bool
	}{
		"first member":      {stdout: danglingRefusedStdout, stderr: gitfixture.DanglingRefusal(refs[0]), runErr: refused, hidden: true},
		"last member":       {stdout: danglingRefusedStdout, stderr: gitfixture.DanglingRefusal(refs[1]), runErr: refused, hidden: true},
		"nonmember":         {stdout: danglingRefusedStdout, stderr: gitfixture.DanglingRefusal(gitfixture.DanglingPrefix + "c"), runErr: refused},
		"member prefix":     {stdout: danglingRefusedStdout, stderr: gitfixture.DanglingRefusal(gitfixture.DanglingPrefix), runErr: refused},
		"wording drift":     {stdout: danglingRefusedStdout, stderr: "fatal: prepare: cannot lock ref '" + refs[0] + "': dangling symbolic ref exists\n", runErr: refused},
		"ordinary existing": {stdout: danglingRefusedStdout, stderr: "fatal: prepare: cannot lock ref '" + refs[0] + "': reference already exists\n", runErr: refused},
		"extra stderr":      {stdout: danglingRefusedStdout, stderr: gitfixture.DanglingRefusal(refs[0]) + "warning: x\n", runErr: refused},
		"leading stderr":    {stdout: danglingRefusedStdout, stderr: "warning: x\n" + gitfixture.DanglingRefusal(refs[0]), runErr: refused},
		"extra stdout":      {stdout: danglingRefusedStdout + "prepare: ok\n", stderr: gitfixture.DanglingRefusal(refs[0]), runErr: refused},
		"no stdout":         {stderr: gitfixture.DanglingRefusal(refs[0]), runErr: refused},
		"other exit":        {stdout: danglingRefusedStdout, stderr: gitfixture.DanglingRefusal(refs[0]), runErr: gitfixture.ExitError(1)},
		"joined fault":      {stdout: danglingRefusedStdout, stderr: gitfixture.DanglingRefusal(refs[0]), runErr: errors.Join(refused, gitfixture.ErrJoinedStreamClose)},
		"clean exit":        {stdout: danglingRefusedStdout, stderr: gitfixture.DanglingRefusal(refs[0])},
		"unsupported":       {stdout: refAbsenceUnsupportedStdout, stderr: refAbsenceUnsupportedStderrPrefix + refs[0] + "\n", runErr: refused},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			want := Classify([]byte(test.stdout), []byte(test.stderr), test.runErr, refs[0])
			got := ClassifyOwned([]byte(test.stdout), []byte(test.stderr), test.runErr, refs)
			if errors.Is(got, ownedref.ErrHiddenOwnedRef) != test.hidden {
				t.Fatalf("hidden owned ref in %v = %v, want %v", got, !test.hidden, test.hidden)
			}
			if !sameClassification(got, want) {
				t.Fatalf("owned classification %v lost the batch classification %v", got, want)
			}
		})
	}
}

// sameClassification reports whether got keeps want's sentinels and text.
func sameClassification(got, want error) bool {
	for _, sentinel := range []error{ownedref.ErrRefUnreadable, ErrUnsupported, errUnexpectedRefAbsenceOutput} {
		if errors.Is(want, sentinel) != errors.Is(got, sentinel) {
			return false
		}
	}
	return strings.Contains(got.Error(), want.Error())
}

func TestClassifyDanglingControl(t *testing.T) {
	refused := gitfixture.ExitError(128)
	tests := map[string]struct {
		stdout, stderr string
		runErr         error
		refusal        bool
		accepted       bool
	}{
		"exact refusal":           {stdout: danglingRefusedStdout, stderr: gitfixture.DanglingRefusal(DanglingRef), runErr: refused, refusal: true},
		"accepted as absent":      {stdout: refAbsenceProvenStdout, accepted: true},
		"clean partial ack":       {stdout: "start: ok\nprepare: ok\n"},
		"clean ack with stderr":   {stdout: refAbsenceProvenStdout, stderr: "warning: x\n"},
		"clean without output":    {},
		"other ref refused":       {stdout: danglingRefusedStdout, stderr: "fatal: prepare: cannot lock ref '" + DanglingRef + "': reference already exists\n", runErr: refused},
		"other exit":              {stdout: danglingRefusedStdout, stderr: gitfixture.DanglingRefusal(DanglingRef), runErr: gitfixture.ExitError(1)},
		"joined stream close":     {stdout: danglingRefusedStdout, stderr: gitfixture.DanglingRefusal(DanglingRef), runErr: errors.Join(refused, gitfixture.ErrJoinedStreamClose)},
		"extra stdout":            {stdout: danglingRefusedStdout + "prepare: ok\n", stderr: gitfixture.DanglingRefusal(DanglingRef), runErr: refused},
		"extra stderr":            {stdout: danglingRefusedStdout, stderr: gitfixture.DanglingRefusal(DanglingRef) + "warning: x\n", runErr: refused},
		"acknowledged with fault": {stdout: refAbsenceProvenStdout, runErr: gitfixture.ErrJoinedStreamClose},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			accepted, err := ClassifyControl([]byte(test.stdout), []byte(test.stderr), test.runErr)
			if test.refusal {
				if err != nil || accepted {
					t.Fatalf("exact native refusal = %v, %v; want proven", accepted, err)
				}
				return
			}
			if accepted != test.accepted {
				t.Fatalf("proven acceptance = %v, want %v", accepted, test.accepted)
			}
			gitfixture.AssertErrorsIs(t, err, []error{ownedref.ErrRefUnreadable, ErrBulkUnprovable})
		})
	}
}
