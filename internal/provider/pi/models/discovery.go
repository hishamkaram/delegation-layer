package models

import (
	"bufio"
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"
	providerdiagnosis "github.com/hishamkaram/delegation-layer/internal/provider/models/diagnosis"
	providereffort "github.com/hishamkaram/delegation-layer/internal/provider/models/effort"
)

const modelDiscoverySource = "pi --list-models"

// ModelDiscovery describes Pi's six-column model table and native empty listing.
// Pi emits no protocol exchange, so the shared runner closes stdin.
func ModelDiscovery() providermodels.ModelDiscoveryDefinition {
	return providermodels.ModelDiscoveryDefinition{
		Arguments:  []string{"--list-models"},
		Source:     modelDiscoverySource,
		Capability: providercontract.RuntimeCapability{RequiredFlags: []string{"--list-models"}},
		Project:    projectModels,
	}
}

func projectModels(stdout, stderr, help []byte, success bool) (providermodels.ModelCatalog, error) {
	efforts, effortsListed := providereffort.ParseListedModelEfforts(help, "--thinking")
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
	if isNativeEmptyModelListing(stdout) {
		return providermodels.Finish(providermodels.NewCatalog(modelDiscoverySource, "unavailable", "models_unavailable", efforts, effortsListed))
	}
	models, recognized, err := parseModelTable(stdout)
	if err != nil {
		if providerdiagnosis.ModelAuthFailure(stdout, stderr) {
			return providermodels.Finish(providermodels.NewCatalog(modelDiscoverySource, "blocked", "authentication_unavailable", efforts, effortsListed))
		}
		return providermodels.ModelCatalog{}, err
	}
	if len(models) == 0 {
		if providerdiagnosis.ModelAuthFailure(stdout, stderr) {
			return providermodels.Finish(providermodels.NewCatalog(modelDiscoverySource, "blocked", "authentication_unavailable", efforts, effortsListed))
		}
		reason := "models_unavailable"
		if !recognized {
			reason = "interface_unavailable"
		}
		return providermodels.Finish(providermodels.NewCatalog(modelDiscoverySource, "unavailable", reason, efforts, effortsListed))
	}
	catalog := providermodels.NewCatalog(modelDiscoverySource, "available", "ok", efforts, effortsListed)
	catalog.Complete = true
	catalog.Models = models
	return providermodels.Finish(catalog)
}

func isNativeEmptyModelListing(data []byte) bool {
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 4096), int(providerinspection.MaxInspectionOutput))
	if !scanner.Scan() || scanner.Text() != "No models available. Use /login to log into a provider via OAuth or API key. See:" {
		return false
	}
	if !scanner.Scan() {
		return false
	}
	providersDirectory, valid := modelDocumentationDirectory(scanner.Text(), "providers.md")
	if !valid || !scanner.Scan() {
		return false
	}
	modelsDirectory, valid := modelDocumentationDirectory(scanner.Text(), "models.md")
	return valid && modelsDirectory == providersDirectory && !scanner.Scan() && scanner.Err() == nil
}

func modelDocumentationDirectory(line, filename string) (string, bool) {
	document, indented := strings.CutPrefix(line, "  ")
	if !indented || !utf8.ValidString(document) || strings.IndexFunc(document, unicode.IsControl) >= 0 ||
		!path.IsAbs(document) || path.Clean(document) != document || path.Base(document) != filename {
		return "", false
	}
	directory := path.Dir(document)
	return directory, path.Base(directory) == "docs"
}

func parseModelTable(data []byte) ([]providermodels.ModelInfo, bool, error) {
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 4096), int(providerinspection.MaxInspectionOutput))
	models := make([]providermodels.ModelInfo, 0)
	seen := make(map[string]struct{})
	headerSeen := false
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := strings.TrimSpace(strings.TrimSuffix(scanner.Text(), "\r"))
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if !headerSeen {
			if strings.Join(fields, " ") != "provider model context max-out thinking images" {
				return models, false, fmt.Errorf("pi model listing line %d is not the known table header", lineNumber)
			}
			headerSeen = true
			continue
		}
		if len(fields) != 6 {
			return models, true, fmt.Errorf("pi model listing line %d does not have six columns", lineNumber)
		}
		provider, modelID := fields[0], fields[1]
		if provider == "" || modelID == "" {
			return models, true, fmt.Errorf("pi model listing line %d has an empty provider or model", lineNumber)
		}
		id := provider + "/" + modelID
		if _, exists := seen[id]; exists {
			return models, true, fmt.Errorf("pi model listing line %d repeats id %q", lineNumber, id)
		}
		seen[id] = struct{}{}
		models = append(models, providermodels.ModelInfo{ID: id})
		if len(models) > 4096 {
			return models, true, errors.New("pi model listing exceeds model bound")
		}
	}
	if err := scanner.Err(); err != nil {
		return models, headerSeen, fmt.Errorf("read Pi model listing: %w", err)
	}
	return models, headerSeen, nil
}
