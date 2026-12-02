package events

import (
	"encoding/json"
	"time"

	pluginv1 "github.com/nimbus-all-cloud/emulator/sdk/plugin/v1"
)

// Event uses the public plugin/event envelope.
type Event = pluginv1.Event

type Webhook struct {
	ID                string   `json:"id"`
	Workspace         string   `json:"workspace,omitempty"`
	Name              string   `json:"name"`
	URL               string   `json:"url"`
	EventTypes        []string `json:"event_types"`
	Enabled           bool     `json:"enabled"`
	SigningConfigured bool     `json:"signing_configured"`
	CreatedAt         string   `json:"created_at"`
	UpdatedAt         string   `json:"updated_at"`
	secretEnv         string
}

type WebhookInput struct {
	Name       string   `json:"name"`
	URL        string   `json:"url"`
	SecretEnv  string   `json:"secret_env,omitempty"`
	EventTypes []string `json:"event_types,omitempty"`
	Enabled    *bool    `json:"enabled,omitempty"`
}

type WebhookPatch struct {
	Name       *string   `json:"name,omitempty"`
	URL        *string   `json:"url,omitempty"`
	SecretEnv  *string   `json:"secret_env,omitempty"`
	EventTypes *[]string `json:"event_types,omitempty"`
	Enabled    *bool     `json:"enabled,omitempty"`
}

type Delivery struct {
	ID             string `json:"id"`
	Workspace      string `json:"workspace,omitempty"`
	EventID        string `json:"event_id"`
	WebhookID      string `json:"webhook_id"`
	Status         string `json:"status"`
	Attempts       int    `json:"attempts"`
	NextAttemptAt  string `json:"next_attempt_at,omitempty"`
	ResponseStatus int    `json:"response_status,omitempty"`
	LastError      string `json:"last_error,omitempty"`
	CreatedAt      string `json:"created_at"`
	DeliveredAt    string `json:"delivered_at,omitempty"`
}

func eventData(value any) json.RawMessage {
	raw, _ := json.Marshal(value)
	if len(raw) == 0 {
		return json.RawMessage(`{}`)
	}
	return raw
}

func eventTime(value string) time.Time {
	parsed, _ := time.Parse(time.RFC3339Nano, value)
	return parsed
}
