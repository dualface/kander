package api

import (
	"regexp"
	"time"
)

const (
	HostsRoute         = "/api/v1/hosts"
	HostHeartbeatRoute = "/api/v1/hosts/heartbeat"
	StartOrdersRoute   = "/api/v1/projects/{project}/start-orders"
	StartOrderRoute    = StartOrdersRoute + "/{order}"
)

const HostOnlineWindow = 60 * time.Second

const HostHeartbeatMaxWait = 25 * time.Second

const StartOrderAcceptWindow = 120 * time.Second

const (
	MinStartOrderProtocol          = 1
	PrerequisiteStartOrderProtocol = 2
	HandoffStartOrderProtocol      = 3
	ScheduleOrderProtocol          = 4
	StartOrderProtocol             = 5
	FinishOrderProtocol            = 5
)

const (
	CodeHostNameConflict        = "host_name_conflict"
	CodeRemoteRequired          = "remote_required"
	CodeTaskNotTodo             = "task_not_todo"
	CodeHostUnknown             = "host_unknown"
	CodeHostOffline             = "host_offline"
	CodeHostUnsupported         = "host_unsupported"
	CodeHostProjectMissing      = "host_project_missing"
	CodeHostAgentUnavailable    = "host_agent_unavailable"
	CodeHostLauncherUnavailable = "host_launcher_unavailable"
	CodeStartOrderOpen          = "start_order_open"
	CodeStartOrderRefused       = "start_order_refused"
)

const HostNamePattern = `^[A-Za-z0-9][A-Za-z0-9-]{0,62}$`

var hostNameRe = regexp.MustCompile(HostNamePattern)

func ValidHostName(name string) bool { return hostNameRe.MatchString(name) }

type HostProject struct {
	Project   string   `json:"project"`
	ProjectID string   `json:"project_id,omitempty"`
	Agents    []string `json:"agents"`
	Launchers []string `json:"launchers"`
}

type HostHeartbeat struct {
	ClientID      string        `json:"client_id"`
	Name          string        `json:"name"`
	WorkerID      string        `json:"worker_id"`
	Version       string        `json:"version"`
	Accepting     bool          `json:"accepting"`
	OrderProtocol int           `json:"order_protocol"`
	Projects      []HostProject `json:"projects"`
}

type Host struct {
	ClientID      string        `json:"client_id"`
	Name          string        `json:"name"`
	WorkerID      string        `json:"worker_id"`
	Version       string        `json:"version"`
	Accepting     bool          `json:"accepting"`
	OrderProtocol int           `json:"order_protocol"`
	Projects      []HostProject `json:"projects"`
	LastHeartbeat time.Time     `json:"last_heartbeat"`
	Online        bool          `json:"online"`
	Conflict      string        `json:"conflict,omitempty"`
}

const ConflictClientID = "client_id_conflict"

type HostList struct {
	Hosts []Host `json:"hosts"`
}

type HostHeartbeatResult struct {
	Checks []StartCheck `json:"checks,omitempty"`
	Host   Host         `json:"host"`
	Orders []StartOrder `json:"orders"`
}

const (
	StartOrderPending   = "pending"
	StartOrderAccepted  = "accepted"
	StartOrderStarted   = "started"
	StartOrderFailed    = "failed"
	StartOrderCancelled = "cancelled"
	StartOrderExpired   = "expired"
)

const (
	OrderReasonAlreadyClaimed = "already_claimed"
	OrderReasonHostLost       = "host_lost"
	OrderReasonSuperseded     = "superseded"
	OrderReasonRolledBack     = "launch_rolled_back"
	OrderReasonExpired        = "expired"
	OrderReasonCancelled      = "cancelled"
)

func StartOrderFinal(state string) bool {
	switch state {
	case StartOrderStarted, StartOrderFailed, StartOrderCancelled, StartOrderExpired:
		return true
	}
	return false
}

type OrderReason struct {
	Code    string `json:"code"`
	Message string `json:"message,omitempty"`
}

type StartOrder struct {
	Shared            bool               `json:"shared,omitzero"`
	ScheduleAttempt   int                `json:"schedule_attempt,omitzero"`
	ID                string             `json:"id"`
	ProjectID         string             `json:"project_id"`
	TaskID            string             `json:"task_id"`
	TargetClientID    string             `json:"target_client_id"`
	TargetHost        string             `json:"target_host"`
	Agent             string             `json:"agent,omitempty"`
	Launcher          string             `json:"launcher,omitempty"`
	RequesterClientID string             `json:"requester_client_id"`
	State             string             `json:"state"`
	StartMode         string             `json:"start_mode,omitempty"`
	AuthorizationID   string             `json:"authorization_id,omitempty"`
	IntentDedupeKey   string             `json:"intent_dedupe_key,omitempty"`
	HandoffCheck      *HandoffClaimCheck `json:"handoff_check,omitempty"`
	Reason            *OrderReason       `json:"reason,omitempty"`
	Generation        uint64             `json:"generation,omitzero"`
	Window            string             `json:"window,omitempty"`
	CreatedAt         time.Time          `json:"created_at"`
	UpdatedAt         time.Time          `json:"updated_at"`
}

type NewStartOrder struct {
	ScheduleAttempt   int                      `json:"schedule_attempt,omitzero"`
	TaskID            string                   `json:"task_id"`
	Host              string                   `json:"host"`
	Agent             string                   `json:"agent,omitempty"`
	Launcher          string                   `json:"launcher,omitempty"`
	PrerequisiteCheck *PrerequisiteAttestation `json:"prerequisite_check,omitempty"`
	StartMode         string                   `json:"start_mode,omitempty"`
	AuthorizationID   string                   `json:"authorization_id,omitempty"`
	IntentDedupeKey   string                   `json:"intent_dedupe_key,omitempty"`
	HandoffCheck      *HandoffClaimCheck       `json:"handoff_check,omitempty"`
}

type StartOrderFailure struct {
	Code    string `json:"code"`
	Message string `json:"message,omitempty"`
}
