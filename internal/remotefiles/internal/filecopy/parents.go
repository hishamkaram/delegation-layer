package filecopy

import (
	"os"
	"path"

	"github.com/hishamkaram/delegation-layer/internal/filepaths"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/opened"
)

func MkdirParents(root *os.Root, name string) error {
	if err := filepaths.ValidatePath(name); err != nil {
		return err
	}
	parent := path.Dir(name)
	if parent != "." {
		if err := root.MkdirAll(parent, 0o700); err != nil {
			return err
		}
	}
	return opened.ValidateParents(root, name, nil)
}
