package description

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/transferfault"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/opened"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/stream"
)

func Describe(ctx context.Context, root *os.Root, name string, remaining int64, mark transferfault.Marker) (entry manifest.Entry, resultErr error) {
	f, err := opened.OpenMarked(root, name, mark)
	if err != nil {
		return entry, err
	}
	defer func() { resultErr = errors.Join(resultErr, transferfault.CaptureIO(mark.Apply(f.Close()))) }()
	return DescribeOpened(ctx, f, name, remaining, mark)
}

// DescribeOpened borrows a descriptor verified by the selection or recovery owner.
func DescribeOpened(ctx context.Context, f *os.File, name string, remaining int64, mark transferfault.Marker) (manifest.Entry, error) {
	var entry manifest.Entry
	info, err := f.Stat()
	if err != nil {
		return entry, mark.Apply(err)
	}
	if info.Size() > manifest.MaxFileBytes {
		return entry, transferfault.InvalidSource("too_large", fmt.Errorf("file %q exceeds %d bytes", name, manifest.MaxFileBytes))
	}
	if info.Size() > remaining {
		return entry, transferfault.InvalidSource("aggregate_byte_limit", fmt.Errorf("file %q exceeds remaining capture bytes", name))
	}
	digest := sha256.New()
	count, err := stream.Copy(ctx, digest, io.LimitReader(f, min(manifest.MaxFileBytes, remaining)+1))
	if err != nil {
		return entry, mark.Apply(err)
	}
	if count > manifest.MaxFileBytes {
		return entry, transferfault.InvalidSource("too_large", fmt.Errorf("file %q grew beyond file limit", name))
	}
	if count > remaining {
		return entry, transferfault.InvalidSource("aggregate_byte_limit", fmt.Errorf("file %q grew beyond remaining capture bytes", name))
	}
	if count != info.Size() {
		return entry, transferfault.InvalidSource("changed", fmt.Errorf("file changed while reading %q", name))
	}
	final, err := f.Stat()
	if err != nil {
		return entry, mark.Apply(err)
	}
	if final.Size() != info.Size() || final.ModTime() != info.ModTime() {
		return entry, transferfault.InvalidSource("changed", fmt.Errorf("file changed while reading %q", name))
	}
	return manifest.Entry{Path: name, Size: count, SHA256: hex.EncodeToString(digest.Sum(nil)), Executable: info.Mode().Perm()&0o111 != 0}, nil
}
