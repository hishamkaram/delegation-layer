package historicalpair

import (
	"fmt"
	"path/filepath"
	"strings"
)

func (e Files) EditClient() string {
	base := e.Directory
	branch := fmt.Sprintf(`  edit)
    [ "${DELEGATE_PUEUE_EDIT_TASK_ID-}" = 8 ] || exit 64
    printf '%%s' "$DELEGATE_PUEUE_EDIT_EXPECTED_COMMAND" | /usr/bin/cmp -s - '%s/queued-old-command'
    printf '%%s' "$DELEGATE_PUEUE_EDIT_REPLACEMENT_COMMAND" | /usr/bin/cmp -s - '%s/queued-new-command'
    /usr/bin/cmp -s '%s/queued-before.json' '%s'
    /bin/cp '%s/queued-after.json' '%s'
    ;;
  shutdown)`, base, base, base, e.Status, base, e.Status)
	source := Client("B", e.Ready, filepath.Join(e.Root, ".supervisor", "run", "pueue.pid"), e.Status, e.Commands)
	source = strings.Replace(source, "|add|enqueue)", "|add|enqueue|edit)", 1)
	source = strings.Replace(source, "  shutdown)", branch, 1)
	return source
}
