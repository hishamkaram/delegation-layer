package socketfixture

// shortDirectory stays outside the home directory. While Finder calculates
// folder sizes there it writes .DS_Store files, also into hidden folders, and
// fixtures that compare their files then see a change they did not make. The
// per-user temporary directory is too long for the longest socket names.
func shortDirectory() (string, error) { return "/tmp", nil }
