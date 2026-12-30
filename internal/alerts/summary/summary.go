// Package summary says what became of a task's question alerts. It is derived
// from records on every read and is never saved.
package summary

import "github.com/hishamkaram/delegation-layer/internal/task/alertrecord"

// Switch says whether a task uses a channel.
type Switch string

const (
	On  Switch = "on"
	Off Switch = "off"
)

// Problem explains why a task's alerts cannot be known or sent.
type Problem string

const (
	// SettingUnreadable means the task sent nothing, because the person's
	// choice could not be read when the task started.
	SettingUnreadable Problem = "setting_unreadable"
	// NotRecorded means the runner recorded no alerts: it predates them, or
	// its write failed.
	NotRecorded Problem = "not_recorded"
)

// Delivery is one alert on one channel. Its values are public.
type Delivery string

const (
	ChannelOff  Delivery = "off"
	Pending     Delivery = "pending"
	Sending     Delivery = "sending"
	Accepted    Delivery = "accepted"
	Failed      Delivery = "failed"
	TimedOut    Delivery = "timed_out"
	Unavailable Delivery = "unavailable"
	// NotSent means the task ended before it tried.
	NotSent Delivery = "not_sent"
	// MayNotHaveArrived means it was tried and nothing proves the outcome.
	MayNotHaveArrived Delivery = "may_not_have_arrived"
)

// Trouble reports a delivery that may leave the person unaware.
func (d Delivery) Trouble() bool {
	switch d {
	case Failed, TimedOut, Unavailable, NotSent, MayNotHaveArrived:
		return true
	case ChannelOff, Pending, Sending, Accepted:
	}
	return false
}

type Question struct {
	RequestID string   `json:"request_id"`
	Question  int      `json:"question"`
	Waiting   bool     `json:"waiting"`
	Desktop   Delivery `json:"desktop"`
	Command   Delivery `json:"command"`
}

type View struct {
	Desktop   Switch     `json:"desktop,omitempty"`
	Command   Switch     `json:"command,omitempty"`
	Problem   Problem    `json:"problem,omitempty"`
	Questions []Question `json:"questions,omitempty"`
	// Omitted counts older questions that are not listed.
	Omitted int `json:"omitted_questions,omitempty"`
}

// Resolve needs to know whether the runner still works: only then can a
// missing record still be written. A task without questions or a session has
// nothing to say.
func Resolve(history *alertrecord.History, running bool) *View {
	if history == nil || history.Session == nil && len(history.Questions) == 0 {
		return nil
	}
	view := &View{Omitted: history.Omitted}
	session := history.Session
	if session == nil {
		view.Problem = NotRecorded
		return view
	}
	view.Desktop, view.Command = state(session.Desktop), state(session.Command)
	if session.SettingUnreadable {
		view.Problem = SettingUnreadable
	}
	for _, saved := range history.Questions {
		// Only a live runner keeps a question open, even when another record
		// is damaged and the task's state is unknown.
		live := running || saved.Waiting
		view.Questions = append(view.Questions, Question{
			RequestID: saved.Question.RequestID, Question: saved.Question.Number, Waiting: saved.Waiting,
			Desktop: delivery(*session, saved, alertrecord.Desktop, live),
			Command: delivery(*session, saved, alertrecord.Command, live),
		})
	}
	return view
}

func state(on bool) Switch {
	if on {
		return On
	}
	return Off
}

func delivery(session alertrecord.Session, saved alertrecord.Saved, channel alertrecord.Channel, running bool) Delivery {
	switch result := saved.Results[channel]; {
	case !session.Uses(channel):
		return ChannelOff
	case result == alertrecord.Uncertain:
		return MayNotHaveArrived
	case result != "":
		return Delivery(result)
	case saved.Claimed[channel] && running:
		return Sending
	case saved.Claimed[channel]:
		return MayNotHaveArrived
	case running:
		return Pending
	}
	return NotSent
}
