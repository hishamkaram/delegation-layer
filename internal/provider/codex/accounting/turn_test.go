package accounting

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

func TestTurnAddsEveryIncreaseLikeExec(t *testing.T) {
	for name, test := range map[string]struct {
		updates       []string
		input, output int64
		reliable      bool
	}{
		"one update":               {[]string{totals(10, 4)}, 10, 4, true},
		"running totals":           {[]string{totals(10, 4), totals(16, 9)}, 16, 9, true},
		"repeated update":          {[]string{totals(10, 4), totals(10, 4)}, 10, 4, true},
		"totals restarted lower":   {[]string{totals(10, 4), totals(6, 1), totals(9, 3)}, 13, 6, true},
		"malformed between":        {[]string{totals(10, 4), `{"total":7}`, totals(12, 5)}, 12, 5, false},
		"missing totals":           {[]string{totals(10, 4), `{}`}, 10, 4, false},
		"sum does not fit":         {[]string{totals(9223372036854775807, 4), totals(0, 4), totals(5, 4)}, 9223372036854775807, 4, false},
		"negative counter ignored": {[]string{totals(10, 4), totals(-1, 5)}, 10, 5, false},
	} {
		t.Run(name, func(t *testing.T) {
			var turn Turn
			for _, update := range test.updates {
				turn.Observe(value(update))
			}
			records := turn.Totals().Records(taskusage.UsageReliabilityReported)
			if len(records) != 1 || records[0].InputTokens == nil || records[0].OutputTokens == nil ||
				*records[0].InputTokens != test.input || *records[0].OutputTokens != test.output {
				t.Fatalf("records=%+v", records)
			}
			if reliable := records[0].Reliability == taskusage.UsageReliabilityReported; reliable != test.reliable || (len(turn.Totals().Warning()) == 0) != test.reliable {
				t.Fatalf("reliability=%s warning=%+v", records[0].Reliability, turn.Totals().Warning())
			}
		})
	}
}

// The same counters must give the same record in both modes.
func TestTurnRecordMatchesTheExecRecord(t *testing.T) {
	exec, reliable := parseCurrentUsage(value(`{"input_tokens":100,"cached_input_tokens":60,"cache_write_input_tokens":7,"output_tokens":20,"reasoning_output_tokens":5}`), execCounters)
	if !reliable {
		t.Fatal("exec counters were not readable")
	}
	var turn Turn
	turn.Observe(value(`{"total":{"totalTokens":120,"inputTokens":100,"cachedInputTokens":60,"cacheWriteInputTokens":7,"outputTokens":20,"reasoningOutputTokens":5},"last":{}}`))
	want, got := exec.Records(taskusage.UsageReliabilityReported), turn.Totals().Records(taskusage.UsageReliabilityReported)
	if len(want) != 1 || !reflect.DeepEqual(got, want) {
		t.Fatalf("interactive=%+v exec=%+v", got, want)
	}
}

func TestTurnWithoutUpdatesHasNoUsage(t *testing.T) {
	var turn Turn
	if records := turn.Totals().Records(taskusage.UsageReliabilityReported); records != nil || turn.Totals().Warning() != nil {
		t.Fatalf("records=%+v", records)
	}
}

func totals(input, output int64) string {
	return fmt.Sprintf(`{"total":{"inputTokens":%d,"cachedInputTokens":0,"cacheWriteInputTokens":0,"outputTokens":%d,"reasoningOutputTokens":0}}`, input, output)
}

func value(text string) providerjson.Value {
	return providerjson.Value{Reader: strings.NewReader(text), End: int64(len(text))}
}
