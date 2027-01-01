package worker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	artifactcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/artifact"
	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	gitrepocontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	locationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
	registrationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/registration"
	workspacegit "github.com/hishamkaram/delegation-layer/internal/workspace/git"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	wscheckout "github.com/hishamkaram/delegation-layer/internal/workspaces/checkout"
	"golang.org/x/sys/unix"
)

// RunAction runs Git in the worker entrypoint's captured scope.
func RunAction(scope execution.PreflightScope, store *taskdir.Store, operation *workspaceoperation.Operation, environment []string) (candidate workspace.OperationResult, resultErr error) {
	request := operation.Request()
	candidate = workspace.OperationResult{SchemaVersion: task.SchemaVersion, OperationID: request.OperationID, RequestSHA256: operation.Digest(), Status: "succeeded"}
	if environment == nil {
		return candidate, fmt.Errorf("%w: workspace worker launch environment was not captured", task.ErrEvidenceFault)
	}
	git := workspacegit.Git{Runner: workspaceCommandRunner{scope: scope, environment: slices.Clone(environment)}, Environment: slices.Clone(environment)}
	// Ordinary checkpoints and removals have no workspace resource to load.
	if request.Kind == workspace.OperationCheckpoint || request.Kind == workspace.OperationCheckpointRemove {
		return candidate, runCheckpointAction(scope.Context(), store, operation, git)
	}
	resource, err := workspaceresource.LoadResource(scope.Context(), store, request.WorkspaceID)
	if err != nil {
		return candidate, err
	}
	defer func() { resultErr = errors.Join(resultErr, resource.Close()) }()
	if err = wsbinding.ValidateActionRequest(scope.Context(), resource, request); err != nil {
		return candidate, err
	}
	switch request.Kind {
	case workspace.OperationProvision:
		resultErr = provisionManagedCheckout(scope.Context(), store, resource, git)
	case workspace.OperationCapture:
		candidate.Artifacts, resultErr = captureManagedCheckout(scope.Context(), store, resource, operation, git)
	case workspace.OperationVerify:
		candidate.CommandExit, candidate.Artifacts, resultErr = verifyManagedCheckout(scope, store, resource, request, environment)
		if resultErr == nil && candidate.CommandExit != nil && *candidate.CommandExit < 0 {
			candidate.Status, candidate.ReasonCode, candidate.CommandExit = "failed", "verification_command_signaled", nil
		}
	case workspace.OperationRemove:
		resultErr = removeManagedCheckout(scope.Context(), resource, git)
	case workspace.OperationForget:
		resultErr = forgetManagedWorkspace(scope.Context(), store, resource, git)
	default:
		resultErr = taskfault.ErrIdentityMismatch
	}
	return candidate, resultErr
}

func provisionManagedCheckout(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, git workspacegit.Git) error {
	request := resource.Request()
	source, err := resolveManagedSource(ctx, resource, git)
	if err != nil {
		return err
	}
	if config.PathsOverlap(request.Container, store.Root) {
		return fmt.Errorf("%w: managed container overlaps the state root", workspace.ErrIdentity)
	}
	// The shared container may hold the source checkout of a sibling workspace;
	// only this workspace's own anchor must stay disjoint from Git and state.
	protected := []string{source.Root, source.CommonDir, source.GitDir, store.Root}
	if err = wscheckout.ValidateOwnedPlacement(filepath.Join(request.Container, request.WorkspaceID), protected); err != nil {
		return fmt.Errorf("managed workspace overlaps the source or state root: %w", err)
	}
	anchor, err := prepareManagedAnchor(ctx, store.Root, resource)
	if err != nil {
		return err
	}
	if err = git.PinBase(ctx, source, wscheckout.ManagedBaseRef(request.RootID, request.WorkspaceID)); err != nil {
		return err
	}
	checkout, err := provisionOrInspectCheckout(ctx, git, source, filepath.Join(anchor, "checkout"))
	if err != nil {
		return err
	}
	if err = resource.RecordCheckout(ctx, checkout); err != nil {
		return err
	}
	return recordManagedRegistration(ctx, resource, checkout)
}

