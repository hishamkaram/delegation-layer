package recordpath

import (
	"fmt"
)

func SettlementName(sequence uint64) string { return fmt.Sprintf("settlement-%020d.json", sequence) }
