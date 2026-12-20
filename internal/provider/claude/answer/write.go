package answer

import (
	"errors"
	"fmt"
	"io"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
)

func Write(out io.Writer, data []byte) error {
	if out == nil {
		return errors.New("nil Claude answer sink")
	}
	for len(data) > 0 {
		chunk := data
		if len(chunk) > clcontract.AnswerChunkBytes {
			chunk = chunk[:clcontract.AnswerChunkBytes]
		}
		n, err := out.Write(chunk)
		if n < 0 || n > len(chunk) {
			return fmt.Errorf("answer writer returned invalid byte count %d", n)
		}
		if n > 0 {
			data = data[n:]
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}
