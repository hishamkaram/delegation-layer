package publication

import (
	"errors"
	"os"
	"path"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/barrier"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/opened"
)

// Publisher owns the namespace barriers for publication and replay.
type Publisher struct {
	SyncDirectory func(*os.Root, string) error
}

func New() Publisher {
	return Publisher{SyncDirectory: barrier.Directory}
}

// Link publishes a verified file under the caller's journal transaction.
func (p Publisher) Link(root *os.Root, partial, final string) error {
	if err := root.Link(partial, final); err != nil {
		return err
	}
	return p.finish(root, partial, final, true)
}

// Recover revalidates the visible winner, including any remaining alias,
// before repairing the same directory barriers as a new publication.
func (p Publisher) Recover(root *os.Root, partial, final string, verify func(*os.File) error) error {
	file, linked, err := opened.OpenPublished(root, final, partial)
	if err != nil {
		return err
	}
	if err = errors.Join(verify(file), file.Close()); err != nil {
		return err
	}
	return p.finish(root, partial, final, linked)
}

func (p Publisher) finish(root *os.Root, partial, final string, linked bool) error {
	// Parents are implicit on the wire and may have been created by an
	// interrupted attempt. Prove each entry from the leaf back to the root.
	for parent := path.Dir(final); ; parent = path.Dir(parent) {
		if err := p.SyncDirectory(root, parent); err != nil {
			return err
		}
		if parent == "." {
			break
		}
	}
	if !linked {
		return nil
	}
	if err := root.Remove(partial); err != nil {
		return err
	}
	return p.SyncDirectory(root, ".")
}
