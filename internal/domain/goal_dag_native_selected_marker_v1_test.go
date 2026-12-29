package domain

import (
	"encoding/json"
	"testing"
)

func TestNativeSelectedRawMarkerB328(t *testing.T) {
	route := GoalDAGPermissionRouteFieldV1
	admission := GoalDAGPermissionAdmissionFieldV1
	wrap := func(field, value string) string { return `{"` + field + `":` + value + `}` }
	cases := []struct {
		name string
		raw  []string
		want bool
	}{
		{"created_route", []string{wrap(route, `{"native_selected_scope":{}}`), "{}"}, true},
		{"started_admission", []string{"{}", wrap(admission, `{"native_selected_scope":null}`)}, true},
		{"misplaced_admission_first", []string{wrap(admission, `{"native_selected_scope":false}`)}, true},
		{"misplaced_route_second", []string{"{}", wrap(route, `{"native_selected_scope":[]}`)}, true},
		{"alias", []string{`{"GoalDagPermissionRouteV1":{"NATIVESELECTEDSCOPE":null}}`}, true},
		{"escaped_alias", []string{`{"goal_dag_permission_route_v1":{"native_selected_scop\u0065":1}}`}, true},
		{"duplicate_inner", []string{wrap(route, `{"native_selected_scope":null,"native_selected_scope":{}}`)}, true},
		{"duplicate_outer", []string{`{"` + route + `":{"native_selected_scope":null},"` + route + `":{}}`}, true},
		{"second_outer_alias", []string{`{"` + route + `":{},"GOALDAGPERMISSIONROUTEV1":{"native_selected_scope":"bad"}}`}, true},
		{"truncated_after_marker", []string{`{"` + route + `":{"native_selected_scope":`}, true},
		{"truncated_after_marker_second", []string{"{}", `{"` + admission + `":{"native_selected_scope"`}, true},
		{"invalid_nested_value", []string{`{"` + route + `":{"native_selected_scope":INVALID}}`}, true},
		{"ordinary_empty", nil, false},
		{"ordinary", []string{`{"task_ref":{},"config_ref":{}}`, `{"invocation":"run"}`}, false},
		{"historical_scope_route", []string{wrap(route, `{"mode":"smart","execution":"scoped_patch"}`), wrap(admission, `{"mode":"smart","execution":"scoped_patch"}`)}, false},
		{"shared_output_only", []string{`{"goal_dag_shared_output_route_v1":{"native_selected_shared_output":{}}}`, `{"goal_dag_shared_output_admission_v1":{}}`}, false},
		{"empty_reserved", []string{wrap(route, `{}`), wrap(admission, `null`)}, false},
		{"unrelated_top_level", []string{`{"native_selected_scope":{}}`}, false},
		{"unrelated_nested", []string{`{"other":{"native_selected_scope":{}}}`}, false},
		{"reserved_array", []string{wrap(route, `[{"native_selected_scope":{}}]`)}, false},
		{"bad_before_marker", []string{`{`}, false},
		{"third_coordinate_ignored", []string{"{}", "{}", wrap(route, `{"native_selected_scope":{}}`)}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			events := make([]Event, len(c.raw))
			for i, raw := range c.raw {
				events[i].Payload = json.RawMessage(raw)
			}
			if got := HasRawGoalDAGNativeSelectedScopeMarkerV1(events); got != c.want {
				t.Fatalf("negative marker=%v want %v", got, c.want)
			}
		})
	}
}
