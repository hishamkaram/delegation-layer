package conversation

import (
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/attach/conversation/retention"
)

// Every change of entries and of their cost goes through this file, so the two
// always agree.

func (c *Conversation) newest() *Entry {
	if len(c.entries) == 0 {
		return nil
	}
	return c.entries[len(c.entries)-1]
}

func (c *Conversation) add(entry *Entry, texts ...string) {
	c.last++
	entry.Number = c.last
	c.entries = append(c.entries, entry)
	c.price(entry, retention.EntryCost(texts...))
}

func (c *Conversation) price(entry *Entry, cost int) {
	c.cost += cost - entry.cost
	entry.cost = cost
}

func (c *Conversation) extend(entry *Entry, text []byte) {
	entry.text = append(entry.text, text...)
	c.price(entry, entry.cost+retention.TextCost(text))
}

// setText replaces the whole text of an entry.
func (c *Conversation) setText(entry *Entry, text []byte) {
	entry.text = text
	entry.Version++
	c.price(entry, retention.EntryCost()+retention.TextCost(text))
}

func (c *Conversation) remove(entry *Entry) {
	index := slices.Index(c.entries, entry)
	if index < 0 {
		return
	}
	if index == 0 {
		// The usual case moves nothing.
		c.entries[0] = nil
		c.entries = c.entries[1:]
	} else {
		c.entries = slices.Delete(c.entries, index, index+1)
	}
	c.price(entry, 0)
	c.forget(entry)
}

// forget lets go of an entry that is not shown any more.
func (c *Conversation) forget(entry *Entry) {
	// A later part of the same item can still point here.
	entry.dropped, entry.text = true, nil
	switch entry.Kind {
	case Speech:
		if c.texts[entry.item] == entry {
			delete(c.texts, entry.item)
		}
	case Step:
		delete(c.steps, entry.item)
	case Message:
		delete(c.messages, entry.Sent.Message.ID)
	case Question:
		c.forgetClosedQuestions()
	case Result, Rejected, Notice, Undescribed, Skipped, OrderUnknown:
	}
}

// forgetClosedQuestions keeps a question that can still be answered, however
// old it is.
func (c *Conversation) forgetClosedQuestions() {
	c.questions = slices.DeleteFunc(c.questions, func(entry *Entry) bool { return entry.dropped && !entry.Asked.Open })
}

func (c *Conversation) trim() {
	for len(c.entries) > 1 && retention.Exceeded(len(c.entries), c.cost) {
		c.remove(c.entries[0])
		c.trimmed = true
	}
	if only := c.newest(); only != nil && only.text != nil && retention.Exceeded(len(c.entries), c.cost) {
		c.setText(only, slices.Clone(only.text[retention.Cut(only.text):]))
		c.trimmed = true
	}
}
