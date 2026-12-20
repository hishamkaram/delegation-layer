package output

import (
	"fmt"
	"io"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"
)

func writeAccessHuman(output io.Writer, response gatewayreply.Response) error {
	if response.Access == nil {
		return nil
	}
	_, err := fmt.Fprintf(output, "filesystem_access=%s revision=%d\n", response.Access.Mode, response.Access.Revision)
	return err
}
