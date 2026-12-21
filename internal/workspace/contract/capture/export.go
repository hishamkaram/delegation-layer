package capture

// CaptureArtifact describes one optional exported capture artifact. An empty
// Path with OmittedReason set means no truncated artifact was retained.
type CaptureArtifact struct {
	Path          string
	Length        int64
	SHA256        string
	OmittedReason string
}

// Omitted reports whether the artifact was intentionally not materialized.
func (a CaptureArtifact) Omitted() bool { return a.OmittedReason != "" }

// CaptureExport contains the optional patch and NUL-delimited name-status
// artifacts produced from one validated candidate. Patch and NameStatus are
// cumulative from the workspace base. Turn is set only for an observed turn
// and applies the same export policy from that turn's prelaunch baseline tree
// to the same final tree.
type CaptureExport struct {
	Patch      CaptureArtifact
	NameStatus CaptureArtifact
	Turn       *CaptureDiff
}

// CaptureDiff is one exported patch and name-status pair.
type CaptureDiff struct {
	Patch      CaptureArtifact
	NameStatus CaptureArtifact
}