func resolveManagedSource(ctx context.Context, resource *workspaceresource.Resource, git workspacegit.Git) (gitrepocontract.Source, error) {
	request := resource.Request()
	source, err := resource.Source(ctx)
	if task.RecordAbsent(err) {
		if err = requireUnprovisionedWorkspace(ctx, resource, true); err != nil {
			return source, err
		}
		if err = config.SearchCwd(request.SourceCwd); err != nil {
			return source, err
		}
		source, err = git.ResolveSource(ctx, request.SourceCwd, request.BaseRef)
		if err == nil {
			source, err = pinCommonDirectory(source)
		}
		if err == nil {
			err = resource.RecordSource(ctx, source)
		}
	}
	if err != nil {
		return source, err
	}
	return source, wscheckout.VerifyRepositoryIdentity(source)
}

// The common directory, not the possibly transient source checkout, is the
// repository identity that later capture, ref and cleanup operations trust.
func pinCommonDirectory(source gitrepocontract.Source) (gitrepocontract.Source, error) {
	identity, err := wscheckout.DirectoryIdentity(source.CommonDir)
	if err != nil {
		return source, err
	}
	return source.WithCommonDirIdentity(identity), nil
}

func prepareManagedAnchor(ctx context.Context, root string, resource *workspaceresource.Resource) (string, error) {
	request := resource.Request()
	anchor := filepath.Join(request.Container, request.WorkspaceID)
	if err := os.MkdirAll(anchor, 0o700); err != nil {
		return "", err
	}
	if err := wscheckout.VerifyCanonicalDirectory(anchor); err != nil {
		return "", err
	}
	if err := ensureWorkspaceMarker(root, request.WorkspaceID, anchor); err != nil {
		return "", err
	}
	anchorRecord, err := resource.Anchor(ctx)
	if task.RecordAbsent(err) {
		identity, identityErr := wscheckout.DirectoryIdentity(anchor)
		if identityErr != nil {
			return "", identityErr
		}
		anchorRecord = registrationcontract.AnchorRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: request.WorkspaceID, Path: anchor, Identity: identity}
		err = resource.RecordAnchor(ctx, anchorRecord)
	}
	if err != nil {
		return "", err
	}
	if err = wscheckout.VerifyDirectoryIdentity(anchor, anchorRecord.Identity); err != nil {
		return "", err
	}
	return anchor, nil
}

func provisionOrInspectCheckout(ctx context.Context, git workspacegit.Git, source gitrepocontract.Source, checkoutPath string) (gitrepocontract.Checkout, error) {
	if _, statErr := os.Lstat(checkoutPath); statErr == nil {
		return git.InspectProvisioned(ctx, source, checkoutPath)
	} else if errors.Is(statErr, os.ErrNotExist) {
		return git.Provision(ctx, source, checkoutPath)
	} else {
		return gitrepocontract.Checkout{}, statErr
	}
}

func recordManagedRegistration(ctx context.Context, resource *workspaceresource.Resource, checkout gitrepocontract.Checkout) error {
	request, source := resource.Request(), checkout.Source
	anchor, err := resource.Anchor(ctx)
	if err != nil {
		return err
	}
	if err = wscheckout.VerifyDirectoryIdentity(anchor.Path, anchor.Identity); err != nil {
		return err
	}
	checkoutIdentity, err := wscheckout.DirectoryIdentity(checkout.CheckoutPath)
	if err != nil {
		return err
	}
	return resource.RecordRegistration(ctx, registrationcontract.Registration{
		SchemaVersion: task.SchemaVersion, WorkspaceID: request.WorkspaceID,
		SourceRoot: source.Root, CommonDir: source.CommonDir, GitDir: source.GitDir,
		AdminDir: checkout.AdminDir, AdminBacklink: checkout.AdminBacklink,
		CheckoutPath: checkout.CheckoutPath, CanonicalCwd: checkout.Workdir,
		RelativeCwd: source.RelativeCwd, BaseOID: source.BaseOID, ObjectFormat: source.ObjectFormat,
		BaseRef: wscheckout.ManagedBaseRef(request.RootID, request.WorkspaceID), SourceChangesExcluded: source.Dirty,
		ContainerIdentity: anchor.Identity, CheckoutIdentity: checkoutIdentity,
	})
}

