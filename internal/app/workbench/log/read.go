package log

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/logrange"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
)

func Read(ctx context.Context, a commandinput.Values, registry func() predicate.Registry, client func() remotecommands.Client) (logrange.Range, error) {
	if strings.HasPrefix(a.TaskID, "remote:") {
		return readRemoteLogRange(ctx, a, client())
	}
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return logrange.Range{}, err
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry())
	if err != nil {
		return logrange.Range{}, err
	}
	limit := a.LogLimit
	if limit == 0 {
		limit = logrange.MaxBytes
	}
	if a.LogCursor != "" {
		offset, cursorErr := logrange.Offset(a.LogCursor)
		if cursorErr != nil {
			return logrange.Range{}, errors.Join(cursorErr, reader.Close())
		}
		if a.LogOffsetSet && a.LogOffset != offset {
			return logrange.Range{}, errors.Join(logrange.ErrCursor, reader.Close())
		}
		a.LogOffset = offset
	}
	observed, readErr := reader.ReadTaskLogRange(ctx, a.TaskID, a.LogStream, a.LogOffset, limit, a.LogCursor)
	return observed, errors.Join(readErr, reader.Close())
}

func readRemoteLogRange(ctx context.Context, a commandinput.Values, client remotecommands.Client) (logrange.Range, error) {
	report, err := client.Task(ctx, a.Root, remotecommands.TaskInput{Operation: "logs", TaskID: a.TaskID, Logs: remotecommands.LogInput{Stream: a.LogStream, Offset: a.LogOffset, Limit: a.LogLimit, Cursor: a.LogCursor, OffsetSet: a.LogOffsetSet}})
	if err != nil {
		return logrange.Range{}, err
	}
	if report.Logs == nil || report.Logs.Range == nil || report.Logs.DataBase64 == nil {
		return logrange.Range{}, remoteprotocol.ErrProtocol
	}
	data, err := base64.StdEncoding.DecodeString(*report.Logs.DataBase64)
	if err != nil {
		return logrange.Range{}, err
	}
	info := report.Logs.Range
	return logrange.Range{Stream: info.Stream, Offset: info.Offset, Length: info.Length, ObservedSize: info.ObservedSize, Sealed: info.Sealed, WholeSHA256: info.WholeSHA256, RangeSHA256: info.RangeSHA256, Cursor: info.Cursor, Data: data}, nil
}
