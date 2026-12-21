package commandline

func CompletionCommand(root, operation string) []string {
	argv := []string{"delegate"}
	if root != "" {
		argv = append(argv, "--root", root)
	}
	return append(argv, "supervisor", "ensure-owner", "--complete-upgrade", operation, "--refresh-owner", "--json")
}
