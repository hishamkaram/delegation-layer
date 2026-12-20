package drain

import (
	"errors"
	"fmt"
	"io"
)

const readChunkSize = 32 * 1024

func Consume(reader io.Reader, onChunk func([]byte), finish func()) error {
	if reader == nil {
		return errors.New("nil fixture stream reader")
	}
	buf := make([]byte, readChunkSize)
	noProgress := 0
	for {
		n, err := reader.Read(buf)
		if n < 0 || n > len(buf) {
			return fmt.Errorf("fixture reader returned invalid byte count %d", n)
		}
		if n > 0 {
			noProgress = 0
			onChunk(buf[:n])
		} else if err == nil {
			noProgress++
			if noProgress == 100 {
				return io.ErrNoProgress
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				finish()
				return nil
			}
			return err
		}
	}
}
