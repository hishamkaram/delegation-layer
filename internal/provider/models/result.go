package models

// NewCatalog initializes a discovery result without inventing unreported effort choices.
func NewCatalog(source, status, reason string, efforts []string, listed bool) ModelCatalog {
	catalog := ModelCatalog{
		Status:     status,
		ReasonCode: reason,
		Source:     source,
		Models:     []ModelInfo{},
	}
	if listed {
		catalog.Efforts = efforts
	}
	return catalog
}

// Finish validates a projected catalog before returning it to discovery.
func Finish(catalog ModelCatalog) (ModelCatalog, error) {
	if err := ValidateModelCatalog(catalog); err != nil {
		return ModelCatalog{}, err
	}
	return catalog, nil
}
