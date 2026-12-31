package answer

// noticePrefix starts the text that agy 1.6.7 sends when its agent fails. ACP
// reports such a prompt as an ordinary end_turn, so only the text tells.
const noticePrefix = "\n⚠ "

// message is what is known of the message being written.
type message struct {
	id     string
	begun  bool
	chunks int
	head   [len(noticePrefix)]byte
	size   int
	last   byte
}

func (m *message) observe(data []byte) {
	if len(data) == 0 {
		return
	}
	if m.size < len(m.head) {
		copy(m.head[m.size:], data)
	}
	m.size += len(data)
	m.last = data[len(data)-1]
}

// failureNotice reports whether the message is one of agy's failure notices: a
// message of its own, sent in one piece, with exactly one line break before the
// sign and one at the end. An answer that quotes a notice has another shape,
// because agy starts a later message after two line breaks.
func (m *message) failureNotice() bool {
	return m.chunks == 1 && m.size > len(noticePrefix) && string(m.head[:]) == noticePrefix && m.last == '\n'
}
