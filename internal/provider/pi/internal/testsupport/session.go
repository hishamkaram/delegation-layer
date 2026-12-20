package testsupport

import (
	"fmt"
)

func SessionLine(id string) string {
	return fmt.Sprintf(`{"type":"session","version":3,"id":%q,"cwd":"/workspace"}`, id)
}
