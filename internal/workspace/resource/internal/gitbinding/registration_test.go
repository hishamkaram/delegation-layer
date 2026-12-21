package gitbinding_test

import (
	"testing"

	wresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/capturefixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/gitfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
)

func TestResourceSourceCheckoutRegistrationAndCapture(t *testing.T) {
	_, resource, _ := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	source := gitfixture.Source(t)
	gitfixture.RecordSource(t, resource, source)
	checkout := gitfixture.RecordCheckout(t, resource, source)
	gitfixture.RecordRegistration(t, resource, source, checkout)
	capturefixture.Record(t, resource, source)
}
