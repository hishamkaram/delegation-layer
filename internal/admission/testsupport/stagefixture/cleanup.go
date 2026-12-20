package stagefixture

// DiscardStageCleanup is the test-only stage cleanup reporter for admission
// fixtures that do not assert on stage cleanup. Production wiring supplies a
// diagnostic sink instead.
func DiscardStageCleanup(error) {}
