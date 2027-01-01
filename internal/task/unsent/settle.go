package unsent

import "slices"

// Holds reports that the message or the start with this ID is not settled.
func (w Written) Holds(id string) bool {
	return w.Letter != nil && w.Letter.Message.ID == id || w.Start != nil && w.Start.TaskID == id
}

// Without settles the message or the start with this ID. What it was made from
// goes with it, or becomes a draft again so that the person can change it. Its
// places are free, because nobody can write there until then.
func (w Written) Without(id string, giveBack bool) Written {
	var madeFrom []Draft
	if w.Letter != nil && w.Letter.Message.ID == id {
		madeFrom, w.Letter = w.Letter.Drafts, nil
	}
	if w.Start != nil && w.Start.TaskID == id {
		madeFrom, w.Start = w.Start.Drafts(), nil
	}
	if giveBack {
		w.Drafts = slices.Concat(w.Drafts, madeFrom)
	}
	return w
}
