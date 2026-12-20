package envelope

import (
	"math"
	"strconv"
	"strings"
)

func ValidDurationNumber(number string) bool {
	if len(number) == 0 || len(number) > MaxNumberBytes {
		return false
	}
	if strings.HasPrefix(number, "-") && durationNumberHasNonzeroMagnitude(number) {
		return false
	}
	value, err := strconv.ParseFloat(number, 64)
	return err == nil && value >= 0 && !math.IsNaN(value) && !math.IsInf(value, 0)
}

func durationNumberHasNonzeroMagnitude(number string) bool {
	mantissa := strings.TrimPrefix(number, "-")
	if exponent := strings.IndexAny(mantissa, "eE"); exponent >= 0 {
		mantissa = mantissa[:exponent]
	}
	for _, digit := range mantissa {
		if digit != '0' && digit != '.' {
			return true
		}
	}
	return false
}
