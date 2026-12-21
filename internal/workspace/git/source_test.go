package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitfixture"
)

func TestResolveSourceUsesCommittedBaseAndRecordsDirtyObservation(t *testing.T) {
	root := gitfixture.Directory(t)
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	cwd := filepath.Join(root, "nested")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	runner := &recordingGitRunner{handler: func(command *exec.Cmd) error {
		args := command.Args[3:]
		switch {
		case slices.Equal(args, []string{"rev-parse", "--show-toplevel"}):
			return gitfixture.WriteOutput(command, root+"\n")
		case slices.Equal(args, []string{"rev-parse", "--git-dir"}), slices.Equal(args, []string{"rev-parse", "--git-common-dir"}):
			return gitfixture.WriteOutput(command, "../.git\n")
		case slices.Equal(args, []string{"rev-parse", "--show-object-format=storage"}):
			return gitfixture.WriteOutput(command, "sha1\n")
		case slices.Equal(args, []string{"rev-parse", "--verify", "--end-of-options", "main^{commit}"}):
			return gitfixture.WriteOutput(command, gitfixture.BaseOID+"\n")
		case slices.Equal(args, []string{"status", "--porcelain=v1", "-z", "--untracked-files=all"}):
			return gitfixture.WriteOutput(command, " M nested/file\x00")
		default:
			return errors.New("unexpected Git command: " + strings.Join(args, " "))
		}
	}}
	git := Git{Runner: runner}
	source, err := git.ResolveSource(context.Background(), cwd, "main")
	if err != nil {
		t.Fatal(err)
	}
	want := gitrepo.Source{
		Root:         root,
		CommonDir:    filepath.Join(root, ".git"),
		GitDir:       filepath.Join(root, ".git"),
		RelativeCwd:  "nested",
		BaseOID:      gitfixture.BaseOID,
		ObjectFormat: "sha1",
		Dirty:        true,
	}
	if source != want {
		t.Fatalf("source = %+v, want %+v", source, want)
	}
	if !gitfixture.ContainsArgs(runner.calls, []string{"rev-parse", "--verify", "--end-of-options", "main^{commit}"}) {
		t.Fatal("base revision was not resolved after --end-of-options")
	}
}

func TestSourceIsDirtyDisablesOptionalIndexLocks(t *testing.T) {
	directory := gitfixture.Directory(t)
	runner := &recordingGitRunner{handler: func(command *exec.Cmd) error {
		args := command.Args[3:]
		if !slices.Equal(args, []string{"status", "--porcelain=v1", "-z", "--untracked-files=all"}) {
			return fmt.Errorf("unexpected Git command: %v", args)
		}
		return gitfixture.WriteOutput(command, " M tracked.txt\x00")
	}}

	dirty, err := (Git{Runner: runner}).sourceIsDirty(context.Background(), directory)
	if err != nil {
		t.Fatal(err)
	}
	if !dirty {
		t.Fatal("source dirtiness was not observed")
	}
	if len(runner.calls) != 1 || !slices.Contains(runner.calls[0].Env, "GIT_OPTIONAL_LOCKS=0") {
		t.Fatalf("status environment does not disable optional locks: %d launches", len(runner.calls))
	}
}
