package block

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/attach/conversation"
	"github.com/hishamkaram/delegation-layer/internal/attach/conversation/compose"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/dismissal"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func question(asked conversation.Asked, width int) []Row {
	fact, role := "closed without an answer", ui.RoleNeutral
	switch {
	case asked.Reply != "":
		fact = "answer sent"
	case asked.Open:
		fact, role = "waiting for you", ui.RoleWarning
	}
	shown := heading("Question", fact, role, width)
	for index, one := range asked.Request.Questions {
		text := one.Text
		if len(asked.Request.Questions) > 1 {
			text = fmt.Sprintf("(%d of %d) %s", index+1, len(asked.Request.Questions), text)
		}
		shown = append(shown, rows(text, width, Row{})...)
		for _, option := range compose.Choices(one) {
			shown = append(shown, rows("  - "+option.Label, width, Row{})...)
		}
	}
	return shown
}

func message(sent conversation.Sent, width int) []Row {
	title, text := "Guidance", sent.Message.Text
	if sent.Message.Kind == "reply" {
		title, text = "Answer", answer(sent)
	}
	fact, role := delivery(sent.Delivery)
	return append(heading(title+" from "+author.Display(sent.Message.Author), fact, role, width), rows(text, width, Row{})...)
}

// delivery says what is known about a message, and never more.
func delivery(delivery taskinteraction.InteractionDelivery) (string, ui.DisplayRole) {
	switch delivery.State {
	case "acknowledged":
		return "delivered", ui.RolePositive
	case "rejected":
		return "not delivered: " + delivery.Reason, ui.RoleNegative
	case "queued":
		return "saved, not delivered", ui.RoleNeutral
	case "sent":
		return "sent, not confirmed", ui.RoleNeutral
	default:
		return "delivery not confirmed", ui.RoleWarning
	}
}

// answer names choices by the labels that the person saw.
func answer(sent conversation.Sent) string {
	switch sent.Message.Action {
	case dismissal.Decline:
		return "Declined to answer."
	case dismissal.Cancel:
		return "Cancelled the question."
	}
	if sent.Answers == nil {
		var values []string
		for _, id := range slices.Sorted(maps.Keys(sent.Message.Answers)) {
			values = append(values, strings.Join(sent.Message.Answers[id], ", "))
		}
		return strings.Join(values, "\n")
	}
	var lines []string
	for index, one := range sent.Answers.Questions {
		values, answered := sent.Message.Answers[one.ID]
		if !answered {
			values = []string{"(skipped)"}
		}
		line := strings.Join(labels(one, values), ", ")
		if len(sent.Answers.Questions) > 1 {
			line = fmt.Sprintf("(%d) %s", index+1, line)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func labels(question taskinteraction.InteractionQuestion, values []string) []string {
	shown := slices.Clone(values)
	for index, value := range shown {
		for _, option := range compose.Choices(question) {
			if option.Value == value {
				shown[index] = option.Label
				break
			}
		}
	}
	return shown
}
