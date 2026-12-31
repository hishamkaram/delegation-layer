package compose

import taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"

// Reply answers every question of the request at once. Its caller names it and
// checked each answer; answers has one entry for each question.
func Reply(request taskinteraction.InteractionRequest, answers []Answer) taskinteraction.InteractionMessage {
	sent := make(map[string][]string, len(request.Questions))
	for index, question := range request.Questions {
		if !answers[index].Empty() {
			sent[question.ID] = answers[index].values(question)
		}
	}
	return taskinteraction.InteractionMessage{Kind: "reply", RequestID: request.ID, Answers: sent}
}

// Dismiss ends the request without an answer. The action is one of package
// dismissal, and the request must allow it.
func Dismiss(request taskinteraction.InteractionRequest, action string) taskinteraction.InteractionMessage {
	return taskinteraction.InteractionMessage{Kind: "reply", RequestID: request.ID, Action: action}
}

func Guide(text string) taskinteraction.InteractionMessage {
	return taskinteraction.InteractionMessage{Kind: "steer", Text: text}
}
