package main

import (
	"io"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/installation/integrations/documents"
)

func integrationDocuments(args []string, stdout io.Writer) int {
	if len(args) != 3 || args[2] != strings.TrimPrefix(version, "v") {
		return 2
	}
	if err := documents.Write(stdout, args[2]); err != nil {
		return 1
	}
	return 0
}
