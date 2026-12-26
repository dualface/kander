package hookcmd

import (
	"fmt"
	"io"
	"reflect"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
)

func HookTestSchemaDocument() (command.SchemaDocument, error) {
	return command.BuildSchema("hook test", reflect.TypeFor[api.Event](), map[string]command.SchemaFieldMeta{
		"group_id":     {Description: "Task group ID associated with the event."},
		"seq":          {Description: "Monotonic server event sequence number."},
		"kind":         {Description: "Legacy event kind identifier."},
		"task_id":      {Description: "Task ID associated with the event."},
		"state":        {Description: "Current task or resource state after the event."},
		"revision":     {Description: "Card or resource revision after the event."},
		"generation":   {Description: "Claim generation associated with the event."},
		"request_id":   {Description: "Collaboration request ID associated with the event."},
		"order_id":     {Description: "Host start order ID associated with the event."},
		"at":           {Description: "RFC 3339 timestamp when the event occurred; defaults to current UTC time."},
		"event_id":     {Description: "Unique event identifier; defaults to test:0 when omitted."},
		"type":         {Description: "Typed event name (for example task.moved, review.closed, request.created)."},
		"project_id":   {Description: "Derived project ID of the event."},
		"project_name": {Description: "Human-readable project name of the event."},
		"subject_kind": {Description: "Kind of the primary subject (for example task, group, request, order)."},
		"subject_id":   {Description: "Identifier of the primary subject."},
		"prev_state":   {Description: "Previous task state before a transition event."},
		"actor":        {Description: "Principal or agent that triggered the event."},
		"source":       {Description: "Event origin identifier; set to hook-test when firing or omitted."},
		"hop":          {Description: "Event relay hop counter (reset to 0 when firing)."},
		"data":         {Description: "Arbitrary event-specific JSON payload."},
	})
}

func printHookTestSchema(out io.Writer) int {
	doc, err := HookTestSchemaDocument()
	if err != nil {
		return command.Fail(err)
	}
	if command.JSON() {
		return command.Result(doc)
	}
	fmt.Fprint(out, command.RenderSchemaText(doc))
	return 0
}
