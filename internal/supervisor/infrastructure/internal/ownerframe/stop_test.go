package ownerframe_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/wirefixture"
)

func TestOwnerStopWireRejectsUnknownPreparationAndExecutableInputs(t *testing.T) {
	subject := wirefixture.OwnerRequestFixture()
	request := ownerframe.OwnerStopRequest{StopProtocol: 1, RootID: subject.RootID, Owner: subject.Owner, PublicationSHA256: subject.PublicationSHA256, Client: subject.Client, Deadline: subject.Deadline}
	data, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"runner":"/untrusted/program"`, `"arguments":["--untrusted"]`, `"protocol":3`, `"stop_protocol":1`, `"environment":[]`} {
		input := append([]byte{'{'}, data[1:]...)
		input = append(input[:len(input)-1], []byte(","+field+"}\n")...)
		_, stop, _, readErr := ownerframe.ReadOwnerControlFrame(bufio.NewReader(bytes.NewReader(input)))
		if readErr == nil || stop != (ownerframe.OwnerStopRequest{}) {
			t.Fatalf("stop accepted unknown/duplicate field %s: %v", field, readErr)
		}
	}
}
