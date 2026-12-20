package session

func ValidID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	if !isASCIIAlphaNumeric(id[0]) {
		return false
	}
	for i := 1; i < len(id); i++ {
		c := id[i]
		if !isSessionIDPart(c) {
			return false
		}
	}
	return true
}

func isASCIIAlphaNumeric(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

func isSessionIDPart(c byte) bool {
	return isASCIIAlphaNumeric(c) || c == '.' || c == '_' || c == ':' || c == '-'
}
