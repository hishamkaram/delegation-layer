package fetch

import (
	"context"
	"errors"
	"io"
	"net/http"

	projected "github.com/hishamkaram/delegation-layer/internal/inspection/contract/projection"

	"github.com/hishamkaram/delegation-layer/internal/inspection/probe/internal/budget"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
)

func Get(ctx context.Context, definition *providerinspection.HTTPInspectionDefinition, authorization string, transport http.RoundTripper) (body []byte, status int, resultErr error) {
	var response *http.Response
	keepBody := false
	defer func() {
		if response != nil && response.Body != nil {
			if closeErr := closeProjectionBody(response.Body); closeErr != nil && resultErr == nil {
				resultErr = projected.ErrProjectionHTTP
			}
		}
		clearProjectionResponse(response)
		if !keepBody {
			clear(body)
		}
	}()
	defer clearFixedHeaders(definition.Headers)

	request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, definition.URL, nil)
	if requestErr != nil {
		return nil, 0, projected.ErrProjectionHTTP
	}
	for name, value := range definition.Headers {
		request.Header.Set(name, value)
	}
	request.Header.Set("Authorization", authorization)
	defer func() {
		// Header values are immutable strings; dropping the request references
		// prevents this operation from retaining them after the GET completes.
		clearHeaderMap(request.Header)
		request.Header = nil
		request.URL = nil
		request.Body = nil
		request.GetBody = nil
		clearFixedHeaders(definition.Headers)
		authorization = ""
	}()

	client := newProjectionHTTPClient(transport)
	defer client.CloseIdleConnections()
	var doErr error
	response, doErr = doProjectionHTTP(client, request)
	if doErr != nil {
		closeProjectionResponse(response)
		if ctxErr := budget.Err(ctx); ctxErr != nil {
			return nil, 0, ctxErr
		}
		return nil, 0, projected.ErrProjectionHTTP
	}
	if response == nil {
		return nil, 0, projected.ErrProjectionHTTP
	}
	if response.StatusCode >= http.StatusMultipleChoices && response.StatusCode < http.StatusBadRequest || response.Body == nil {
		closeProjectionResponse(response)
		return nil, 0, projected.ErrProjectionHTTP
	}
	body, readErr := readProjectionResponse(ctx, response)
	if readErr != nil {
		return nil, 0, readErr
	}
	keepBody = true
	return body, response.StatusCode, nil
}

func readProjectionResponse(ctx context.Context, response *http.Response) ([]byte, error) {
	body, readErr := readProjectionBody(response.Body, providerinspection.MaxInspectionOutput)
	closeErr := closeProjectionBody(response.Body)
	response.Body = nil
	if errors.Is(readErr, projected.ErrProjectionResponseTooLarge) {
		clear(body)
		return nil, projected.ErrProjectionResponseTooLarge
	}
	if readErr != nil || closeErr != nil {
		clear(body)
		if ctxErr := budget.Err(ctx); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, projected.ErrProjectionHTTP
	}
	if ctxErr := budget.Err(ctx); ctxErr != nil {
		clear(body)
		return nil, ctxErr
	}
	return body, nil
}

func readProjectionBody(reader io.Reader, maximum int64) (data []byte, resultErr error) {
	if reader == nil || maximum <= 0 {
		return nil, projected.ErrProjectionHTTP
	}
	chunk := make([]byte, 32*1024)
	defer clear(chunk)
	data = make([]byte, 0, int(maximum))
	noProgress := 0
	for {
		n, readErr := reader.Read(chunk)
		if n < 0 || n > len(chunk) {
			clear(data)
			return nil, projected.ErrProjectionHTTP
		}
		if n > 0 {
			noProgress = 0
			if int64(len(data))+int64(n) > maximum {
				clear(data)
				return nil, projected.ErrProjectionResponseTooLarge
			}
			data = append(data, chunk[:n]...)
		}
		if errors.Is(readErr, io.EOF) {
			return data, nil
		}
		if readErr != nil {
			clear(data)
			return nil, projected.ErrProjectionHTTP
		}
		if n == 0 {
			noProgress++
			if noProgress >= 100 {
				clear(data)
				return nil, projected.ErrProjectionHTTP
			}
		}
	}
}
