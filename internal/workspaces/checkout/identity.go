// Package checkout validates checkout provenance, filesystem identity and placement.
package checkout

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/config"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	locationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"golang.org/x/sys/unix"
)

func RegisteredCheckout(ctx context.Context, resource *workspaceresource.Resource) (gitrepocontract.Checkout, error) {
	registration, err := resource.Registration(ctx)
	if err != nil {
		return gitrepocontract.Checkout{}, err
	}
	source, err := resource.Source(ctx)
	if err != nil {
		return gitrepocontract.Checkout{}, err
	}
	if source.Root != registration.SourceRoot || source.CommonDir != registration.CommonDir || source.GitDir != registration.GitDir || source.BaseOID != registration.BaseOID || source.ObjectFormat != registration.ObjectFormat || source.RelativeCwd != registration.RelativeCwd {
		return gitrepocontract.Checkout{}, taskfault.ErrIdentityMismatch
	}
	if err = VerifyRepositoryIdentity(source); err != nil {
		return gitrepocontract.Checkout{}, err
	}
	anchor := filepath.Join(resource.Request().Container, resource.Request().WorkspaceID)
	if registration.CheckoutPath != filepath.Join(anchor, "checkout") {
		return gitrepocontract.Checkout{}, workspace.ErrIdentity
	}
	if err = VerifyDirectoryIdentity(anchor, registration.ContainerIdentity); err != nil {
		return gitrepocontract.Checkout{}, err
	}
	if err = VerifyMarker(resource, anchor); err != nil {
		return gitrepocontract.Checkout{}, err
	}
	if err = VerifyDirectoryIdentity(registration.CheckoutPath, registration.CheckoutIdentity); err != nil {
		return gitrepocontract.Checkout{}, err
	}
	return gitrepocontract.Checkout{Source: source, CheckoutPath: registration.CheckoutPath, Workdir: registration.CanonicalCwd, AdminDir: registration.AdminDir, AdminBacklink: registration.AdminBacklink}, nil
}

// Execution requires the exact mapped directory. Capture and removal instead
// inspect the checkout root so deleting a mapped subdirectory remains capturable.
func RegisteredExecutionCheckout(ctx context.Context, resource *workspaceresource.Resource) (gitrepocontract.Checkout, error) {
	checkout, err := RegisteredCheckout(ctx, resource)
	if err != nil {
		return checkout, err
	}
	if err = VerifyCanonicalDirectory(checkout.Workdir); err != nil {
		return checkout, errors.Join(workspace.ErrIdentity, err)
	}
	relative, err := filepath.Rel(checkout.CheckoutPath, checkout.Workdir)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return checkout, errors.Join(workspace.ErrIdentity, err)
	}
	return checkout, nil
}

// VerifyRepositoryIdentity compares the recorded common-directory identity.
// A source recorded before that pin retains the Git-level common-directory,
// object-format and checkout-topology checks, which still refuse a changed
// repository; the source checkout itself is not required after provisioning.
func VerifyRepositoryIdentity(source gitrepocontract.Source) error {
	identity, recorded := source.CommonDirIdentity()
	if !recorded {
		return nil
	}
	if err := VerifyDirectoryIdentity(source.CommonDir, identity); err != nil {
		return errors.Join(workspace.ErrIdentity, err)
	}
	return nil
}

func VerifyCanonicalDirectory(path string) error {
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if canonical != path {
		return workspace.ErrIdentity
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return workspace.ErrIdentity
	}
	return nil
}

func DirectoryIdentity(path string) (locationcontract.DirectoryIdentity, error) {
	if err := VerifyCanonicalDirectory(path); err != nil {
		return locationcontract.DirectoryIdentity{}, err
	}
	file, err := os.Open(path)
	if err != nil {
		return locationcontract.DirectoryIdentity{}, err
	}
	var stat unix.Stat_t
	statErr := unix.Fstat(int(file.Fd()), &stat)
	if err = errors.Join(statErr, file.Close()); err != nil {
		return locationcontract.DirectoryIdentity{}, err
	}
	return locationcontract.DirectoryIdentity{Device: uint64(stat.Dev), Inode: uint64(stat.Ino)}, nil
}

func VerifyDirectoryIdentity(path string, expected locationcontract.DirectoryIdentity) error {
	current, err := DirectoryIdentity(path)
	if err != nil {
		return err
	}
	if current != expected {
		return workspace.ErrIdentity
	}
	return nil
}

func VerifyMarker(resource *workspaceresource.Resource, anchor string) error {
	target, err := os.Readlink(filepath.Join(anchor, ".delegate-workspace"))
	if err != nil {
		return err
	}
	request := resource.Request()
	if target != filepath.Join(resource.StateRoot(), "workspaces", request.WorkspaceID) {
		return workspace.ErrIdentity
	}
	return nil
}

func RejectUnmanagedPath(cwd string) error {
	for path := cwd; path != filepath.Dir(path); path = filepath.Dir(path) {
		marker := filepath.Join(path, ".delegate-workspace")
		info, err := os.Lstat(marker)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil && path == cwd {
			return config.CwdDenied(err)
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("managed workspace requires --workspace ID with its owning state root")
		}
	}
	return nil
}

func ManagedBaseRef(rootID, workspaceID string) string {
	return "refs/delegate/" + rootID + "/workspaces/" + workspaceID + "/base"
}
