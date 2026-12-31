// Package beside decides which task the workbench shows as a conversation next
// to its list, and whether the keys go to that conversation. Only the person
// changes it: a refresh of the list never does.
package beside

// Conversation is the pane that shows one task at a time.
type Conversation interface {
	Open(taskID string)
	Close()
	Focus(focused bool)
}

type Panel struct {
	conversation Conversation
	open         bool
	focused      bool
}

func New(conversation Conversation) Panel { return Panel{conversation: conversation} }

// Open reports that the list gives a part of its width away, to a conversation
// or to the details of a row that has none.
func (p *Panel) Open() bool { return p.open }

// Focused reports that the keys go to the conversation.
func (p *Panel) Focused() bool { return p.focused }

// Enter shows a task and gives it the keys.
func (p *Panel) Enter(taskID string) {
	p.open = true
	p.conversation.Open(taskID)
	p.focus(true)
}

// Select follows the person to another row. A row without a conversation has an
// empty taskID.
func (p *Panel) Select(taskID string) {
	switch {
	case !p.open:
	case taskID == "":
		p.conversation.Close()
	default:
		p.conversation.Open(taskID)
	}
}

// Back gives the keys to the list. Without room for both, the conversation goes.
func (p *Panel) Back(room bool) {
	p.focus(false)
	if !room {
		p.Hide()
	}
}

// Hide gives the whole width to the list and stops following the task.
func (p *Panel) Hide() {
	if !p.open {
		return
	}
	p.open = false
	p.focus(false)
	p.conversation.Close()
}

func (p *Panel) focus(focused bool) {
	p.focused = focused
	p.conversation.Focus(focused)
}
