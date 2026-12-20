package grammar

import (
	"errors"
	"strings"
	"testing"
)

func TestGrammarRejectsExtensionsAndEmptyListElements(t *testing.T) {
	for _, expression := range []string{
		"", "@daily", "@every 1m", "0 * * * * *", "0 0 * * * 2027",
		"TZ=UTC 0 0 * * *", "CRON_TZ=UTC 0 0 * * *", "0 0 ? * MON",
		"0 0 L * *", "0 0 15W * *", "0 0 * * MON#2", "0 0 * * 5L",
		",0 0 * * *", "0, 0 * * *", "0,,1 0 * * *", "0 0 , * *",
		"0 0 *-2 * *", "0 0 * * *\n", strings.Repeat("0", 257) + " * * * *",
	} {
		if err := Validate(expression); !errors.Is(err, ErrInvalidExpression) {
			t.Fatalf("expression %q accepted: %v", expression, err)
		}
	}
	for _, expression := range []string{"0 0 * * WED", "0,30 1-5/2 * JAN,MAR MON-FRI", "5/10 */2 */1 * SUN", "* * * * *"} {
		if err := Validate(expression); err != nil {
			t.Fatalf("ordinary grammar %q rejected: %v", expression, err)
		}
	}
}
