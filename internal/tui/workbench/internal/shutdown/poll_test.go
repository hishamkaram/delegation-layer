package shutdown

import (
	"errors"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func TestTerminalPollRequiresPositiveHangupAndPreservesFaults(t *testing.T) {
	input, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := input.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	for _, fixture := range []struct {
		name   string
		events int16
		fault  error
		hangup bool
		want   error
	}{
		{name: "no event"},
		{name: "readable", events: unix.POLLIN},
		{name: "hangup", events: unix.POLLHUP, hangup: true},
		{name: "error without hangup", events: unix.POLLERR},
		{name: "invalid descriptor wins", events: unix.POLLHUP | unix.POLLNVAL, want: unix.EBADF},
		{name: "poll failure", fault: unix.EINTR, want: unix.EINTR},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			calls := 0
			hangup, pollErr := PollInputHangup(input, func(fds []unix.PollFd, timeout int) (int, error) {
				calls++
				if timeout != 0 || len(fds) != 1 || fds[0].Fd != int32(input.Fd()) || fds[0].Events != unix.POLLIN {
					t.Fatalf("poll did not observe the exact borrowed input without waiting: %+v timeout%d", fds, timeout)
				}
				fds[0].Revents = fixture.events
				count := 0
				if fixture.events != 0 {
					count = 1
				}
				return count, fixture.fault
			})
			if hangup != fixture.hangup || !errors.Is(pollErr, fixture.want) || calls != 1 {
				t.Fatalf("poll absence/fault became hangup: hangup%t err%v calls%d", hangup, pollErr, calls)
			}
		})
	}
}
