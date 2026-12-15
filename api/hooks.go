package api

import "time"

// Loopback admin routes for server-side event hooks. Each route requires a
// loopback peer and HeaderAdminToken; none writes hook definition files.
const (
	ServerHooksRoute          = "/api/v1/server/hooks"
	ServerHookDeliveriesRoute = "/api/v1/server/hooks/deliveries"
	ServerHookRetryRoute      = "/api/v1/server/hooks/retry"
	ServerHookReloadRoute     = "/api/v1/server/hooks/reload"
)

// ServerHookSummary describes one server-side hook definition along with its
// current cursor and delivery counts. It never carries secrets, signing keys,
// or expanded environment templates.
type ServerHookSummary struct {
	Name           string    `json:"name"`
	DisplayName    string    `json:"display_name,omitempty"`
	Path           string    `json:"path"`
	Mode           string    `json:"mode,omitempty"`
	Enabled        bool      `json:"enabled"`
	Active         bool      `json:"active"`
	Error          string    `json:"error,omitempty"`
	Events         []string  `json:"events,omitempty"`
	Projects       []string  `json:"projects,omitempty"`
	Concurrency    int       `json:"concurrency,omitzero"`
	MaxHop         int       `json:"max_hop,omitzero"`
	IgnoreSelf     bool      `json:"ignore_self"`
	Epoch          string    `json:"epoch,omitempty"`
	LastSeq        uint64    `json:"last_seq"`
	Lag            uint64    `json:"lag"`
	ResetCount     uint64    `json:"reset_count"`
	LastResetAt    time.Time `json:"last_reset_at,omitzero"`
	PendingCount   int64     `json:"pending_count"`
	RetryWaitCount int64     `json:"retry_wait_count"`
	DeadCount      int64     `json:"dead_count"`
}

// ServerHookList is GET /api/v1/server/hooks.
type ServerHookList struct {
	Hooks   []ServerHookSummary `json:"hooks"`
	HeadSeq uint64              `json:"head_seq"`
	Epoch   string              `json:"epoch,omitempty"`
}

// ServerHookDelivery describes one persisted hook delivery row. It never
// carries secrets, signing keys, or expanded request headers.
type ServerHookDelivery struct {
	ID             int64     `json:"id"`
	ServerKey      string    `json:"server_key"`
	HookName       string    `json:"hook_name"`
	EventID        string    `json:"event_id"`
	Seq            uint64    `json:"seq"`
	EventType      string    `json:"event_type"`
	ProjectID      string    `json:"project_id,omitempty"`
	Status         string    `json:"status"`
	Attempts       int       `json:"attempts"`
	MaxAttempts    int       `json:"max_attempts"`
	NextAttemptAt  time.Time `json:"next_attempt_at,omitzero"`
	LastStatusCode int       `json:"last_status_code,omitzero"`
	LastError      string    `json:"last_error,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// ServerHookDeliveryPage is GET /api/v1/server/hooks/deliveries.
type ServerHookDeliveryPage struct {
	Deliveries   []ServerHookDelivery `json:"deliveries"`
	HasMore      bool                 `json:"has_more,omitzero"`
	NextBeforeID int64                `json:"next_before_id,omitzero"`
}

// ServerHookRetryRequest is POST /api/v1/server/hooks/retry.
type ServerHookRetryRequest struct {
	DeliveryIDs []int64 `json:"delivery_ids,omitempty"`
	HookName    string  `json:"hook_name,omitempty"`
	Dead        bool    `json:"dead,omitzero"`
}

// ServerHookRetryResult answers POST /api/v1/server/hooks/retry.
type ServerHookRetryResult struct {
	Requeued    int     `json:"requeued"`
	DeliveryIDs []int64 `json:"delivery_ids"`
}

// ServerHookReloadResult answers POST /api/v1/server/hooks/reload.
type ServerHookReloadResult struct {
	Loaded int                 `json:"loaded"`
	Failed int                 `json:"failed"`
	Hooks  []ServerHookSummary `json:"hooks"`
}
