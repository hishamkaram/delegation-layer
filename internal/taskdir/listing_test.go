package taskdir

import "testing"

func TestControlListingPreservesSubmissionRegardlessOfReceiptOrder(t *testing.T) {
	for _, names := range [][]string{
		{"receipt.json", "submission.json"},
		{"submission.json", "receipt.json"},
	} {
		got := ClassifyControlNames(names, "request.json", "submission.json")
		if !got.HasSubmission || !got.HasOtherRecords {
			t.Errorf("listing %v lost the submission or receipt: %+v", names, got)
		}
	}
}
