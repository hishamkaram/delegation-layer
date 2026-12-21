package recordcodec_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
)

func TestControlRecordSerializedBoundary(t *testing.T) {
	for _, escaped := range []bool{false, true} {
		t.Run(map[bool]string{false: "plain", true: "json-escaped"}[escaped], func(t *testing.T) {
			record := map[string]string{"value": ""}
			base, err := controlrecord.MarshalCanonical(record)
			testassert.Must(t, err)
			available := controlrecord.MaxControlRecordSize - len(base)
			if escaped {
				record["value"] = strings.Repeat("\"", available/2) + strings.Repeat("x", available%2)
			} else {
				record["value"] = strings.Repeat("x", available)
			}
			data, err := recordcodec.MarshalControl(record)
			testassert.Must(t, err)
			if len(data) != controlrecord.MaxControlRecordSize {
				t.Fatalf("incorrect exact boundary: %d", len(data))
			}
			read, err := boundedio.ReadControlRecord(bytes.NewReader(data))
			testassert.Must(t, err)
			if !bytes.Equal(data, read) {
				t.Fatal("writer and reader bounds differ")
			}
			record["value"] += "x"
			data, err = recordcodec.MarshalControl(record)
			if data != nil || !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
				t.Fatalf("one byte over limit accepted: length=%d err=%v", len(data), err)
			}
		})
	}
}
