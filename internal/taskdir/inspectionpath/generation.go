package inspectionpath

const GenerationPrefix = "inspection-group-"

func ValidGeneration(generation string) bool {
	if len(generation) != 16 {
		return false
	}
	for _, char := range generation {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}
