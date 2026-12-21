package gitabsence

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	workspacegit "github.com/hishamkaram/delegation-layer/internal/workspace/git"
)

// DanglingRefBehavior is how a modeled Git release answers symref-verify of
// a dangling symbolic ref.
type DanglingRefBehavior int

const (
	// AcceptsDanglingRef answers every absence batch as accepted, as Git
	// 2.47.3 and 2.49.1 do for a dangling symbolic ref.
	AcceptsDanglingRef DanglingRefBehavior = iota + 1
	// RefusesDanglingRef refuses a batch that names a symbolic ref with Git
	// 2.52.0's exact exit, acknowledgement and diagnostic, and otherwise runs
	// the batch natively.
	RefusesDanglingRef
)

// acceptingAbsenceRunner runs native Git but answers every symref-verify
// absence batch as accepted, as Git 2.47.3 and 2.49.1 do for a dangling
// symbolic ref. Every other command, including the per-name symbolic-ref
// observation and every repository change, is native.
type acceptingAbsenceRunner struct{}

func (acceptingAbsenceRunner) Run(ctx context.Context, command *exec.Cmd) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !slices.Contains(command.Args, "update-ref") || command.Stdin == nil {
		return command.Run()
	}
	input, err := io.ReadAll(command.Stdin)
	if err != nil {
		return err
	}
	if !bytes.Contains(input, []byte("symref-verify ")) {
		command.Stdin = bytes.NewReader(input)
		return command.Run()
	}
	_, err = io.WriteString(command.Stdout, "start: ok\nprepare: ok\nabort: ok\n")
	return err
}

// refusingAbsenceRunner runs native Git, except that an absence batch naming
// a symbolic ref is refused as Git 2.52.0 and later refuse a dangling one, so
// the refusal does not depend on the host Git release.
type refusingAbsenceRunner struct{}

func (refusingAbsenceRunner) Run(ctx context.Context, command *exec.Cmd) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !slices.Contains(command.Args, "update-ref") || command.Stdin == nil {
		return command.Run()
	}
	input, err := io.ReadAll(command.Stdin)
	if err != nil {
		return err
	}
	command.Stdin = bytes.NewReader(input)
	for _, record := range bytes.Split(input, []byte{0}) {
		name, verify := bytes.CutPrefix(record, []byte("symref-verify "))
		if !verify {
			continue
		}
		symbolic, observeErr := nativeSymbolicRef(command, string(name))
		if observeErr != nil {
			return observeErr
		}
		if symbolic {
			if _, err = io.WriteString(command.Stdout, "start: ok\n"); err != nil {
				return err
			}
			if _, err = io.WriteString(command.Stderr, "fatal: prepare: cannot lock ref '"+string(name)+"': dangling symref already exists\n"); err != nil {
				return err
			}
			return modeledGitExitError(128)
		}
	}
	return command.Run()
}

// nativeSymbolicRef observes name in command's repository without following
// a symbolic chain; only an ordinary exit 1 means it is not symbolic.
func nativeSymbolicRef(command *exec.Cmd, name string) (bool, error) {
	observe := exec.Command(command.Path, "-C", command.Args[2], "symbolic-ref", "--quiet", "--no-recurse", name)
	observe.Env = command.Env
	err := observe.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

// modeledGitExitError is the ordinary exit status of a modeled Git refusal.
type modeledGitExitError int

func (e modeledGitExitError) Error() string { return "exit status " + strconv.Itoa(int(e)) }

func (e modeledGitExitError) ExitCode() int { return int(e) }

// AffectedGit is native Git, isolated from user and system configuration,
// whose absence verification behaves like a Git release with the chosen
// dangling-ref behavior.
type AffectedGit struct {
	Git  workspacegit.Git
	Base string
}

// NewAffectedGit resolves native Git and isolates it under a new canonical
// temporary base, which the test owns and removes.
func NewAffectedGit(t *testing.T, behavior DanglingRefBehavior) AffectedGit {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	executable, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	var runner workspacegit.CommandRunner
	switch behavior {
	case AcceptsDanglingRef:
		runner = acceptingAbsenceRunner{}
	case RefusesDanglingRef:
		runner = refusingAbsenceRunner{}
	default:
		t.Fatalf("unknown dangling ref behavior %d", behavior)
	}
	return AffectedGit{Base: base, Git: workspacegit.Git{Runner: runner, Executable: executable, Environment: []string{
		"PATH=" + os.Getenv("PATH"),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + filepath.Join(base, "global-config"),
		"GIT_CEILING_DIRECTORIES=" + base,
		"LC_ALL=C",
	}}}
}

// Run runs native Git in directory with the isolated environment and returns
// its output without the final newline. Any failure fails the test.
func (g AffectedGit) Run(t *testing.T, directory string, args ...string) string {
	t.Helper()
	output, err := g.output(directory, args...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return output
}

// Succeeds reports whether native Git exits zero; only an ordinary exit
// status is a false result.
func (g AffectedGit) Succeeds(t *testing.T, directory string, args ...string) bool {
	t.Helper()
	_, err := g.output(directory, args...)
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("git %v: %v", args, err)
	}
	return err == nil
}

func (g AffectedGit) output(directory string, args ...string) (string, error) {
	command := exec.Command(g.Git.Executable, append([]string{"-C", directory}, args...)...)
	command.Env = g.Git.Environment
	output, err := command.Output()
	return strings.TrimSuffix(string(output), "\n"), err
}

// InitRepository creates a repository with one empty commit under the base
// and returns its source and base commit.
func (g AffectedGit) InitRepository(t *testing.T, name string, initArgs ...string) gitrepocontract.Source {
	t.Helper()
	root := filepath.Join(g.Base, name)
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	g.Run(t, root, append([]string{"init", "--quiet", "--object-format=sha1"}, initArgs...)...)
	g.Run(t, root, "-c", "user.name=Delegate fixture", "-c", "user.email=fixture@example.invalid", "commit", "--quiet", "--allow-empty", "-m", "base")
	return gitrepocontract.Source{Root: root, CommonDir: filepath.Join(root, ".git"), GitDir: filepath.Join(root, ".git"), RelativeCwd: ".", BaseOID: g.Run(t, root, "rev-parse", "HEAD"), ObjectFormat: "sha1"}
}
