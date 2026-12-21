package repaireditor

import (
	"strings"
)

const editorScript = `set -eu
task_id=${DELEGATE_PUEUE_EDIT_TASK_ID:?}
edit_path=$0
command_file="$edit_path/$task_id/command"
printf '%s' "$DELEGATE_PUEUE_EDIT_EXPECTED_COMMAND" | /usr/bin/cmp -s - "$command_file"
printf '%s' "$DELEGATE_PUEUE_EDIT_REPLACEMENT_COMMAND" > "$command_file"
`

func quoteShell(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func runnerEditEnvironment(environment []string, numericID, expected, replacement, editor string) []string {
	values := environment
	values = setEnvironment(values, "EDITOR", editor)
	values = setEnvironment(values, "DELEGATE_PUEUE_EDIT_TASK_ID", numericID)
	values = setEnvironment(values, "DELEGATE_PUEUE_EDIT_EXPECTED_COMMAND", expected)
	values = setEnvironment(values, "DELEGATE_PUEUE_EDIT_REPLACEMENT_COMMAND", replacement)
	return values
}

func setEnvironment(environment []string, name, value string) []string {
	values := make([]string, 0, len(environment)+1)
	for _, entry := range environment {
		key, _, found := strings.Cut(entry, "=")
		if !found || key != name {
			values = append(values, entry)
		}
	}
	return append(values, name+"="+value)
}

func LegacyEnvironment(environment []string, numericID, expected, replacement string) []string {
	return runnerEditEnvironment(environment, numericID, expected, replacement, "/bin/sh -c "+quoteShell(editorScript))
}

func (parent Parent) Environment(environment []string, root, numericID, expected, replacement string) []string {
	environment = runnerEditEnvironment(environment, numericID, expected, replacement, repairEditorToken)
	environment = setEnvironment(environment, repairRootEnv, root)
	return repairActuatorEnvironment(environment, &parent)
}
