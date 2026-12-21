package connectorrequest_test

import (
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
)

func connectorDependencies() app.Dependencies {
	return app.Dependencies{PredicateRegistry: predicate.Default, Environment: []string{}}
}

func invoke(args []string, input io.Reader, stdout, stderr io.Writer) int {
	return withDependencies(connectorDependencies())(args, input, stdout, stderr)
}

func withDependencies(deps app.Dependencies) func([]string, io.Reader, io.Writer, io.Writer) int {
	return func(args []string, input io.Reader, stdout, stderr io.Writer) int {
		call := deps
		call.Input = input
		return app.Run(args, stdout, stderr, call)
	}
}
