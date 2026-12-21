package models

import (
	"errors"
	"fmt"
	"strings"

	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"
	providerdiagnosis "github.com/hishamkaram/delegation-layer/internal/provider/models/diagnosis"
)

const modelSource = "ccr model list"

func ModelDiscovery() providermodels.ModelDiscoveryDefinition {
	return providermodels.ModelDiscoveryDefinition{
		Arguments: []string{"model", "list"}, Source: modelSource,
		Capability: providercontract.RuntimeCapability{VersionArgs: []string{"version"}, HelpArgs: []string{"model", "list"}},
		Project:    projectModels,
	}
}

func projectModels(stdout, stderr, _ []byte, success bool) (providermodels.ModelCatalog, error) {
	catalog := providermodels.NewCatalog(modelSource, "unavailable", "models_unavailable", nil, false)
	if !success {
		catalog.Status, catalog.ReasonCode = "failed", "native_command_failed"
		if providerdiagnosis.ModelInterfaceUnavailable(stdout, stderr) {
			catalog.Status, catalog.ReasonCode = "unavailable", "interface_unavailable"
		}
		if providerdiagnosis.ModelAuthFailure(stdout, stderr) {
			catalog.Status, catalog.ReasonCode = "blocked", "authentication_unavailable"
		}
		return catalog, nil
	}
	models, err := parseModelList(stdout)
	if err != nil {
		return providermodels.ModelCatalog{}, err
	}
	catalog.Models = append(catalog.Models, models...)
	if len(catalog.Models) > 0 {
		catalog.Status, catalog.ReasonCode, catalog.Complete = "available", "ok", true
	}
	return providermodels.Finish(catalog)
}

func parseModelList(stdout []byte) ([]providermodels.ModelInfo, error) {
	if len(stdout) > int(providerinspection.MaxInspectionOutput) {
		return nil, errors.New("CCR model listing exceeds inspection limit")
	}
	if strings.TrimSpace(string(stdout)) == "No model aliases configured." {
		return nil, nil
	}
	models := make([]providermodels.ModelInfo, 0)
	for _, rawLine := range strings.Split(string(stdout), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 4 || strings.TrimSpace(fields[0]) == "" {
			return nil, fmt.Errorf("invalid CCR model row")
		}
		values := make(map[string]string, len(fields)-1)
		for _, field := range fields[1:] {
			key, value, ok := strings.Cut(field, "=")
			if !ok || strings.TrimSpace(key) == "" || strings.TrimSpace(value) == "" {
				return nil, fmt.Errorf("invalid CCR model row")
			}
			values[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
		provider, providerOK := values["provider"]
		providerModel, providerModelOK := values["model"]
		compatibility, compatibilityOK := values["compat"]
		if !providerOK || !providerModelOK || !compatibilityOK {
			return nil, fmt.Errorf("invalid CCR model row")
		}
		alias := strings.TrimSpace(fields[0])
		models = append(models, providermodels.ModelInfo{
			ID:   alias,
			Name: fmt.Sprintf("%s (%s/%s; %s)", alias, provider, providerModel, compatibility),
		})
	}
	if len(models) == 0 {
		return nil, errors.New("invalid CCR model listing")
	}
	return models, nil
}
