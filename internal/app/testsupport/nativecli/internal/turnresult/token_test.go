package turnresult

import (
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/resultread"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
)

func TestRuntimeRestartLiveCodexResultRequiresCompleteBoundToken(t *testing.T) {
	for _, variant := range []string{"token", "newline", "changed bytes", "partial range", "different authenticated answer"} {
		t.Run(variant, func(t *testing.T) {
			data := []byte(Token)
			if variant == "newline" {
				data = append(data, '\n')
			}
			expected := taskpayload.PayloadDescriptor{Basename: "result.txt", Length: int64(len(data)), SHA256: taskdigest.ComputeSHA256(data)}
			result := resultread.Range{Descriptor: expected, Data: slices.Clone(data), NextOffset: expected.Length, EOF: true}
			switch variant {
			case "token", "newline":
			case "changed bytes":
				result.Data[0] = 'X'
			case "partial range":
				result.EOF = false
			case "different authenticated answer":
				result.Data = []byte("OTHER_HARMLESS_TOKEN")
				expected.Length, expected.SHA256 = int64(len(result.Data)), taskdigest.ComputeSHA256(result.Data)
				result.Descriptor, result.NextOffset = expected, expected.Length
			default:
				t.Fatal("unknown result fixture")
			}
			err := Validate(result, expected)
			wantValid := variant == "token" || variant == "newline"
			if (err == nil) != wantValid {
				t.Fatalf("result acceptance=%t want=%t", err == nil, wantValid)
			}
		})
	}
}
