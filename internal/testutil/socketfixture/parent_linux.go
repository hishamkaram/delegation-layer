package socketfixture

import "os"

func shortDirectory() (string, error) { return os.UserHomeDir() }
