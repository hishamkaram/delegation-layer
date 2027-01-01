// Package typed joins the two fields a provider uses for one question that offers
// choices and also takes a typed answer.
package typed

import (
	"maps"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/provider/acp/elicitation"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/selection"
)

// separator joins several typed answers into the one text the field takes.
const separator = ", "

// Naming is how a provider names the field that takes the typed answer.
type Naming struct {
	// KeySuffix follows the key of the main field.
	KeySuffix string
	// Title is the title that goes with the title of the main field.
	Title func(main string) string
}

// Form is a question form in which every pair is one question.
type Form struct {
	native elicitation.Form
	// typed names the field that takes the typed answer of a main field.
	typed map[string]string
}

// Fold finds the pairs of native. Fields that are not clearly a pair stay
// separate questions.
func Fold(native elicitation.Form, naming Naming) Form {
	form := Form{native: native, typed: map[string]string{}}
	for index := 1; index < len(native.Fields); index++ {
		if main, other := native.Fields[index-1], native.Fields[index]; naming.paired(main, other) {
			form.typed[main.Key] = other.Key
		}
	}
	return form
}

func (n Naming) paired(main, other elicitation.Field) bool {
	return main.Kind != elicitation.Text && !main.Required && main.Limit == (selection.Limit{}) &&
		other.Kind == elicitation.Text && !other.Required && len(other.Default) == 0 &&
		other.Key == main.Key+n.KeySuffix && other.Title == n.Title(main.Title)
}

// Questions shows each pair as one question that also takes free text.
func (f Form) Questions() []taskinteraction.InteractionQuestion {
	questions := slices.DeleteFunc(f.native.Questions(), func(question taskinteraction.InteractionQuestion) bool {
		return slices.Contains(slices.Collect(maps.Values(f.typed)), question.ID)
	})
	for index := range questions {
		if _, pair := f.typed[questions[index].ID]; pair {
			questions[index].FreeText = true
		}
	}
	return questions
}

// Reply builds the native result, with each typed answer in its own field.
func (f Form) Reply(action string, answers map[string][]string) (elicitation.Reply, error) {
	native := maps.Clone(answers)
	for _, field := range f.native.Fields {
		other, pair := f.typed[field.Key]
		values, answered := answers[field.Key]
		if !pair || !answered {
			continue
		}
		offered, written := split(field, values)
		delete(native, field.Key)
		if len(offered) > 0 {
			native[field.Key] = offered
		}
		if len(written) > 0 {
			native[other] = []string{strings.Join(written, separator)}
		}
	}
	return f.native.Reply(action, native)
}

func split(field elicitation.Field, values []string) (offered, written []string) {
	for _, value := range values {
		if field.Offers(value) {
			offered = append(offered, value)
		} else {
			written = append(written, value)
		}
	}
	return offered, written
}
