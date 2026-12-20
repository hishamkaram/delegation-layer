package commandclass

func IsJSONStatus(args []string) bool {
	if len(args) < 2 || args[0] != "status" {
		return false
	}
	for _, arg := range args[1:] {
		if arg == "--json" {
			return true
		}
	}
	return false
}
