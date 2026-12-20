package gitfixture

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

func Repository(root, checkout, admin, head string) func(*exec.Cmd) error {
	return func(command *exec.Cmd) error {
		args := command.Args[3:]
		directory := command.Args[2]
		if handled, err := repositoryFixtureIdentity(command, args, directory, root, checkout, admin); handled {
			return err
		}
		if handled, err := repositoryFixtureObject(command, args, head); handled {
			return err
		}
		if slices.Equal(args, []string{"symbolic-ref", "-q", "HEAD"}) {
			return ExitError(1)
		}
		// The fixture repository holds no symbolic owned ref, so an exact
		// owned-ref query is native's clean not-symbolic exit.
		if IsOwnedSymbolicRefQuery(args) {
			return ExitError(1)
		}
		if slices.Equal(args, []string{"worktree", "list", "--porcelain", "-z"}) {
			return WriteOutput(command, "worktree "+root+"\x00HEAD "+head+"\x00worktree "+checkout+"\x00HEAD "+head+"\x00locked\x00")
		}
		if slices.Equal(args, []string{"worktree", "add", "--detach", "--lock", checkout, head}) {
			return CreateCheckout(checkout, admin)
		}
		return nil
	}
}

func repositoryFixtureIdentity(command *exec.Cmd, args []string, directory, root, checkout, admin string) (bool, error) {
	switch {
	case slices.Equal(args, []string{"rev-parse", "--show-toplevel"}):
		if directory == checkout {
			return true, WriteOutput(command, checkout+"\n")
		}
		return true, WriteOutput(command, root+"\n")
	case slices.Equal(args, []string{"rev-parse", "--git-dir"}):
		if directory == checkout {
			return true, WriteOutput(command, admin+"\n")
		}
		return true, WriteOutput(command, DirectoryAnswer(directory, root))
	case slices.Equal(args, []string{"rev-parse", "--git-common-dir"}):
		if directory == checkout {
			return true, WriteOutput(command, filepath.Join(root, ".git")+"\n")
		}
		return true, WriteOutput(command, DirectoryAnswer(directory, root))
	case slices.Equal(args, []string{"rev-parse", "--show-object-format=storage"}):
		return true, WriteOutput(command, "sha1\n")
	default:
		return false, nil
	}
}

func repositoryFixtureObject(command *exec.Cmd, args []string, head string) (bool, error) {
	if len(args) != 4 || !slices.Equal(args[:3], []string{"rev-parse", "--verify", "--end-of-options"}) {
		return false, nil
	}
	switch {
	case strings.HasSuffix(args[3], "^{commit}"):
		return true, WriteOutput(command, objectCommitOutput(args[3], head))
	case strings.HasSuffix(args[3], "^{tree}"):
		return true, WriteOutput(command, objectTreeOutput(args[3]))
	default:
		return false, nil
	}
}

func CreateCheckout(checkout, admin string) error {
	if err := os.MkdirAll(admin, 0o700); err != nil {
		return err
	}
	if err := os.Mkdir(checkout, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(checkout, ".git"), []byte("gitdir: "+admin+"\n"), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(admin, "gitdir"), []byte(filepath.Join(checkout, ".git")+"\n"), 0o600)
}

func objectCommitOutput(expression, head string) string {
	switch expression {
	case "HEAD^{commit}":
		return head + "\n"
	case BaseOID + "^{commit}":
		return BaseOID + "\n"
	case HeadOID + "^{commit}":
		return HeadOID + "\n"
	default:
		return "\n"
	}
}

func objectTreeOutput(expression string) string {
	if expression == TreeOID+"^{tree}" {
		return TreeOID + "\n"
	}
	return "\n"
}

// DirectoryAnswer mirrors native rev-parse: the source checkout reports
// its relative .git directory and the common directory reports itself.
func DirectoryAnswer(directory, root string) string {
	if directory == filepath.Join(root, ".git") {
		return ".\n"
	}
	return ".git\n"
}
