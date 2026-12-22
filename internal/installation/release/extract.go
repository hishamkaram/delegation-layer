package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"
)

func releaseParent(parent string) (os.FileInfo, error) {
	if !filepath.IsAbs(parent) || filepath.Clean(parent) != parent {
		return nil, errors.New("expected an absolute release directory")
	}
	info, err := os.Lstat(parent)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("expected a private release directory")
	}
	return info, nil
}

func install(ctx context.Context, parent, name string, data []byte) (dir string, resultErr error) {
	info, err := releaseParent(parent)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return "", err
	}
	defer func() { resultErr = errors.Join(resultErr, diagnostic.ArchiveCleanup.Wrap(root.Close())) }()
	if err = checkDirectory(root, ".", info); err != nil {
		return "", err
	}
	if err = root.Mkdir(name, 0o700); err != nil {
		return "", err
	}
	created, err := root.Lstat(name)
	if err != nil {
		return "", err
	}
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, diagnostic.ArchiveCleanup.Wrap(removeCreated(root, name, created)))
		}
	}()
	target, err := root.OpenRoot(name)
	if err != nil {
		return "", diagnostic.Storage(diagnostic.ArchiveTarget, err)
	}
	defer func() { resultErr = errors.Join(resultErr, diagnostic.ArchiveCleanup.Wrap(target.Close())) }()
	if err = checkDirectory(target, ".", created); err != nil {
		return "", diagnostic.Storage(diagnostic.ArchiveTarget, err)
	}
	if err = unpack(ctx, target, data); err != nil {
		return "", diagnostic.Storage(diagnostic.ArchiveExtract, fmt.Errorf("extract Delegate release: %w", err))
	}
	if err = syncRelease(ctx, target, root); err != nil {
		return "", err
	}
	current, err := os.Lstat(parent)
	if err != nil || !os.SameFile(info, current) {
		return "", diagnostic.ArchiveTarget.Wrap(errors.Join(errors.New("release parent changed during preparation"), err))
	}
	if err := checkDirectory(root, name, created); err != nil {
		return "", diagnostic.ArchiveTarget.Wrap(err)
	}
	return filepath.Join(parent, name), nil
}

func removeCreated(parent *os.Root, name string, expected os.FileInfo) error {
	if err := checkDirectory(parent, name, expected); err != nil {
		return err
	}
	return parent.RemoveAll(name)
}

func checkDirectory(root *os.Root, name string, expected os.FileInfo) error {
	actual, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !actual.IsDir() || !os.SameFile(actual, expected) {
		return errors.New("release directory changed during preparation")
	}
	return nil
}

func syncRelease(ctx context.Context, target, root *os.Root) error {
	syncErr := errors.Join(syncDirectory(target), syncDirectory(root))
	return errors.Join(diagnostic.Storage(diagnostic.ArchiveSync, syncErr), diagnostic.Interrupted(ctx.Err()))
}

func syncDirectory(root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(diskbarrier.BarrierFile(dir), dir.Close())
}

func unpack(ctx context.Context, target *os.Root, data []byte) (resultErr error) {
	compressed := bytes.NewReader(data)
	stream, openErr := gzip.NewReader(compressed)
	if openErr != nil {
		return diagnostic.ArchiveGzip.Wrap(openErr)
	}
	defer func() { resultErr = errors.Join(resultErr, stream.Close()) }()
	stream.Multistream(false)
	remaining := map[string]bool{"delegate": true, "delegate-run": true, "pueue": true, "pueued": true}
	// Allow one MiB for archive metadata and padding in addition to the roles.
	limited := &io.LimitedReader{R: stream, N: int64(len(remaining))*maxBinary + (1 << 20)}
	reader := tar.NewReader(limited)
	for {
		if err := ctx.Err(); err != nil {
			return diagnostic.Interrupted(err)
		}
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return diagnostic.ArchiveTar.Wrap(err)
		}
		if !remaining[header.Name] || header.Typeflag != tar.TypeReg ||
			header.Mode&0o100 == 0 || header.Size < 1 || header.Size > maxBinary {
			return diagnostic.ArchiveEntry.Wrap(errors.New("unexpected, duplicate or invalid executable in release archive"))
		}
		if err := writeRole(target, header.Name, reader); err != nil {
			return fmt.Errorf("install %s: %w", header.Name, err)
		}
		delete(remaining, header.Name)
	}
	if len(remaining) != 0 {
		return diagnostic.ArchiveIncomplete.Wrap(errors.New("incomplete release archive, expected delegate, delegate-run, pueue and pueued"))
	}
	// tar can stop before gzip's integrity trailer. Consume padding, checking
	// the trailer and rejecting appended archives and non-padding content.
	return diagnostic.ArchiveTrailer.Wrap(checkTrailer(limited, compressed))
}

func checkTrailer(limited *io.LimitedReader, compressed *bytes.Reader) error {
	padding, err := io.ReadAll(io.LimitReader(limited, (1<<20)+1))
	if err != nil {
		return err
	}
	if limited.N == 0 || len(padding) > 1<<20 || len(bytes.Trim(padding, "\x00")) != 0 || compressed.Len() != 0 {
		return errors.New("unexpected data after release archive")
	}
	return nil
}

func writeRole(target *os.Root, name string, reader io.Reader) error {
	file, err := target.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, reader)
	if err == nil {
		err = diskbarrier.BarrierFile(file)
	}
	return errors.Join(err, file.Close())
}
