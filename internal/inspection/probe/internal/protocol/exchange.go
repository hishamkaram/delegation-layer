package protocol

import (
	"bufio"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/inspection/probe/internal/probefault"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"
)

func Run(exchange providermodels.ModelExchange, output io.Reader, input io.Writer) (resultErr error) {
	defer func() {
		if recover() != nil {
			resultErr = probefault.ErrNative
		}
	}()
	messages, err := exchange.Start()
	if err != nil {
		return probefault.ErrNative
	}
	if err = writeModelMessages(input, messages); err != nil {
		return err
	}
	scanner := bufio.NewScanner(output)
	scanner.Buffer(make([]byte, 4096), int(providerinspection.MaxInspectionOutput))
	for scanner.Scan() {
		replies, done, acceptErr := exchange.Accept(scanner.Bytes())
		if acceptErr != nil {
			return probefault.ErrNative
		}
		if err = writeModelMessages(input, replies); err != nil {
			return err
		}
		if done {
			return nil
		}
	}
	return scanner.Err()
}

func writeModelMessages(writer io.Writer, messages [][]byte) error {
	for _, message := range messages {
		if len(message) > int(providerinspection.MaxInspectionOutput) {
			return probefault.ErrNative
		}
		line := append(append([]byte(nil), message...), '\n')
		if n, err := writer.Write(line); err != nil || n != len(line) {
			return probefault.ErrNative
		}
	}
	return nil
}

func New(factory func() providermodels.ModelExchange) (exchange providermodels.ModelExchange, err error) {
	defer func() {
		if recover() != nil {
			exchange = nil
			err = probefault.ErrNative
		}
	}()
	if factory == nil {
		return nil, nil
	}
	exchange = factory()
	if exchange == nil {
		return nil, probefault.ErrNative
	}
	return exchange, nil
}
