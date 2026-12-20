package framefixture

import (
	"fmt"
)

const TaskID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func Session(taskID, sessionID string) string {
	return fmt.Sprintf(`{"type":"session","task_id":%q,"session_id":%q}`+"\n", taskID, sessionID)
}

func Answer(taskID, text string) string {
	return fmt.Sprintf(`{"type":"answer_chunk","task_id":%q,"text":%q}`+"\n", taskID, text)
}

func Result(taskID, sessionID string, success bool) string {
	return fmt.Sprintf(`{"type":"result","task_id":%q,"session_id":%q,"success":%t}`+"\n", taskID, sessionID, success)
}
