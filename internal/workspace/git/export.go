package git

import (
	"context"
	"errors"
	"io"

	capturecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/capture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/artifactfile"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/scratchdir"
)

// ExportCapture writes the bounded binary patch and NUL-delimited name-status
// view for a capture candidate. Each stream is drained to completion; an
// artifact above ArtifactLimit is reported as omitted and no
// truncated file is retained. An observed turn also exports the same views
// from its prelaunch baseline tree to the same final tree.
func (g Git) ExportCapture(ctx context.Context, checkout gitrepo.Checkout, candidate capturecontract.CaptureCandidate, scratchDir string) (export capturecontract.CaptureExport, err error) {
	if ctx == nil {
		return capturecontract.CaptureExport{}, errors.Join(gitrepo.ErrInvalidGitContext, errors.New("nil export context"))
	}
	if err = g.validateCheckout(ctx, checkout); err != nil {
		return capturecontract.CaptureExport{}, err
	}
	if err = capturecontract.ValidateSource(candidate, checkout.Source); err != nil {
		return capturecontract.CaptureExport{}, err
	}
	if err = g.validateCandidateObjects(ctx, checkout, candidate); err != nil {
		return capturecontract.CaptureExport{}, err
	}
	scratch, scratchErr := scratchdir.Validate(scratchDir, "export", scratchdir.CheckoutPaths(checkout)...)
	if scratchErr != nil {
		return capturecontract.CaptureExport{}, scratchErr
	}
	cumulative, err := g.exportDiff(ctx, checkout, scratch, diffExport{patchName: capturecontract.CapturePatchName, nameStatusName: capturecontract.CaptureNameStatusName, from: candidate.BaseOID, to: candidate.TreeOID})
	export = capturecontract.CaptureExport{Patch: cumulative.Patch, NameStatus: cumulative.NameStatus}
	if err != nil || !candidate.ObservedTurn() {
		return export, err
	}
	turn, err := g.exportDiff(ctx, checkout, scratch, diffExport{patchName: capturecontract.TurnPatchName, nameStatusName: capturecontract.TurnNameStatusName, from: candidate.Turn.StartTreeOID, to: candidate.TreeOID})
	export.Turn = &turn
	return export, err
}

// diffExport names one patch and name-status pair between two validated
// objects under the single capture export policy.
type diffExport struct {
	patchName      string
	nameStatusName string
	from           string
	to             string
}

func (g Git) exportDiff(ctx context.Context, checkout gitrepo.Checkout, scratch string, spec diffExport) (capturecontract.CaptureDiff, error) {
	patch, err := g.exportArtifact(ctx, checkout, scratch, spec.patchName, []string{"diff", "--binary", "--full-index", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--src-prefix=a/", "--dst-prefix=b/", "--end-of-options", spec.from, spec.to})
	if err != nil {
		return capturecontract.CaptureDiff{Patch: patch}, err
	}
	nameStatus, err := g.exportArtifact(ctx, checkout, scratch, spec.nameStatusName, []string{"diff", "--name-status", "-z", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--end-of-options", spec.from, spec.to})
	return capturecontract.CaptureDiff{Patch: patch, NameStatus: nameStatus}, err
}

func (g Git) exportArtifact(ctx context.Context, checkout gitrepo.Checkout, scratchDir, name string, args []string) (capturecontract.CaptureArtifact, error) {
	return artifactfile.Write(scratchDir, name, func(output io.Writer) error {
		return g.run(ctx, checkout.CheckoutPath, args, nil, nil, output, nil)
	})
}
