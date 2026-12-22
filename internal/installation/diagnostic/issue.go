// Package diagnostic carries public installation details across private error
// boundaries. Only catalog entries can be rendered. Causes remain matchable.
package diagnostic

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"syscall"

	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

type Code string

const (
	RoleMissing       Code = "release_role_missing"
	RoleKind          Code = "release_role_not_regular"
	RoleOwner         Code = "release_role_owner_mismatch"
	RoleMode          Code = "release_role_unsafe_permissions"
	RoleExec          Code = "release_role_not_executable"
	RoleRead          Code = "release_role_unreadable"
	RoleLink          Code = "release_role_link_conflict"
	RoleChanged       Code = "release_role_changed"
	RolePublish       Code = "release_role_publish_failed"
	Partial           Code = "release_layout_partial"
	ReleaseDir        Code = "release_directory_missing"
	DirectoryKind     Code = "release_directory_invalid"
	Destination       Code = "installation_destination_invalid"
	Link              Code = "installation_link_conflict"
	Prepare           Code = "installation_directory_unavailable"
	UnsafeDir         Code = "installation_directory_unsafe"
	ArchiveName       Code = "release_archive_invalid"
	ArchiveDigest     Code = "release_archive_digest_invalid"
	Descriptor        Code = "homebrew_descriptor_invalid"
	DescriptorRead    Code = "homebrew_descriptor_unreadable"
	ArchiveMissing    Code = "release_archive_missing"
	ArchiveRead       Code = "release_archive_unreadable"
	ArchiveChanged    Code = "release_archive_changed"
	ArchiveChecksum   Code = "release_archive_checksum_mismatch"
	ArchiveGzip       Code = "release_archive_gzip_invalid"
	ArchiveSize       Code = "release_archive_too_large"
	ArchiveTar        Code = "release_archive_tar_invalid"
	ArchiveEntry      Code = "release_archive_entry_invalid"
	ArchiveIncomplete Code = "release_archive_incomplete"
	ArchiveTrailer    Code = "release_archive_trailer_invalid"
	ArchiveTarget     Code = "release_directory_unavailable"
	ArchiveExtract    Code = "release_extraction_failed"
	ArchiveCleanup    Code = "release_cleanup_failed"
	ArchiveSync       Code = "release_storage_failed"
	Space             Code = "installation_space_exhausted"
	Access            Code = "installation_access_denied"
	CurrentVersion    Code = "release_current_version_unknown"
	Platform          Code = "release_platform_unsupported"
	Metadata          Code = "release_metadata_invalid"
	Manifest          Code = "release_manifest_invalid"
	ManifestMissing   Code = "release_manifest_missing_entry"
	ManifestRead      Code = "release_manifest_unreadable"
	Staging           Code = "release_staging_failed"
	Request           Code = "release_request_failed"
	Redirect          Code = "release_redirect_rejected"
	Response          Code = "release_http_error"
	Transfer          Code = "release_transfer_incomplete"
	Canceled          Code = "upgrade_canceled"
	Timeout           Code = "upgrade_deadline_exceeded"
	StateRead         Code = "installation_state_unreadable"
	StateInvalid      Code = "installation_state_invalid"
	StateUnsafe       Code = "installation_state_unsafe"
	StateSave         Code = "installation_save_unconfirmed"
	Lock              Code = "installation_lock_unavailable"
	LockClose         Code = "installation_lock_close_failed"
	Root              Code = "installation_root_unresolved"
	Selection         Code = "installation_selection_failed"
	Preference        Code = "upgrade_preference_unavailable"
	Handoff           Code = "npm_handoff_invalid"
	PlanInvalid       Code = "upgrade_plan_invalid"
	PlanRoots         Code = "upgrade_participants_mismatch"
	PlanTarget        Code = "upgrade_target_mismatch"
	Continue          Code = "upgrade_not_pending"
	NoOffer           Code = "upgrade_offer_absent"
	WrongOffer        Code = "upgrade_offer_mismatch"
	Started           Code = "upgrade_discard_unavailable"
	Downgrade         Code = "upgrade_downgrade_refused"
	Policy            Code = "upgrade_policy_mismatch"
	Manual            Code = "upgrade_continue_requires_manual"
	Binding           Code = "installation_binding_conflict"
	Package           Code = "upgrade_package_mismatch"
	Roots             Code = "upgrade_roots_changed"
	Prompt            Code = "upgrade_prompt_failed"
	Inventory         Code = "upgrade_task_inventory_unavailable"
	Cancel            Code = "upgrade_task_cancel_unconfirmed"
	Origin            Code = "upgrade_origin_unconfirmed"
	LoginCheck        Code = "login_recovery_check_failed"
	LoginArm          Code = "login_recovery_registration_unconfirmed"
	LoginTarget       Code = "login_recovery_target_mismatch"
	SchedulerInspect  Code = "scheduler_inspection_failed"
	GatewayInspect    Code = "gateway_inspection_failed"
	SchedulerPause    Code = "scheduler_pause_unconfirmed"
	RetentionHandoff  Code = hostretention.PolicyWriteUnconfirmed
	GatewayPause      Code = "gateway_pause_unconfirmed"
	SchedulerResume   Code = "scheduler_resume_unconfirmed"
	GatewayResume     Code = "gateway_resume_unconfirmed"
	Switch            Code = "release_activation_unconfirmed"
	Previous          Code = "upgrade_selection_changed"
	Abandon           Code = "supervisor_abandon_unconfirmed"
	Drain             Code = "supervisor_drain_unconfirmed"
	ReceiptRead       Code = "integration_receipt_unreadable"
	SkillBundle       Code = "integration_bundle_unavailable"
	SkillTarget       Code = "integration_target_unverified"
	SkillChanged      Code = "integration_content_changed"
	SkillMode         Code = "integration_permissions_changed"
	SkillLayout       Code = "integration_layout_changed"
	SkillRouting      Code = "integration_routing_protected"
	SkillCallback     Code = "integration_callback_unverified"
	SkillInterrupted  Code = "integration_refresh_interrupted"
	SkillHome         Code = "integration_home_unavailable"
	Pending           Code = "installation_upgrade_pending"
	Register          Code = "installation_registration_failed"
	Launch            Code = "installation_launch_failed"
	PackageLaunch     Code = "package_launch_failed"
	PackageExit       Code = "package_update_unconfirmed"
	Submission        Code = "package_submission_unconfirmed"
	NPM               Code = "npm_metadata_invalid"
	Formula           Code = "homebrew_selection_invalid"
)

