package startup

type ProducerKind string

const (
	ProducerOutside  ProducerKind = "outside"
	ProducerResident ProducerKind = "resident"
)

// RequiresOutsideProducer identifies births that cannot inherit resident provenance.
func (o InitialOperation) RequiresOutsideProducer() bool {
	return o.Kind == InitialRuntimeRestart || o.Kind == InitialUpgradePreflight
}
