package interactionview

import (
	"github.com/hishamkaram/delegation-layer/internal/app/nativeview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// FillSubmission reports an admitted message, or why another reply won.
func FillSubmission(response *controlresponse.Envelope, receipt taskdir.InteractionReceipt, err error) {
	if err != nil {
		response.Failure = nativeview.AnsweredFailure(err)
		return
	}
	response.Delivery = &receipt.Delivery
	if receipt.AuthorDropped {
		response.Diagnostics = append(response.Diagnostics, outputdiagnostic.OutputDiagnostic{
			Code: author.NotRecorded, Field: "author",
			Message: "The task's runner is from an earlier release and cannot store who wrote a message. The message was accepted without its author.",
		})
	}
}
