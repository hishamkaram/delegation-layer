package turnanswers

import (
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/answers"
	cxanswer "github.com/hishamkaram/delegation-layer/internal/provider/codex/answer"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
)

func TestSelectionKeepsTheAnswersOfOneTurn(t *testing.T) {
	const guidance = "guidance"
	for name, test := range map[string]struct {
		steps  []string // phase of each completed message, or guidance
		blank  bool
		want   []cxanswer.Span
		wantOK bool
		// omitted is the line of the message reported as left out.
		omitted uint64
	}{
		"last answer wins": {
			steps: []string{"commentary", "final_answer", "", "commentary"},
			want:  []cxanswer.Span{span(2, answers.Caller)}, wantOK: true,
		},
		"guidance during work gives one answer": {
			steps: []string{"commentary", guidance, "final_answer"},
			want:  []cxanswer.Span{span(2, answers.Caller)}, wantOK: true,
		},
		"both answers are kept": {
			steps: []string{"final_answer", guidance, "commentary", "final_answer"},
			want:  []cxanswer.Span{span(0, answers.Caller), span(3, answers.Guidance)}, wantOK: true,
		},
		"every guidance message can add one": {
			steps: []string{"final_answer", guidance, "partial_answer", guidance, "final_answer"},
			want:  []cxanswer.Span{span(0, answers.Caller), span(2, answers.Guidance), span(4, answers.Guidance)}, wantOK: true,
		},
		"unmarked text before guidance may be progress": {
			steps: []string{"", guidance, "final_answer"},
			want:  []cxanswer.Span{span(2, answers.Caller)}, wantOK: true, omitted: 1,
		},
		"the first unmarked text left out is reported": {
			steps: []string{"commentary", "", guidance, "", guidance, "final_answer"},
			want:  []cxanswer.Span{span(5, answers.Caller)}, wantOK: true, omitted: 2,
		},
		"unmarked text replaced before guidance is not reported": {
			steps: []string{"", "final_answer", guidance, "final_answer"},
			want:  []cxanswer.Span{span(1, answers.Caller), span(3, answers.Guidance)}, wantOK: true,
		},
		"unmarked text is the answer when nothing follows": {
			steps: []string{"", guidance},
			want:  []cxanswer.Span{span(0, answers.Caller)}, wantOK: true,
		},
		"marked answer stays when guidance gets none": {
			steps: []string{"final_answer", guidance, "commentary"},
			want:  []cxanswer.Span{span(0, answers.Caller)}, wantOK: true,
		},
		"no answer":        {steps: []string{"commentary", guidance}},
		"only blank text":  {steps: []string{"final_answer", guidance, "final_answer"}, blank: true, want: []cxanswer.Span{span(0, answers.Caller), span(2, answers.Guidance)}},
		"blank unmarked":   {steps: []string{"", guidance, ""}, blank: true, want: []cxanswer.Span{span(2, answers.Caller)}},
		"nothing happened": {},
	} {
		t.Run(name, func(t *testing.T) {
			var selection Selection
			for index, step := range test.steps {
				if step == guidance {
					selection.Guidance()
					continue
				}
				selection.Complete(Message{Line: uint64(index) + 1, Start: int64(index), End: int64(index) + 1, Phase: step, Nonblank: !test.blank})
			}
			got, ok := selection.Answers()
			if ok != test.wantOK || !slices.Equal(got, test.want) {
				t.Fatalf("answers=%+v ok=%t, want %+v ok=%t", got, ok, test.want, test.wantOK)
			}
			requireOmission(t, selection.Diagnostics(), test.omitted)
		})
	}
}

// requireOmission wants one valid report of the message on this line, or none
// for line zero.
func requireOmission(t *testing.T, diagnostics []outputdiagnostic.OutputDiagnostic, line uint64) {
	t.Helper()
	if line == 0 {
		if len(diagnostics) != 0 {
			t.Fatalf("diagnostics=%+v, want none", diagnostics)
		}
		return
	}
	if len(diagnostics) != 1 || diagnostics[0].Event != line || diagnostics[0].Offset != int64(line)-1 {
		t.Fatalf("diagnostics=%+v, want line %d", diagnostics, line)
	}
	if err := outputdiagnostic.ValidateOutputDiagnostics(diagnostics); err != nil {
		t.Fatal(err)
	}
}

func TestOneNonblankAnswerIsEnough(t *testing.T) {
	var selection Selection
	selection.Complete(Message{Phase: "final_answer", Nonblank: true})
	selection.Guidance()
	selection.Complete(Message{Start: 1, End: 2, Phase: "final_answer"})
	if got, ok := selection.Answers(); !ok || len(got) != 2 {
		t.Fatalf("answers=%+v ok=%t", got, ok)
	}
}

func span(index int64, origin answers.Origin) cxanswer.Span {
	return cxanswer.Span{Start: index, End: index + 1, Origin: origin}
}
