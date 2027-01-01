package editor

import "github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/editor/internal/buffer"

// newLine keys add a line. Enter is not one of them: it sends.
var newLine = map[string]bool{"ctrl+j": true, "shift+enter": true, "alt+enter": true}

// keys move in the text or delete from it.
var keys = map[string]func(*buffer.Buffer){
	"left": (*buffer.Buffer).Left, "ctrl+b": (*buffer.Buffer).Left,
	"right": (*buffer.Buffer).Right, "ctrl+f": (*buffer.Buffer).Right,
	"up": (*buffer.Buffer).Up, "ctrl+p": (*buffer.Buffer).Up,
	"down": (*buffer.Buffer).Down, "ctrl+n": (*buffer.Buffer).Down,
	"alt+left": (*buffer.Buffer).WordLeft, "ctrl+left": (*buffer.Buffer).WordLeft, "alt+b": (*buffer.Buffer).WordLeft,
	"alt+right": (*buffer.Buffer).WordRight, "ctrl+right": (*buffer.Buffer).WordRight, "alt+f": (*buffer.Buffer).WordRight,
	"home": (*buffer.Buffer).LineStart, "ctrl+a": (*buffer.Buffer).LineStart,
	"end": (*buffer.Buffer).LineEnd, "ctrl+e": (*buffer.Buffer).LineEnd,
	"ctrl+home": (*buffer.Buffer).Start, "alt+<": (*buffer.Buffer).Start,
	"ctrl+end": (*buffer.Buffer).End, "alt+>": (*buffer.Buffer).End,

	"backspace": (*buffer.Buffer).DeleteLeft, "shift+backspace": (*buffer.Buffer).DeleteLeft, "ctrl+h": (*buffer.Buffer).DeleteLeft,
	"delete": (*buffer.Buffer).DeleteRight, "ctrl+d": (*buffer.Buffer).DeleteRight,
	"alt+backspace": (*buffer.Buffer).DeleteWordLeft, "ctrl+backspace": (*buffer.Buffer).DeleteWordLeft, "ctrl+w": (*buffer.Buffer).DeleteWordLeft,
	"alt+delete": (*buffer.Buffer).DeleteWordRight, "ctrl+delete": (*buffer.Buffer).DeleteWordRight, "alt+d": (*buffer.Buffer).DeleteWordRight,
	"ctrl+u": (*buffer.Buffer).DeleteLineStart,
	"ctrl+k": (*buffer.Buffer).DeleteLineEnd,
}
