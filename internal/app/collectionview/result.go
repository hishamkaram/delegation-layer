package collectionview

import (
	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collection"

	"github.com/hishamkaram/delegation-layer/internal/app/continuationview"
	"github.com/hishamkaram/delegation-layer/internal/app/publicationview"
	"github.com/hishamkaram/delegation-layer/internal/app/rejectionview"

	"github.com/hishamkaram/delegation-layer/internal/macsession"

	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
)

func Completed(response controlresponse.Envelope, completion *collection.CollectionCompletion, root string, finalErr error, providerSession macsession.Status) (controlresponse.Envelope, int, error) {
	result, code, cause := Result(response, completion.Outcome, completion.CollectionError)
	continuationview.Offer(&result, root, completion.Continuation)
	if completion.ReleaseError != nil {
		cause = finalErr
		code = 1
		result.SetError(finalErr)
	}
	if completion.CollectionError == nil && completion.ReleaseError == nil {
		rejectionview.Apply(&result, completion.RecoveryAvailable, providerSession)
	}
	return result, code, cause
}

func Result(response controlresponse.Envelope, outcome *taskoutcome.OutcomeRecord, collectErr error) (controlresponse.Envelope, int, error) {
	if publicationview.ForCollection(&response, outcome) {
		if collectErr != nil {
			return commandfailure.Result(response, collectErr, 1)
		}
		return response, 0, nil
	}
	if collectErr != nil {
		return commandfailure.Result(response, collectErr, 1)
	}
	return response, 4, nil
}
