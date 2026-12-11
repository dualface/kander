package config

import (
	"reflect"
	"testing"
)

func TestNonZeroAgentsFiltersEmptyHostSettings(t *testing.T) {
	tests := []struct {
		name string
		in   map[string]AgentHostSettings
		want map[string]AgentHostSettings
	}{
		{name: "nil map", in: nil, want: map[string]AgentHostSettings{}},
		{name: "empty map", in: map[string]AgentHostSettings{}, want: map[string]AgentHostSettings{}},
		{
			name: "only zero entries",
			in:   map[string]AgentHostSettings{"a": {}, "b": {}},
			want: map[string]AgentHostSettings{},
		},
		{
			name: "mixed zero and non-zero entries",
			in: map[string]AgentHostSettings{
				"empty":  {},
				"claude": {ExecutorCodeMode: true},
				"policy": {ConfigDir: "~/codex"},
			},
			want: map[string]AgentHostSettings{
				"claude": {ExecutorCodeMode: true},
				"policy": {ConfigDir: "~/codex"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var before map[string]AgentHostSettings
			if tt.in != nil {
				before = make(map[string]AgentHostSettings, len(tt.in))
				for k, v := range tt.in {
					before[k] = v
				}
			}
			got := nonZeroAgents(tt.in)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("nonZeroAgents() = %#v, want %#v", got, tt.want)
			}
			if !reflect.DeepEqual(tt.in, before) {
				t.Fatalf("input was modified: %#v, want %#v", tt.in, before)
			}
			if tt.in != nil {
				got["new"] = AgentHostSettings{ConfigDir: "/x"}
				if _, ok := tt.in["new"]; ok {
					t.Fatal("result aliases the input map")
				}
			}
		})
	}
}
