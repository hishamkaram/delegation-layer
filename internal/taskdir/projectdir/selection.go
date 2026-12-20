package projectdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskdirectory "github.com/hishamkaram/delegation-layer/internal/task/directory"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"golang.org/x/sys/unix"
)

// Selection owns its open handles. Bindings retain approval authority;
// observations only check consistency of handles acquired by this operation.
type Selection struct {
	workspace        *os.Root
	workspaceFile    *os.File
	project          *os.Root
	projectFile      *os.File
	ancestor         taskdirectory.DirectoryIdentity
	leaf             taskdirectory.DirectoryIdentity
	constraint       taskconnector.WorkspaceConstraint
	observedAncestor taskdirectory.DirectoryIdentity
	observedLeaf     taskdirectory.DirectoryIdentity
}

func (w *Selection) Close() error {
	var failures []error
	if w.projectFile != nil {
		failures = append(failures, w.projectFile.Close())
	}
	if w.project != nil {
		failures = append(failures, w.project.Close())
	}
	if w.workspaceFile != nil {
		failures = append(failures, w.workspaceFile.Close())
	}
	if w.workspace != nil {
		failures = append(failures, w.workspace.Close())
	}
	return errors.Join(failures...)
}

func directoryIdentity(file *os.File, path string) (taskdirectory.DirectoryIdentity, error) {
	held, err := heldDirectoryIdentity(file, path)
	if err != nil {
		return taskdirectory.DirectoryIdentity{}, err
	}
	var visible unix.Stat_t
	if err := unix.Stat(path, &visible); err != nil {
		return taskdirectory.DirectoryIdentity{}, err
	}
	if held.Device != uint64(visible.Dev) || held.Inode != uint64(visible.Ino) {
		return taskdirectory.DirectoryIdentity{}, taskfault.ErrIdentityMismatch
	}
	return held, nil
}

func heldDirectoryIdentity(file *os.File, path string) (taskdirectory.DirectoryIdentity, error) {
	var held unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &held); err != nil {
		return taskdirectory.DirectoryIdentity{}, err
	}
	if held.Mode&unix.S_IFMT != unix.S_IFDIR || held.Ino == 0 {
		return taskdirectory.DirectoryIdentity{}, taskfault.ErrIdentityMismatch
	}
	return taskdirectory.DirectoryIdentity{Path: path, Device: uint64(held.Dev), Inode: uint64(held.Ino)}, nil
}

func OpenWorkspace(ctx context.Context, constraint *taskconnector.WorkspaceConstraint) (_ *Selection, resultErr error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if constraint == nil {
		return nil, taskfault.ErrIdentityMismatch
	}
	if err := constraint.Validate(); err != nil {
		return nil, err
	}
	ancestor, err := projecttoken.Parse(constraint.Token)
	if err != nil {
		return nil, err
	}
	selection := &Selection{ancestor: ancestor, constraint: *constraint}
	keep := false
	defer func() {
		if !keep {
			resultErr = errors.Join(resultErr, selection.Close())
		}
	}()
	if err = selection.open(ctx); err != nil {
		return nil, err
	}
	keep = true
	return selection, nil
}

func (w *Selection) open(ctx context.Context) error {
	var err error
	if w.ancestor.IsPath() {
		if err = requireCanonicalPath(w.ancestor.Path); err != nil {
			return err
		}
	}
	w.workspace, err = os.OpenRoot(w.ancestor.Path)
	if err != nil {
		return err
	}
	w.workspaceFile, err = w.workspace.Open(".")
	if err != nil {
		return err
	}
	actual, err := directoryIdentity(w.workspaceFile, w.ancestor.Path)
	if err != nil {
		return err
	}
	if !w.ancestor.MatchesObservation(actual) {
		return taskfault.ErrIdentityMismatch
	}
	w.observedAncestor = actual
	w.project, err = w.workspace.OpenRoot(filepath.FromSlash(w.constraint.RelativeProject))
	if err != nil {
		return err
	}
	w.projectFile, err = w.project.Open(".")
	if err != nil {
		return err
	}
	canonical, err := filepath.EvalSymlinks(filepath.Join(w.ancestor.Path, filepath.FromSlash(w.constraint.RelativeProject)))
	if err != nil {
		return err
	}
	inside, err := filepath.Rel(w.ancestor.Path, canonical)
	if err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
		return taskfault.ErrIdentityMismatch
	}
	w.observedLeaf, err = directoryIdentity(w.projectFile, canonical)
	if err != nil {
		return err
	}
	w.leaf = w.observedLeaf
	if w.ancestor.IsPath() {
		w.leaf = taskdirectory.DirectoryIdentity{Kind: w.ancestor.Kind, Path: canonical}
	}
	return w.validateCurrentSelection(ctx)
}

