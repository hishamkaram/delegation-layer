package artifactview

import (
	"fmt"
	"strings"

	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logdescriptor"
)

func Payload(output *strings.Builder, payload *taskpayload.PayloadDescriptor) {
	if payload != nil {
		fmt.Fprintf(output, "payload=%s length=%d sha256=%s\n", payload.Basename, payload.Length, payload.SHA256)
	}
}

func Raw(output *strings.Builder, raw []logdescriptor.LogDescriptor) {
	for _, descriptor := range raw {
		fmt.Fprintf(output, "raw path=%s available=%t sealed=%t", descriptor.Path, descriptor.Available, descriptor.Sealed)
		if descriptor.Size != nil {
			fmt.Fprintf(output, " size=%d", *descriptor.Size)
		}
		if descriptor.SHA256 != "" {
			fmt.Fprintf(output, " sha256=%s", descriptor.SHA256)
		}
		output.WriteByte('\n')
	}
}
