package contractfixture

import (
	"strings"
	"time"
)

const (
	ScheduleID = "0123456789abcdef0123456789abcdef"
	TaskID     = "fedcba9876543210fedcba9876543210"
)

func At(seconds int64) time.Time { return time.Unix(seconds, 0).UTC() }

func DigestOf(character byte) string { return strings.Repeat(string(character), 64) }
