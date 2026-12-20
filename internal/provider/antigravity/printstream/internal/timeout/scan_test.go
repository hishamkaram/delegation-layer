package timeout

import (
	"fmt"
	"testing"

	printcontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/contract"
	printfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/printstream/internal/fixture"
)

func TestTimeoutMarkerSplitAtEveryBoundary(t *testing.T) {
	marker := []byte(printcontract.TimeoutMarker)
	for split := 0; split <= len(marker); split++ {
		t.Run(fmt.Sprintf("split-%02d", split), func(t *testing.T) {
			reader := &printfixture.Reader{Data: append([]byte("prefix"), append(append([]byte{}, marker...), []byte("suffix")...)...), Chunk: split + 1}
			assertTimeoutFound(t, reader)
		})
	}
}

func assertTimeoutFound(t *testing.T, reader *printfixture.Reader) {
	t.Helper()
	found, err := Scan(reader)
	if err != nil || !found || reader.Offset != len(reader.Data) || !reader.EOF {
		t.Fatalf("found=%v err=%v reader=%+v", found, err, reader)
	}
}
