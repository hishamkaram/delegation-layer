package diagnosis

import (
	"encoding/json"
	"strings"
)

// ModelAuthFailure recognizes explicit authentication failures while avoiding
// generic permission-denied wording, which may describe a model or workspace
// policy rather than missing credentials.
func ModelAuthFailure(stdout, stderr []byte) bool {
	text := strings.ToLower(string(stdout) + "\n" + string(stderr))
	for _, marker := range []string{
		"authentication required", "authentication failed", "not authenticated",
		"login required", "please log in", "please login", "unauthenticated",
		"invalid api key", "missing api key", "api key required", "no api key",
		"credentials not found", "no credentials", "oauth token expired",
		"token expired", "unauthorized", "401 unauthorized", "403 forbidden",
		"http 401", "http 403", "status code 401", "status code 403",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return modelAuthStatusCode(stdout) || modelAuthStatusCode(stderr)
}

func modelAuthStatusCode(data []byte) bool {
	if modelAuthStatusValue(data) {
		return true
	}
	for _, line := range strings.Split(string(data), "\n") {
		if modelAuthStatusValue([]byte(line)) {
			return true
		}
	}
	return false
}

func modelAuthStatusValue(data []byte) bool {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return false
	}
	return modelAuthStatusNode(value)
}

func modelAuthStatusNode(value any) bool {
	switch node := value.(type) {
	case map[string]any:
		return modelAuthStatusMap(node)
	case []any:
		return modelAuthStatusSlice(node)
	}
	return false
}

func modelAuthStatusMap(node map[string]any) bool {
	for key, child := range node {
		if modelAuthStatusKey(key) && modelAuthStatusNumber(child) {
			return true
		}
		if modelAuthStatusNode(child) {
			return true
		}
	}
	return false
}

func modelAuthStatusSlice(node []any) bool {
	for _, child := range node {
		if modelAuthStatusNode(child) {
			return true
		}
	}
	return false
}

func modelAuthStatusKey(key string) bool {
	switch normalizedKey := strings.ToLower(strings.ReplaceAll(key, "-", "_")); normalizedKey {
	case "code", "status", "status_code", "statuscode", "http_status", "httpstatus", "error_code", "errorcode":
		return true
	default:
		return false
	}
}

func modelAuthStatusNumber(value any) bool {
	switch number := value.(type) {
	case float64:
		return number == 401 || number == 403
	case string:
		value := strings.TrimSpace(number)
		return value == "401" || value == "403"
	default:
		return false
	}
}

// ModelInterfaceUnavailable recognizes explicit CLI capability failures. A
// generic native nonzero exit is retained as failed so callers can distinguish
// a transient/provider failure from a command that cannot expose discovery.
func ModelInterfaceUnavailable(stdout, stderr []byte) bool {
	text := strings.ToLower(string(stdout) + "\n" + string(stderr))
	for _, marker := range []string{
		"unknown command", "no such command", "invalid subcommand",
		"unknown option", "unknown flag", "unrecognized option",
		"unsupported option", "option is not supported", "not supported",
		"command not found",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}