func captureManagedCheckout(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, operation *workspaceoperation.Operation, git workspacegit.Git) ([]artifactcontract.Artifact, error) {
	checkout, err := wscheckout.RegisteredCheckout(ctx, resource)
	if err != nil {
		return nil, err
	}
	request := operation.Request()
	scratch := workspaceoperation.ScratchPath(store.Root, request.OperationID)
	if err = os.MkdirAll(scratch, 0o700); err != nil {
		return nil, err
	}
	candidate, err := resource.CaptureCandidate(ctx, request.OperationID)
	if task.RecordAbsent(err) {
		candidate, err = git.BuildCapture(ctx, checkout, scratch)
		if err == nil {
			err = observeCaptureTurn(ctx, resource, git, checkout, request, &candidate)
		}
		if err == nil {
			candidate.SchemaVersion, candidate.WorkspaceID, candidate.OperationID = task.SchemaVersion, request.WorkspaceID, request.OperationID
			candidate.Subject = request.Subject
			candidate.SnapshotRef = managedCaptureRef(request.RootID, request.WorkspaceID, request.OperationID)
			err = resource.RecordCaptureCandidate(ctx, candidate)
		}
	}
	if err != nil {
		return nil, err
	}
	if candidate.Subject != request.Subject {
		return nil, taskfault.ErrIdentityMismatch
	}
	if err = git.PinCapture(ctx, checkout, candidate.SnapshotRef, candidate); err != nil {
		return nil, err
	}
	exported, err := git.ExportCapture(ctx, checkout, candidate, scratch)
	if err != nil {
		return nil, err
	}
	artifacts := []artifactcontract.Artifact{captureArtifact(capturecontract.CapturePatchName, exported.Patch), captureArtifact(capturecontract.CaptureNameStatusName, exported.NameStatus)}
	if exported.Turn != nil {
		artifacts = append(artifacts, captureArtifact(capturecontract.TurnPatchName, exported.Turn.Patch), captureArtifact(capturecontract.TurnNameStatusName, exported.Turn.NameStatus))
	}
	return artifacts, nil
}

func captureArtifact(name string, artifact capturecontract.CaptureArtifact) artifactcontract.Artifact {
	if artifact.OmittedReason != "" {
		return artifactcontract.Artifact{Name: name, Omitted: artifact.OmittedReason}
	}
	return artifactcontract.Artifact{Name: filepath.Base(artifact.Path), Length: artifact.Length, SHA256: artifact.SHA256}
}

func removeManagedCheckout(ctx context.Context, resource *workspaceresource.Resource, git workspacegit.Git) (resultErr error) {
	if _, err := resource.Release(ctx); err != nil {
		return err
	}
	source, err := resource.Source(ctx)
	if task.RecordAbsent(err) {
		return requireUnprovisionedWorkspace(ctx, resource, true)
	}
	if err != nil {
		return err
	}
	if err = wscheckout.VerifyRepositoryIdentity(source); err != nil {
		return err
	}
	anchor, err := resource.Anchor(ctx)
	if task.RecordAbsent(err) {
		return requireUnprovisionedWorkspace(ctx, resource, false)
	}
	if err != nil {
		return err
	}
	parent, err := pinManagedDirectory(anchor.Path, anchor.Identity)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, parent.Close()) }()
	if err = wscheckout.VerifyMarker(resource, anchor.Path); err != nil {
		return err
	}
	checkout, err := recoverWorkspaceCleanupTarget(ctx, resource, git, source, anchor)
	if err != nil {
		return err
	}
	if _, statErr := os.Lstat(checkout.CheckoutPath); errors.Is(statErr, os.ErrNotExist) {
		return git.VerifyRemoved(ctx, checkout)
	} else if statErr != nil {
		return statErr
	}
	identity, err := workspaceCleanupIdentity(ctx, resource, checkout.CheckoutPath)
	if err != nil {
		return err
	}
	checkoutDirectory, err := pinManagedDirectory(checkout.CheckoutPath, identity)
	if task.RecordAbsent(err) {
		return git.VerifyRemoved(ctx, checkout)
	}
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, checkoutDirectory.Close()) }()
	return git.Remove(ctx, checkout)
}

