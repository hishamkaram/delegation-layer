package tickclock

import (
	"context"
	"slices"
	"time"
)

// Clock advances only when Sleep is called, so tests control time.
type Clock struct {
	now     time.Time
	sleeps  []time.Duration
	Block   bool
	OnSleep func()
}

func New() *Clock { return &Clock{now: time.Unix(1_000, 0)} }

func (c *Clock) Now() time.Time { return c.now }

func (c *Clock) Sleep(ctx context.Context, d time.Duration) error {
	c.sleeps = append(c.sleeps, d)
	if c.OnSleep != nil {
		c.OnSleep()
	}
	if c.Block {
		<-ctx.Done()
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	c.now = c.now.Add(d)
	return nil
}

func (c *Clock) Sleeps() []time.Duration { return slices.Clone(c.sleeps) }

func (c *Clock) Advance(d time.Duration) { c.now = c.now.Add(d) }
