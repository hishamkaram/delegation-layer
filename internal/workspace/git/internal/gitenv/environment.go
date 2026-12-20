package gitenv

import (
	"fmt"
	"sort"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
)

var gitRedirectionVariables = map[string]struct{}{
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": {},
	"GIT_COMMON_DIR":                   {},
	"GIT_DIR":                          {},
	"GIT_INDEX_FILE":                   {},
	"GIT_NAMESPACE":                    {},
	"GIT_OBJECT_DIRECTORY":             {},
	"GIT_OBJECT_DIRECTORY_RELATIVE":    {},
	"GIT_WORK_TREE":                    {},
}

// Every owned command is noninteractive and skips optional index locks, such
// as a status refresh write-back. Required writer locks are unaffected.
var gitReservedEnvironment = map[string]string{
	"GIT_OPTIONAL_LOCKS":  "0",
	"GIT_TERMINAL_PROMPT": "0",
}

func Build(inherited []string, overrides map[string]string) ([]string, error) {
	if err := Validate(inherited); err != nil {
		return nil, err
	}

	overrideKeys := make([]string, 0, len(overrides))
	for key, value := range overrides {
		if key == "" || strings.ContainsRune(key, '=') || strings.ContainsRune(value, '\x00') {
			return nil, fmt.Errorf("%w: invalid environment override", gitrepo.ErrInvalidGitContext)
		}
		if _, blocked := gitRedirectionVariables[key]; blocked && key != "GIT_INDEX_FILE" {
			return nil, fmt.Errorf("%w: unsupported Git environment override %s", gitrepo.ErrInvalidGitContext, key)
		}
		if _, reserved := gitReservedEnvironment[key]; reserved {
			return nil, fmt.Errorf("%w: reserved Git environment override %s", gitrepo.ErrInvalidGitContext, key)
		}
		overrideKeys = append(overrideKeys, key)
	}
	sort.Strings(overrideKeys)

	environment := make([]string, 0, len(inherited)+len(overrides)+len(gitReservedEnvironment))
	for _, entry := range inherited {
		key, _, _ := strings.Cut(entry, "=")
		if _, blocked := gitRedirectionVariables[key]; blocked {
			continue
		}
		if _, replaced := overrides[key]; replaced {
			continue
		}
		if _, reserved := gitReservedEnvironment[key]; reserved {
			continue
		}
		environment = append(environment, entry)
	}
	for _, key := range overrideKeys {
		environment = append(environment, key+"="+overrides[key])
	}
	for _, key := range []string{"GIT_OPTIONAL_LOCKS", "GIT_TERMINAL_PROMPT"} {
		environment = append(environment, key+"="+gitReservedEnvironment[key])
	}
	return environment, nil
}

func Validate(environment []string) error {
	for _, entry := range environment {
		key, value, found := strings.Cut(entry, "=")
		if !found {
			continue
		}
		if _, blocked := gitRedirectionVariables[key]; blocked && value != "" {
			return fmt.Errorf("%w: inherited %s is set", gitrepo.ErrInvalidGitContext, key)
		}
	}
	return nil
}
