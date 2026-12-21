package restorestream

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func ReadConfig(ctx context.Context, input io.Reader) ([]byte, error) {
	return boundedio.ReadBounded(privateRestoreReader{ctx, &privateRestoreInputReader{reader: input}}, protocol.MaxControlBytes)
}

type privateRestoreReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r privateRestoreReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.reader.Read(buffer)
	if contextErr := r.ctx.Err(); contextErr != nil {
		return n, errors.Join(err, contextErr)
	}
	return n, err
}

func Parse(ctx context.Context, input io.Reader, compressed bool, version string) (snapshot queuestatus.QueueSnapshot, resultErr error) {
	source := &privateRestoreInputReader{reader: input}
	var closeErr error
	defer func() {
		operational := errors.Join(source.fault, ctx.Err())
		if operational == nil {
			resultErr = Fault(protocol.ErrPrivateRestoreCorrupt, resultErr)
		}
		resultErr = errors.Join(resultErr, operational, closeErr)
		if resultErr != nil {
			snapshot = queuestatus.QueueSnapshot{}
		}
	}()
	reader := privateRestoreReader{ctx, source}
	if !compressed {
		return queuestatus.ParseQueueSnapshotStream(reader, version)
	}
	buffered := bufio.NewReader(reader)
	decoder, err := gzip.NewReader(buffered)
	if err != nil {
		return queuestatus.QueueSnapshot{}, err
	}
	defer func() { closeErr = decoder.Close() }()
	decoder.Multistream(false)
	snapshot, err = queuestatus.ParseQueueSnapshotStream(privateRestoreReader{ctx, decoder}, version)
	if err != nil {
		return queuestatus.QueueSnapshot{}, err
	}
	if err = ctx.Err(); err != nil {
		return queuestatus.QueueSnapshot{}, err
	}
	_, err = buffered.ReadByte()
	if !prooferr.AllErrorCauses(err, privateRestoreEOF) {
		return queuestatus.QueueSnapshot{}, errors.Join(protocol.ErrUnknown, err)
	}
	return snapshot, ctx.Err()
}

func privateRestoreEOF(err error) bool { return errors.Is(err, io.EOF) }
