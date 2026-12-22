package taskdir

// ControlListing describes names only. The operation owner still needs to
// validate a listed submission, even when a later record is also present.
type ControlListing struct {
	HasSubmission   bool
	HasOtherRecords bool
}

// ClassifyControlNames excludes the journal's own locks and the operation's
// request. Directory order cannot decide whether a submission needs checking.
func ClassifyControlNames(names []string, request, submission string) ControlListing {
	var listing ControlListing
	for _, name := range names {
		switch name {
		case controlOperationLockName, controlLifetimeOwnerLockName, request:
		case submission:
			listing.HasSubmission = true
		default:
			listing.HasOtherRecords = true
		}
	}
	return listing
}
