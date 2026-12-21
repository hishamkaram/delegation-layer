package recordpath

import (
	"fmt"
)

func AssumptionName(sequence uint64) string { return fmt.Sprintf("assumption-%020d.json", sequence) }

func PublicationName(sequence uint64) string { return fmt.Sprintf("publication-%020d.json", sequence) }
