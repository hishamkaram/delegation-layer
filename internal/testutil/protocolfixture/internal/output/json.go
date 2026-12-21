package output

import (
	"encoding/json"
	"fmt"
	"os"
)

func JSON(v any) int {
	if err := json.NewEncoder(os.Stdout).Encode(v); err != nil {
		fmt.Fprintf(os.Stderr, "writing fixture result: %v\n", err)
		return 1
	}
	return 0
}