// Messages never interpolate paths, child output, environment or server replies.
var messages = map[Code]string{
	RoleMissing:       "The executable is missing. Check that the release contains all four executables.",
	RoleKind:          "A regular executable file is required. Check for links or directories in the release.",
	RoleOwner:         "The executable belongs to a different user. Check the installation owner.",
	RoleMode:          "The executable allows group or other users to write. Check file permissions.",
	RoleExec:          "The file has no execute bit. Check the executable permissions in the release.",
	RoleRead:          "Cannot inspect the executable. Check file access.",
	RoleLink:          "The command link does not resolve to the selected executable. Inspect the installation links.",
	RoleChanged:       "The executable identity no longer matches. Keep the installation records and check the original files.",
	RolePublish:       "Could not publish the command link. Check access to the command directory.",
	Partial:           "Only part of the previous installation is present. Check the four executables in the install directory.",
	ReleaseDir:        "The selected release directory is missing. Check the active link and its destination.",
	DirectoryKind:     "Cannot verify the selected release directory. Check its type and permissions.",
	Destination:       "The installation destination does not match its channel. Check the original installer and directory.",
	Link:              "The active link does not match the release directory. Check the existing installation links.",
	Prepare:           "Cannot prepare the installation directory. Check access, permissions and support for symbolic links.",
	UnsafeDir:         "The installation directory must be a directory without group or public write access. Check its permissions.",
	ArchiveName:       "The archive path or filename does not identify a native Delegate release. Check the version, platform and absolute path.",
	ArchiveDigest:     "Expected a 64-digit hexadecimal SHA-256. Check the supplied archive checksum.",
	Descriptor:        "Cannot verify the Homebrew release descriptor. Check the formula version and its packaged archive.",
	DescriptorRead:    "Cannot read the Homebrew release descriptor. Check the selected formula and its permissions.",
	ArchiveMissing:    "The release archive is missing. Check that the package contains the archive for this platform.",
	ArchiveRead:       "Cannot read a stable, nonempty release archive. Check file type, size and access.",
	ArchiveChanged:    "The package file changed while being read. Check for another installer before proceeding.",
	ArchiveChecksum:   "Release archive checksum does not match. Verify the source, version and platform of the archive and checksum.",
	ArchiveGzip:       "Cannot read the gzip stream. Check that the package contains a complete .tar.gz archive.",
	ArchiveSize:       "The distribution exceeds the archive size limit. Check the release asset.",
	ArchiveTar:        "Cannot read the tar archive. Check the distribution format and integrity.",
	ArchiveEntry:      "The archive contains an unexpected, duplicate or invalid executable. Check the distribution contents.",
	ArchiveIncomplete: "Required executables are missing from the archive. Check for delegate, delegate-run, pueue and pueued.",
	ArchiveTrailer:    "The archive has invalid trailing data. Check the distribution integrity.",
	ArchiveTarget:     "Cannot create a private release directory. Check ownership and directory permissions.",
	ArchiveExtract:    "Cannot unpack the verified archive. Check the release directory and archive contents.",
	ArchiveCleanup:    "Could not confirm cleanup of the staged release. Preserve the installation records.",
	ArchiveSync:       "Cannot confirm the extracted files were saved. Check storage and directory access.",
	Space:             "Not enough disk space for the release. Check available space.",
	Access:            "Access denied. Check permissions on the archive and installation directory.",
	CurrentVersion:    "Cannot compare the installed version. Check delegate version and the original installer.",
	Platform:          "No supported archive name for this platform. Check the release assets.",
	Metadata:          "Cannot verify the latest stable release tag. Check the published GitHub release.",
	Manifest:          "The published checksum list is invalid or ambiguous. Check the release manifest.",
	ManifestMissing:   "No checksum was published for this platform. Check the release assets.",
	ManifestRead:      "Cannot read the release checksum list. Check GitHub release access.",
	Staging:           "Cannot stage the download. Check temporary directory access and free space.",
	Request:           "Cannot retrieve the release from GitHub. Check network access.",
	Redirect:          "The release download redirected to an unexpected location. Check the package source.",
	Response:          "GitHub did not return the requested asset. Check release availability and access.",
	Transfer:          "Could not finish transferring the archive. Check the download connection and temporary storage.",
	Canceled:          "The upgrade request was canceled. Check delegate upgrade --status.",
	Timeout:           "The upgrade deadline elapsed. Check delegate upgrade --status before proceeding.",
	StateRead:         "Cannot read the installation record. Keep the record and check access.",
	StateInvalid:      "The installation record did not pass validation. Keep it and check the Delegate version that wrote it.",
	StateUnsafe:       "The installation record or directory failed its privacy check. Check ownership, type, links and permissions.",
	StateSave:         "Could not confirm saving installation state. Preserve records and inspect delegate upgrade --status.",
	Lock:              "Cannot acquire the installation lock. Check access and whether another update is active.",
	LockClose:         "Closing the installation lock failed. Keep the records and inspect delegate upgrade --status.",
	Root:              "Cannot resolve the task root. Check the root path and access.",
	Selection:         "Cannot identify the active installation. Check the original launcher and its links.",
	Preference:        "Cannot identify the installation for this task preference. Check the launcher and install directory.",
	Handoff:           "The npm launcher supplied an invalid upgrade request. Check the installed package and launcher.",
	PlanInvalid:       "The saved upgrade plan is invalid. Keep the records and check the version that created the plan.",
	PlanRoots:         "The saved task roots do not match the upgrade participants. Preserve the original roots and operation records.",
	PlanTarget:        "The saved release directory does not match the upgrade plan. Keep the original installation and operation records.",
	Continue:          "No upgrade is pending. Run delegate upgrade --status before starting one.",
	NoOffer:           "No upgrade offer exists to discard. Check delegate upgrade --status.",
	WrongOffer:        "The offer ID does not match the pending operation. Check delegate upgrade --status.",
	Started:           "Preparation has already started. Keep the operation and inspect delegate upgrade --status.",
	Downgrade:         "The requested release is older than the installed version. Select a newer release.",
	Policy:            "Task policy conflicts with the pending operation. Inspect delegate upgrade --status for the saved choice.",
	Manual:            "Only a manual offer accepts --continue. Follow the next action from delegate upgrade --status.",
	Binding:           "This task root or command directory is bound to another installation. Check the original installation.",
	Package:           "The supplied package does not match the pending upgrade. Keep the original operation and package.",
	Roots:             "The registered roots changed during preparation. Check the original installation and its task roots.",
	Prompt:            "Cannot obtain the task decision. Check terminal access and inspect delegate upgrade --status.",
	Inventory:         "Cannot verify running and queued work. Check supervisor status for the original root.",
	Cancel:            "Cannot confirm a task stop request. Inspect task status before taking further action.",
	Origin:            "Cannot preserve the original root identity. Keep the original root and operation records.",
	LoginCheck:        "Cannot verify the login service for restarting manual hosts. Check the login session.",
	LoginArm:          "Cannot confirm registering the upgrade recovery job. Check login services and upgrade status.",
	LoginTarget:       "The login job does not match the pending operation or release. Keep the original login job and records.",
	SchedulerInspect:  "Cannot verify the scheduler before upgrade. Check delegate scheduler status.",
	GatewayInspect:    "Cannot verify Gateway before upgrade. Check delegate gateway status for the original profile.",
	SchedulerPause:    "Could not confirm the scheduler pause. Check delegate scheduler status.",
	RetentionHandoff:  "Could not confirm saving retention state for the scheduler handoff. Stop and report this failure.",
	GatewayPause:      "Could not confirm the Gateway pause. Inspect delegate gateway status for the original profile.",
	SchedulerResume:   "Could not confirm scheduler recovery. Check delegate scheduler status.",
	GatewayResume:     "Could not confirm Gateway recovery. Inspect delegate gateway status for the original profile.",
	Switch:            "Cannot confirm switching the active release. Keep the operation and inspect the installation links.",
	Previous:          "Cannot confirm the original installation still matches. Keep the operation and inspect the selected release.",
	Abandon:           "Cannot confirm release of supervisor preparation. Keep the operation and check delegate supervisor status.",
	Drain:             "Cannot confirm that the supervisor finished draining work. Check delegate supervisor status.",
	ReceiptRead:       "Cannot verify the global skill receipt. Check its ownership, permissions and registration.",
	SkillBundle:       "Cannot verify the selected release's skill files. Check the original installer and version.",
	SkillTarget:       "Cannot verify the original skill directory. Check its location, ownership and permissions.",
	SkillChanged:      "Skill content differs from the receipt. Keep local edits and review before updating.",
	SkillMode:         "Skill file permissions differ or are unsafe. Check the original permissions before updating.",
	SkillLayout:       "The skill file layout differs from the receipt. Review added, removed or linked files.",
	SkillRouting:      "The routing rule requires explicit review. Check the existing hook before updating.",
	SkillCallback:     "Cannot verify the original callback. Review the existing hook before updating.",
	SkillInterrupted:  "Skill refresh was interrupted after release selection. Check the installed skills before updating them.",
	SkillHome:         "Cannot locate the skill installation. Check access to the home directory.",
	Pending:           "An installation upgrade has paused new work. Run delegate upgrade --status.",
	Register:          "Cannot register this task root with the installation. Check the existing binding and root access.",
	Launch:            "Could not start the selected Delegate command. Check the executable and permissions.",
	PackageLaunch:     "Could not launch the package updater. Check the package launcher and its runtime.",
	PackageExit:       "Package updater did not report success. Inspect its output and delegate upgrade --status.",
	Submission:        "Could not confirm starting the package upgrade job. Check delegate upgrade --status. Do not resubmit.",
	NPM:               "Cannot verify npm package metadata. Check package.json and the installed launcher.",
	Formula:           "Cannot verify that Homebrew selects the expected keg. Check the formula and opt link.",
}

