package api

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestServerHookRoutesAndDTOs(t *testing.T) {
	if ServerHooksRoute != "/api/v1/server/hooks" ||
		ServerHookDeliveriesRoute != "/api/v1/server/hooks/deliveries" ||
		ServerHookRetryRoute != "/api/v1/server/hooks/retry" ||
		ServerHookReloadRoute != "/api/v1/server/hooks/reload" {
		t.Fatalf("unexpected server hook route constants: %q %q %q %q",
			ServerHooksRoute, ServerHookDeliveriesRoute, ServerHookRetryRoute, ServerHookReloadRoute)
	}

	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	list := ServerHookList{
		HeadSeq: 42,
		Epoch:   "ep-1",
		Hooks: []ServerHookSummary{{
			Name:           "notify-slack",
			DisplayName:    "Notify Slack",
			Path:           "/data/hooks/notify-slack.json",
			Mode:           "webhook",
			Enabled:        true,
			Active:         true,
			Events:         []string{EventTypeTaskMoved},
			Projects:       []string{"kander"},
			Concurrency:    2,
			MaxHop:         4,
			IgnoreSelf:     true,
			Epoch:          "ep-1",
			LastSeq:        40,
			Lag:            2,
			ResetCount:     1,
			LastResetAt:    now,
			PendingCount:   1,
			RetryWaitCount: 2,
			DeadCount:      3,
		}},
	}
	roundTripJSON(t, list)

	page := ServerHookDeliveryPage{
		HasMore:      true,
		NextBeforeID: 99,
		Deliveries: []ServerHookDelivery{{
			ID:             100,
			ServerKey:      "local",
			HookName:       "notify-slack",
			EventID:        "ep-1:40",
			Seq:            40,
			EventType:      EventTypeTaskMoved,
			ProjectID:      "p-1",
			Status:         "retry_wait",
			Attempts:       2,
			MaxAttempts:    5,
			NextAttemptAt:  now.Add(time.Minute),
			LastStatusCode: 503,
			LastError:      "upstream unavailable",
			CreatedAt:      now,
			UpdatedAt:      now,
		}},
	}
	roundTripJSON(t, page)

	roundTripJSON(t, ServerHookRetryRequest{
		DeliveryIDs: []int64{100, 101},
		HookName:    "notify-slack",
		Dead:        true,
	})
	roundTripJSON(t, ServerHookRetryResult{
		Requeued:    2,
		DeliveryIDs: []int64{100, 101},
	})
	roundTripJSON(t, ServerHookReloadResult{
		Loaded: 1,
		Failed: 0,
		Hooks:  list.Hooks,
	})
}

func TestServerHookDTOsContainNoSecretFields(t *testing.T) {
	types := []reflect.Type{
		reflect.TypeFor[ServerHookSummary](),
		reflect.TypeFor[ServerHookList](),
		reflect.TypeFor[ServerHookDelivery](),
		reflect.TypeFor[ServerHookDeliveryPage](),
		reflect.TypeFor[ServerHookRetryRequest](),
		reflect.TypeFor[ServerHookRetryResult](),
		reflect.TypeFor[ServerHookReloadResult](),
	}
	forbidden := []string{"secret", "token", "password", "signature", "header", "env", "authorization"}
	for _, typ := range types {
		for i := range typ.NumField() {
			field := typ.Field(i)
			name := strings.ToLower(field.Name)
			tag := strings.ToLower(field.Tag.Get("json"))
			for _, bad := range forbidden {
				if strings.Contains(name, bad) || strings.Contains(tag, bad) {
					t.Errorf("%s.%s (json:%q) must not expose secret-bearing fields", typ.Name(), field.Name, tag)
				}
			}
		}
	}
}

func roundTripJSON[T any](t *testing.T, value T) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %T: %v", value, err)
	}
	var got T
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal %T: %v", value, err)
	}
	if !reflect.DeepEqual(got, value) {
		t.Fatalf("round-trip %T mismatch:\ngot:  %+v\nwant: %+v", value, got, value)
	}
}
