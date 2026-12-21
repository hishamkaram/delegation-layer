package human

import (
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/taskwait"
)

func WriteHuman(output *strings.Builder, wait *taskwait.Report) {
	if wait == nil {
		return
	}
	fmt.Fprintf(output, "wait mode=%s satisfied=%t\n", wait.Mode, wait.Satisfied)
	for _, item := range wait.Tasks {
		fmt.Fprintf(output, "%s ready=%t readiness=%s admission=%s liveness=%s publication=%s", item.TaskID, item.Ready, item.Readiness, item.Admission, item.Liveness, item.Publication)
		if item.Status != "" {
			fmt.Fprintf(output, " status=%s", item.Status)
		}
		if item.Failure != nil {
			fmt.Fprintf(output, " failure_code=%s", item.Failure.Code)
		}
		output.WriteByte('\n')
	}
}
