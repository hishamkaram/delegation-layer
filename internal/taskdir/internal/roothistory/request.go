package roothistory

import (
	"fmt"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	inspection "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
)

type Entry struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

func Digest(entries []Entry) (string, error) {
	// Include sorted typed paths so moving identical bytes between namespaces
	// changes the snapshot independently of filesystem enumeration order.
	slices.SortFunc(entries, func(left, right Entry) int { return strings.Compare(left.Path, right.Path) })
	return recordcodec.Digest(entries)
}

func Inspection(data []byte, rootID, id string) (inspection.RequestRecord, error) {
	var request inspection.RequestRecord
	if err := controlrecord.DecodeStrict(data, &request); err != nil {
		return inspection.RequestRecord{}, err
	}
	if err := inspection.ValidateRequestRecord(request, rootID); err != nil {
		return inspection.RequestRecord{}, err
	}
	if request.IdentityID() != id {
		return inspection.RequestRecord{}, taskfault.ErrIdentityMismatch
	}
	return request, nil
}

func Request(family, id, name string, data []byte, connector *taskconnector.ConnectorContext, expectedToken string) (Entry, error) {
	if connector != nil && connector.RootToken != expectedToken {
		return Entry{}, fmt.Errorf("%w: mixed connector root token history", taskfault.ErrIdentityMismatch)
	}
	return Entry{Path: family + "/" + id + "/" + name, SHA256: taskdigest.ComputeSHA256(data)}, nil
}