func (w *Selection) Validate(ctx context.Context) error {
	if ctx == nil {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if w.ancestor.IsPath() {
		ancestor, err := heldDirectoryIdentity(w.workspaceFile, w.ancestor.Path)
		if err != nil {
			return err
		}
		leaf, err := heldDirectoryIdentity(w.projectFile, w.leaf.Path)
		if err != nil {
			return err
		}
		if ancestor != w.observedAncestor || leaf != w.observedLeaf {
			return taskfault.ErrIdentityMismatch
		}
		return ctx.Err()
	}
	return w.validateCurrentSelection(ctx)
}

func (w *Selection) validateCurrentSelection(ctx context.Context) (resultErr error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if w.ancestor.IsPath() {
		if err := requireCanonicalPath(w.ancestor.Path); err != nil {
			return err
		}
	}
	ancestor, err := directoryIdentity(w.workspaceFile, w.ancestor.Path)
	if err != nil {
		return err
	}
	if ancestor != w.observedAncestor {
		return taskfault.ErrIdentityMismatch
	}
	selected, err := w.workspace.Open(filepath.FromSlash(w.constraint.RelativeProject))
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, selected.Close()) }()
	actual, err := directoryIdentity(selected, w.leaf.Path)
	if err != nil {
		return err
	}
	held, err := directoryIdentity(w.projectFile, w.leaf.Path)
	if err != nil {
		return err
	}
	if actual != w.observedLeaf || held != w.observedLeaf {
		return taskfault.ErrIdentityMismatch
	}
	return ctx.Err()
}

func requireCanonicalPath(path string) error {
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if canonical != path {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

// OpenPath resolves a saved path approval against the current
// filesystem. It reads no Store state and grants no task or root authority.
func OpenPath(ctx context.Context, binding taskconnector.ConnectorContext) (*Selection, error) {
	if !binding.Project.IsPath() || binding.Project.Validate() != nil {
		return nil, taskfault.ErrIdentityMismatch
	}
	if err := taskdigest.ValidateSHA256(binding.RootToken); err != nil {
		return nil, err
	}
	constraint := binding.WorkspaceConstraint
	if constraint == nil {
		token, err := projecttoken.Encode(binding.Project)
		if err != nil {
			return nil, err
		}
		constraint = &taskconnector.WorkspaceConstraint{Token: token, RelativeProject: "."}
	}
	selection, err := OpenWorkspace(ctx, constraint)
	if err != nil {
		return nil, err
	}
	if selection.leaf != binding.Project {
		return nil, prooferr.Classify(taskfault.ErrIdentityMismatch, selection.Close())
	}
	return selection, nil
}

// File borrows the project directory until Close. The caller may not retain or close it.
func (w *Selection) File() *os.File                            { return w.projectFile }
func (w *Selection) Approved() taskdirectory.DirectoryIdentity { return w.leaf }
func (w *Selection) Observed() taskdirectory.DirectoryIdentity { return w.observedLeaf }
func (w *Selection) Constrained() bool                         { return w.workspace != nil }

// OpenPhysical pins an unconstrained directory. The Store rechecks the
// physical binding after validating its own root on every lease validation.
func OpenPhysical(project taskdirectory.DirectoryIdentity) (*Selection, error) {
	directory, err := os.OpenRoot(project.Path)
	if err != nil {
		return nil, err
	}
	file, err := directory.Open(".")
	if err != nil {
		return nil, errors.Join(err, directory.Close())
	}
	return &Selection{project: directory, projectFile: file, leaf: project}, nil
}

func (w *Selection) ValidatePhysical(ctx context.Context, project taskdirectory.DirectoryIdentity) error {
	canonical, err := filepath.EvalSymlinks(project.Path)
	if err != nil {
		return err
	}
	if canonical != project.Path {
		return taskfault.ErrIdentityMismatch
	}
	var held, visible unix.Stat_t
	if err = unix.Fstat(int(w.projectFile.Fd()), &held); err != nil {
		return err
	}
	if err = unix.Stat(canonical, &visible); err != nil {
		return err
	}
	if uint64(held.Dev) != project.Device || uint64(held.Ino) != project.Inode || held.Dev != visible.Dev || held.Ino != visible.Ino {
		return taskfault.ErrIdentityMismatch
	}
	return ctx.Err()
}
