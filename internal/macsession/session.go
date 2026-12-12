// Package macsession observes the macOS security (audit) session of the calling
// process. Provider credentials stored in the login Keychain are normally
// reachable only from the user's GUI login session, so Delegate records which
// session started its runtime and its provider tasks.
//
// An Observation is the only stored fact; Status is always derived from it so
// a record cannot carry a classification that disagrees with its attributes.
// Graphic access describes the session, not an unlocked Keychain or a valid
// provider login.
package macsession

// Status is the derived classification of an Observation.
type Status string

const (
	// StatusGUI means the session has graphic access, as a GUI login session does.
	StatusGUI Status = "gui"
	// StatusNonGUI means the session was observed and lacks graphic access, as an
	// SSH session does.
	StatusNonGUI Status = "non_gui"
	// StatusUnknown means no successful observation exists.
	StatusUnknown Status = "unknown"
)

// sessionHasGraphicAccess is the Security.framework AuthSession.h attribute bit.
const sessionHasGraphicAccess uint32 = 0x0010

// Observation is one SessionGetInfo result for the calling process. Available
// is false when the platform is unsupported or the native call failed; the
// other fields are then zero and carry no meaning.
type Observation struct {
	Available  bool   `json:"available"`
	SessionID  uint32 `json:"session_id"`
	Attributes uint32 `json:"attributes"`
}

// Status classifies the observation. A failed or unsupported observation is
// unknown, never non-GUI.
func (o Observation) Status() Status {
	if !o.Available {
		return StatusUnknown
	}
	if o.Attributes&sessionHasGraphicAccess != 0 {
		return StatusGUI
	}
	return StatusNonGUI
}

// Valid reports whether the observation is internally consistent: an
// unavailable observation carries no session data.
func (o Observation) Valid() bool {
	return o.Available || (o.SessionID == 0 && o.Attributes == 0)
}

// Supported reports whether this platform can observe a security session.
func Supported() bool { return supported }

// Current observes the calling process's security session.
func Current() Observation { return current() }
