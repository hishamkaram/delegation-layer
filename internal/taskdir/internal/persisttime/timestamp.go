package persisttime

import (
	"time"
)

func Timestamp() string { return time.Now().UTC().Format(time.RFC3339Nano) }
