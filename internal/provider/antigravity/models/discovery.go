package models

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"strings"

	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"
	providerdiagnosis "github.com/hishamkaram/delegation-layer/internal/provider/models/diagnosis"
	providereffort "github.com/hishamkaram/delegation-layer/internal/provider/models/effort"
)

const modelDiscoverySource = "agy models"

// ModelDiscovery describes agy's observed tab-separated model listing. The
// first field is the exact native model slug; agy may encode effort variants
// in that slug and they must remain unchanged.
func ModelDiscovery() providermodels.ModelDiscoveryDefinition {
	return providermodels.ModelDiscoveryDefinition{
		Arguments:  []string{"models"},
		Source:     modelDiscoverySource,
		Capability: providercontract.RuntimeCapability{HelpArgs: []string{"models"}},
		Project:    projectModels,
	}
}

func projectModels(stdout, stderr, help []byte, success bool) (providermodels.ModelCatalog, error) {
	efforts, effortsListed := providereffort.ParseListedModelEfforts(help, "--effort")
	if !success {
		if providerdiagnosis.ModelAuthFailure(stdout, stderr) {
			return providermodels.Finish(providermodels.NewCatalog(modelDiscoverySource, "blocked", "authentication_unavailable", efforts, effortsListed))
		}
		status, reason := "failed", "native_command_failed"
		if providerdiagnosis.ModelInterfaceUnavailable(stdout, stderr) {
			status, reason = "unavailable", "interface_unavailable"
		}
		return providermodels.Finish(providermodels.NewCatalog(modelDiscoverySource, status, reason, efforts, effortsListed))
	}
	models, err := parseModelsTSV(stdout)
	if err != nil {
		if len(models) == 0 && providerdiagnosis.ModelAuthFailure(stdout, stderr) {
			return providermodels.Finish(providermodels.NewCatalog(modelDiscoverySource, "blocked", "authentication_unavailable", efforts, effortsListed))
		}
		return providermodels.ModelCatalog{}, err
	}
	if len(models) == 0 {
		if providerdiagnosis.ModelAuthFailure(stdout, stderr) {
			return providermodels.Finish(providermodels.NewCatalog(modelDiscoverySource, "blocked", "authentication_unavailable", efforts, effortsListed))
		}
		return providermodels.Finish(providermodels.NewCatalog(modelDiscoverySource, "unavailable", "models_unavailable", efforts, effortsListed))
	}
	catalog := providermodels.NewCatalog(modelDiscoverySource, "available", "ok", efforts, effortsListed)
	catalog.Complete = true
	catalog.Models = models
	return providermodels.Finish(catalog)
}

func parseModelsTSV(data []byte) ([]providermodels.ModelInfo, error) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 4096), int(providerinspection.MaxInspectionOutput))
	models := make([]providermodels.ModelInfo, 0)
	seen := make(map[string]struct{})
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if strings.TrimSpace(line) == "" || line == "Fetching available models..." {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) != 2 {
			return models, fmt.Errorf("agy models line %d is not id<TAB>name", lineNumber)
		}
		id := strings.TrimSpace(fields[0])
		if id == "" {
			return models, fmt.Errorf("agy models line %d has an empty id", lineNumber)
		}
		if _, exists := seen[id]; exists {
			return models, fmt.Errorf("agy models line %d repeats id %q", lineNumber, id)
		}
		seen[id] = struct{}{}
		models = append(models, providermodels.ModelInfo{ID: id, Name: strings.TrimSpace(fields[1])})
		if len(models) > 4096 {
			return models, errors.New("agy models listing exceeds model bound")
		}
	}
	if err := scanner.Err(); err != nil {
		return models, fmt.Errorf("read agy models listing: %w", err)
	}
	return models, nil
}
