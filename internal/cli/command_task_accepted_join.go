package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
)

type acceptedJoinTaskArgsV1 struct {
	pos    string
	values map[string][]string
}

func (a acceptedJoinTaskArgsV1) get(key string) string {
	l := a.values[key]
	if len(l) == 1 {
		return l[0]
	}
	return ""
}
func parseAcceptedJoinTaskArgsV1(action string, args []string) (acceptedJoinTaskArgsV1, bool) {
	a := acceptedJoinTaskArgsV1{values: map[string][]string{}}
	preview := action == "preview-accepted-join"
	read := action == "read-accepted-join"
	if !preview && !read && action != "create-accepted-join" {
		return a, false
	}
	required := map[string]bool{"--source-workspace": true, "--source-state-dir": true, "--workspace": true, "--state-dir": true, "--json": true}
	if !read {
		required["--config"] = true
	}
	if preview {
		required["--source-launch"] = true
		required["--decision-head"] = true
		required["--accept"] = true
		required["--check"] = true
	} else {
		required["--confirm-digest"] = true
	}
	repeat := map[string]bool{}
	if preview {
		repeat["--accept"] = true
		repeat["--check"] = true
		repeat["--criterion-id"] = true
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") {
			if a.pos != "" || strings.TrimSpace(arg) == "" {
				return a, false
			}
			a.pos = arg
			continue
		}
		name, value, inline := strings.Cut(arg, "=")
		if !required[name] && !repeat[name] || len(a.values[name]) != 0 && !repeat[name] {
			return a, false
		}
		if name == "--json" {
			if inline {
				return a, false
			}
			value = "true"
		} else {
			if !inline {
				if i+1 == len(args) {
					return a, false
				}
				i++
				value = args[i]
			}
			if strings.TrimSpace(value) == "" || strings.HasPrefix(value, "-") {
				return a, false
			}
		}
		a.values[name] = append(a.values[name], value)
	}
	if a.pos == "" {
		return a, false
	}
	for key := range required {
		if len(a.values[key]) == 0 {
			return a, false
		}
	}
	for _, key := range []string{"--source-workspace", "--source-state-dir", "--workspace", "--state-dir"} {
		if !reviewedSkillAbsolutePath(a.get(key)) {
			return a, false
		}
	}
	if !read && !reviewedSkillAbsolutePath(a.get("--config")) {
		return a, false
	}
	return a, true
}

func (command Command) taskAcceptedJoinV1(ctx context.Context, action string, args []string) int {
	label := "task " + action
	a, ok := parseAcceptedJoinTaskArgsV1(action, args)
	if !ok {
		return ExitUsage
	}
	source := app.WorkflowScope{Workspace: a.get("--source-workspace"), StateDir: a.get("--source-state-dir"), Config: config.Defaults()}
	target := app.TaskScope{Workspace: a.get("--workspace"), StateDir: a.get("--state-dir"), Config: config.Defaults()}
	if action != "read-accepted-join" {
		cfg, e := command.loadConfig(target.Workspace, a.get("--config"), config.Overrides{})
		if e != nil {
			return ExitUsage
		}
		target.Config = cfg
	}
	if action == "preview-accepted-join" {
		criteria, e := buildAcceptanceCriteria(a.values["--accept"], a.values["--check"], a.values["--criterion-id"])
		if e != nil || len(criteria) == 0 {
			return ExitUsage
		}
		d, e := command.Service.PreviewAcceptedJoinTaskV1(ctx, source, target, a.get("--source-launch"), a.get("--decision-head"), app.TaskDefinition{Goal: a.pos, Acceptance: a.values["--accept"], Criteria: criteria})
		if e != nil {
			fmt.Fprintln(command.Stderr, label+": original accepted Join Task draft unavailable; no Task or execution authority created")
			return exitFor(e)
		}
		return command.writeJSONOutput(label, d)
	}
	expected := a.get("--confirm-digest")
	d, e := app.ReadAcceptedJoinTaskDraftFileV1(a.pos, expected)
	if e != nil {
		return ExitUsage
	}
	var v app.AcceptedJoinTaskCreateViewV1
	if action == "create-accepted-join" {
		v, e = command.Service.CreateAcceptedJoinTaskV1(ctx, source, target, d, expected)
	} else {
		v, e = command.Service.ReadAcceptedJoinTaskV1(ctx, source, target, d, expected)
	}
	if e != nil {
		fmt.Fprintln(command.Stderr, label+": original Task not confirmed; cold read only the same reviewed TaskID; do not retry or create a new review to cover unknown")
		if v.TaskID != "" {
			if code := command.writeJSONOutput(label, v); code != ExitOK {
				return code
			}
		}
		return exitFor(e)
	}
	return command.writeJSONOutput(label, v)
}
