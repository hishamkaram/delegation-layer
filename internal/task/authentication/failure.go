package authentication

import (
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
)

// ProviderSignInFailureDiagnostic is sanitized interpreter evidence, never
// provider text or a request to change Delegate's configuration.
func ProviderSignInFailureDiagnostic() outputdiagnostic.OutputDiagnostic {
	return outputdiagnostic.OutputDiagnostic{Code: "provider_authentication_failed", Message: "Provider reported an authentication failure. Run the native provider login before starting another task."}
}

// ProviderAuthenticationFailureDiagnostic is the same failure read from the
// error field of a Claude assistant event.
func ProviderAuthenticationFailureDiagnostic() outputdiagnostic.OutputDiagnostic {
	diagnostic := ProviderSignInFailureDiagnostic()
	diagnostic.Field = "assistant.error"
	return diagnostic
}

// HasProviderAuthenticationFailure accepts only the canonical diagnostics
// rather than inferring authentication from an error string or a code alone.
func HasProviderAuthenticationFailure(diagnostics []outputdiagnostic.OutputDiagnostic) bool {
	for _, expected := range []outputdiagnostic.OutputDiagnostic{ProviderAuthenticationFailureDiagnostic(), ProviderSignInFailureDiagnostic()} {
		for _, diagnostic := range diagnostics {
			if diagnostic.Code == expected.Code && diagnostic.Message == expected.Message && diagnostic.Field == expected.Field && outputdiagnostic.ValidateOutputDiagnostic(diagnostic) == nil {
				return true
			}
		}
	}
	return false
}