func workspaceCleanupIdentity(ctx context.Context, resource *workspaceresource.Resource, path string) (locationcontract.DirectoryIdentity, error) {
	registration, err := resource.Registration(ctx)
	if task.RecordAbsent(err) {
		// Interrupted initial provisioning has no published checkout inode.
		// Pin the current native-inspected checkout for this removal; the
		// durable Anchor and Checkout still supply its ownership coordinates.
		return wscheckout.DirectoryIdentity(path)
	}
	if err != nil {
		return locationcontract.DirectoryIdentity{}, err
	}
	return registration.CheckoutIdentity, nil
}

func requireUnprovisionedWorkspace(ctx context.Context, resource *workspaceresource.Resource, sourceAbsent bool) error {
	if _, err := resource.Checkout(ctx); !task.RecordAbsent(err) {
		return errors.Join(workspace.ErrIdentity, err)
	}
	if _, err := resource.Registration(ctx); !task.RecordAbsent(err) {
		return errors.Join(workspace.ErrIdentity, err)
	}
	if sourceAbsent {
		if _, err := resource.Anchor(ctx); !task.RecordAbsent(err) {
			return errors.Join(workspace.ErrIdentity, err)
		}
	}
	// Source and Anchor are durable before any Git mutation. An unrecorded
	// directory is deliberately left untouched; it is not adopted for removal.
	return nil
}

func recoverWorkspaceCleanupTarget(ctx context.Context, resource *workspaceresource.Resource, git workspacegit.Git, source gitrepocontract.Source, anchor registrationcontract.AnchorRecord) (gitrepocontract.Checkout, error) {
	checkout, err := resource.Checkout(ctx)
	path := filepath.Join(anchor.Path, "checkout")
	if task.RecordAbsent(err) {
		if _, statErr := os.Lstat(path); errors.Is(statErr, os.ErrNotExist) {
			return gitrepocontract.Checkout{Source: source, CheckoutPath: path}, nil
		} else if statErr != nil {
			return checkout, statErr
		}
		checkout, err = git.InspectInterruptedProvision(ctx, source, path)
		if err == nil {
			err = resource.RecordCheckout(ctx, checkout)
		}
	}
	if err != nil {
		return checkout, err
	}
	if checkout.CheckoutPath != path || checkout.Source != source {
		return checkout, workspace.ErrIdentity
	}
	return checkout, nil
}

func managedCaptureRef(rootID, workspaceID, operationID string) string {
	return "refs/delegate/" + rootID + "/workspaces/" + workspaceID + "/captures/" + operationID
}

func pinManagedDirectory(path string, expected locationcontract.DirectoryIdentity) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	var stat unix.Stat_t
	if err = unix.Fstat(fd, &stat); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	if (locationcontract.DirectoryIdentity{Device: uint64(stat.Dev), Inode: uint64(stat.Ino)}) != expected {
		return nil, errors.Join(workspace.ErrIdentity, file.Close())
	}
	return file, nil
}

func ensureWorkspaceMarker(root, id, anchor string) error {
	target := filepath.Join(root, "workspaces", id)
	marker := filepath.Join(anchor, ".delegate-workspace")
	if err := os.Symlink(target, marker); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	winner, err := os.Readlink(marker)
	if err != nil {
		return err
	}
	if winner != target {
		return workspace.ErrIdentity
	}
	return diskbarrier.SyncDirectoryEntry(anchor)
}