func (c Code) Message() string { return messages[c] }

type failure struct {
	code  Code
	cause error
}

func (e *failure) Error() string { return string(e.code) + ": " + e.code.Message() }
func (e *failure) Unwrap() error { return e.cause }

// Wrap marks a failure at its owner. A broader stage cannot replace a more
// precise diagnosis. Joined failures remain separate branches.
func (c Code) Wrap(err error) error {
	if known, ok := errors.AsType[*failure](err); ok && known != nil {
		return err
	}
	return c.At(err)
}

// At retains both the failed operation and its underlying diagnosis, such
// as a scheduler resume that could not read the installation record.
func (c Code) At(err error) error {
	if err == nil || c.Message() == "" {
		return err
	}
	return &failure{code: c, cause: err}
}

// Storage refines the local stage only for observed operating system failures.
func Storage(stage Code, err error) error {
	switch {
	case errors.Is(err, syscall.ENOSPC):
		return Space.Wrap(err)
	case errors.Is(err, os.ErrPermission):
		return Access.Wrap(err)
	default:
		return stage.Wrap(err)
	}
}

func Interrupted(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return Canceled.Wrap(err)
	case errors.Is(err, context.DeadlineExceeded):
		return Timeout.Wrap(err)
	default:
		return err
	}
}

// Summary is the bounded diagnostic for entrypoints without a structured reply.
func Summary(err error, fallback Code) string {
	if err == nil {
		return ""
	}
	codes := Codes(err)
	if len(codes) == 0 {
		codes = []Code{fallback}
	}
	var lines []string
	for _, code := range codes {
		lines = append(lines, string(code)+". "+code.Message())
	}
	return strings.Join(lines, " ")
}

// Codes collects independent diagnoses in execution order, once per cause kind.
func Codes(err error) []Code {
	var found []Code
	prooferr.AnyErrorNode(err, func(node error) bool {
		if e, ok := errors.AsType[*failure](node); ok && e != nil && prooferr.ExactCause(node, e) && !slices.Contains(found, e.code) {
			found = append(found, e.code)
		}
		return false
	})
	return found
}

func (c Code) IsStateFailure() bool {
	return c == StateRead || c == StateInvalid || c == StateUnsafe || c == StateSave || c == Lock || c == LockClose
}
