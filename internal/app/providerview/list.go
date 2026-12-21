package providerview

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
)

// Response is intentionally separate from the task control response:
// discovery has no task, admission, liveness, publication, supervisor, or
// filesystem fields.
type Response struct {
	SchemaVersion int                            `json:"schema_version"`
	Providers     []providercontract.Description `json:"providers"`
	Error         string                         `json:"error,omitempty"`
}

func Run(jsonOutput bool, stdout, stderr io.Writer, catalog commonprovider.Catalog) int {
	response := Response{SchemaVersion: commandoutput.SchemaVersion, Providers: catalog.Descriptions()}
	if jsonOutput {
		data, err := encodeProviderResponse(response)
		if err != nil {
			return commandoutput.ProviderError(stderr, err)
		}
		if len(data) > commandoutput.MaxJSONResponseBytes {
			return commandoutput.ProviderError(stderr, commandoutput.ErrJSONResponseTooLarge)
		}
		if err = commandoutput.WriteAll(stdout, data); err != nil {
			return 1
		}
		return 0
	}
	if err := writeProviderHuman(stdout, response); err != nil {
		return 1
	}
	return 0
}

func encodeProviderResponse(response Response) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(response); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func writeProviderHuman(w io.Writer, response Response) error {
	var output strings.Builder
	for _, description := range response.Providers {
		fmt.Fprintf(&output, "provider=%s options=%s\n", description.ID, strings.Join(description.SupportedOptions, ","))
	}
	return commandoutput.WriteAll(w, []byte(output.String()))
}
