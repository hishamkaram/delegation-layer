package authrecord

import (
	"encoding/json"
	"time"
)

type File struct {
	Mode   string  `json:"auth_mode"`
	APIKey *string `json:"OPENAI_API_KEY"`
	Tokens struct {
		ID        string `json:"id_token"`
		Access    string `json:"access_token"`
		Refresh   string `json:"refresh_token"`
		AccountID string `json:"account_id"`
	} `json:"tokens"`
	LastRefresh   time.Time       `json:"last_refresh"`
	Agent         json.RawMessage `json:"agent_identity"`
	PersonalToken json.RawMessage `json:"personal_access_token"`
	BedrockKey    json.RawMessage `json:"bedrock_api_key"`
	BedrockKeys   json.RawMessage `json:"bedrock_access_keys"`
}
