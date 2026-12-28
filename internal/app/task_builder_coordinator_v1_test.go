package app

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestTaskBuilderCoordinatorV1Boundaries(t *testing.T) {
	c := []contract.AcceptanceCriterion{{ID: "inventory", Statement: "Compare both inventories", Required: true, Checks: []string{"inventory-audit"}}}
	raw, e := taskCoordinatorIntentV1("Read exact selected goal", c)
	if e != nil || !strings.Contains(raw, `"goal":"Read exact selected goal"`) || !strings.Contains(raw, `"checks":["inventory-audit"]`) {
		t.Fatal(raw, e)
	}
	for _, bad := range []string{"", "space ", "bad\x00", "bad\u202e", "bad\u2028", strings.Repeat("x", 2049)} {
		if _, e = taskCoordinatorIntentV1(bad, c); e == nil {
			t.Fatal("unsafe goal accepted")
		}
	}
	for _, bad := range []string{"bad\t", "bad\u202e"} {
		cp := append([]contract.AcceptanceCriterion(nil), c...)
		cp[0].Statement = bad
		if _, e = taskCoordinatorIntentV1("Goal", cp); e == nil {
			t.Fatal("unsafe criterion accepted")
		}
	}
	d := workflow.BuilderDraft{Nodes: []workflow.BuilderNode{{ID: "a", Kind: "analyse", Goal: "First"}, {ID: "b", Kind: "analyse", Goal: "Second"}, {ID: "j", Kind: "summarize", DependsOn: []string{"a", "b"}}, {ID: "h", Kind: "human", DependsOn: []string{"j"}}}}
	if !taskCoordinatorGraphV1(d) {
		t.Fatal("valid existing B95 graph refused")
	}
	d.Nodes[1].Goal = d.Nodes[0].Goal
	if taskCoordinatorGraphV1(d) {
		t.Fatal("identical root accepted")
	}
}

type taskCoordinatorTestTransportV1 func(*http.Request) (*http.Response, error)

func (f taskCoordinatorTestTransportV1) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}
func TestTaskBuilderCoordinatorV1BorrowedWireRoot(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "sends")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	info, e := os.Lstat(dir)
	if e != nil {
		t.Fatal(e)
	}
	calls := 0
	guard := func(context.Context) error {
		now, e := os.Lstat(dir)
		if e != nil || !os.SameFile(info, now) {
			return ErrTaskConflict
		}
		return nil
	}
	transport := modelSendTransport{stateDir: filepath.Join(parent, "forbidden-fallback"), protocol: "chat_completions", pinnedRoot: root, guard: guard, next: taskCoordinatorTestTransportV1(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("synthetic"))}, nil
	})}
	request := func(id domain.AttemptID, attempt bool) *http.Request {
		ctx := t.Context()
		if attempt {
			ctx = ports.WithModelAttempt(ctx, ports.ModelAttempt{ID: id, RemainingOutput: 17})
		}
		req, e := http.NewRequestWithContext(ctx, http.MethodPost, "https://synthetic.invalid", strings.NewReader(`{"fixture":true}`))
		if e != nil {
			t.Fatal(e)
		}
		return req
	}
	id := domain.NewAttemptID()
	resp, e := transport.RoundTrip(request(id, true))
	if e != nil || resp == nil || calls != 1 {
		t.Fatal(e, calls)
	}
	resp.Body.Close()
	for _, suffix := range []string{"intent", "http"} {
		if _, e = root.Lstat(taskCoordinatorRecordNameV1(id, suffix)); e != nil {
			t.Fatal("borrowed root incorrectly closed or receipt unavailable", e)
		}
	}
	if _, e = transport.RoundTrip(request(domain.NewAttemptID(), false)); e == nil || calls != 1 {
		t.Fatal("borrowed root accepted fresh implicit attempt")
	}
	moved := filepath.Join(parent, "original-moved")
	if e = os.Rename(dir, moved); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	other := domain.NewAttemptID()
	if _, e = transport.RoundTrip(request(other, true)); e == nil || calls != 1 {
		t.Fatal("renamed physical root revived or sent", e, calls)
	}
	if _, e = root.Lstat(taskCoordinatorRecordNameV1(other, "intent")); !os.IsNotExist(e) {
		t.Fatal("stale original was written", e)
	}
	entries, e := os.ReadDir(dir)
	if e != nil || len(entries) != 0 {
		t.Fatal("replacement root written", entries, e)
	}
	if _, e = os.Lstat(transport.stateDir); !os.IsNotExist(e) {
		t.Fatal("absolute fallback used", e)
	}
}

type taskCoordinatorTestProviderV1 func(context.Context, ports.ModelRequest, func(ports.ModelEvent) error) error

func (f taskCoordinatorTestProviderV1) Stream(ctx context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	return f(ctx, r, emit)
}

func TestTaskBuilderCoordinatorV1ActualUsageBoundary(t *testing.T) {
	valid := ports.Usage{PromptTokens: 5, CompletionTokens: 3, TotalTokens: 8}
	for _, tc := range []struct {
		name  string
		usage []ports.Usage
		ok    bool
	}{
		{"one", []ports.Usage{valid}, true},
		{"missing", nil, false},
		{"duplicate", []ports.Usage{valid, valid}, false},
		{"over_prompt", []ports.Usage{{PromptTokens: 9, CompletionTokens: 1, TotalTokens: 10}}, false},
		{"over_output", []ports.Usage{{PromptTokens: 3, CompletionTokens: 5, TotalTokens: 8}}, false},
		{"wrong_total", []ports.Usage{{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 99}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := domain.NewAttemptID()
			r := TaskBuilderCoordinatorReviewV1{AttemptID: id, Model: "reviewed", Instructions: "Fixed", Intent: "Selected", Budget: TaskBuilderCoordinatorBudgetV1{MaxRequests: 1, MaxInputTokens: 10, MaxPromptTokens: 8, MaxOutputTokens: 4}}
			ctx := ports.WithModelAttempt(t.Context(), ports.ModelAttempt{ID: id, RemainingOutput: 4})
			calls := 0
			p := &taskCoordinatorProviderV1{review: r, guard: func(context.Context) error { return nil }, next: taskCoordinatorTestProviderV1(func(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
				calls++
				if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: "bounded"}); e != nil {
					return e
				}
				for _, u := range tc.usage {
					copy := u
					if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &copy}); e != nil {
						return e
					}
				}
				return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
			})}
			drafter := providerBuilderDrafter{provider: p, model: r.Model, instructions: r.Instructions}
			out, e := drafter.DraftWorkflow(ctx, r.Intent)
			if (e == nil) != tc.ok || tc.ok && string(out) != "bounded" || calls != 1 {
				t.Fatal("incorrect observed usage outcome", e, calls)
			}
			if _, e = drafter.DraftWorkflow(ctx, r.Intent); e == nil || calls != 1 {
				t.Fatal("same provider attempt repeated after outcome", e, calls)
			}
		})
	}
}

// 已识别凭据式名称/URL 不得通过新审阅的摘要生成。只使用虚构字符串。
func TestTaskBuilderCoordinatorV1ReviewSourceCredentialBoundary(t *testing.T) {
	safe := TaskBuilderCoordinatorReviewV1{Mode: taskCoordinatorModeV1, Preset: "named-local", Destination: "https://fixture.invalid/v1", Model: "fixture-model"}
	if digest, e := taskCoordinatorReviewDigestV1(safe); e != nil || digest == "" {
		t.Fatal("ordinary selected source rejected", e)
	}
	for _, change := range []func(*TaskBuilderCoordinatorReviewV1){
		func(v *TaskBuilderCoordinatorReviewV1) { v.Preset = "sk-abcdefghijklmnop" },
		func(v *TaskBuilderCoordinatorReviewV1) { v.Model = "sk-abcdefghijklmnop" },
		func(v *TaskBuilderCoordinatorReviewV1) {
			v.Destination = "https://fixture.invalid/v1/sk-abcdefghijklmnop"
		},
	} {
		v := safe
		change(&v)
		if taskCoordinatorTextV1(v.Preset) && taskCoordinatorTextV1(v.Model) && taskCoordinatorTextV1(v.Destination) {
			t.Fatal("broken synthetic recognized redaction fixture")
		}
		if digest, e := taskCoordinatorReviewDigestV1(v); e == nil || digest != "" {
			t.Fatal("recognized secret-shaped source entered reviewed DTO fingerprint")
		}
	}
}

func TestTaskBuilderCoordinatorV1EncodedDestinationBoundary(t *testing.T) {
	safe := TaskBuilderCoordinatorReviewV1{Mode: taskCoordinatorModeV1, Preset: "named-local", Destination: "https://synthetic.invalid/v1", Model: "fixture-model"}
	for _, normal := range []string{"https://synthetic.invalid", "https://synthetic.invalid/v1/"} {
		v := safe
		v.Destination = normal
		if digest, e := taskCoordinatorReviewDigestV1(v); e != nil || digest == "" {
			t.Fatal("normal HTTPS source refused", e)
		}
	}
	for _, tc := range []struct{ name, url string }{
		{"encoded", "https://synthetic.invalid/sk%2Dabcdefghijklmnop"},
		{"double_encoded", "https://synthetic.invalid/sk%252Dabcdefghijklmnop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := safe
			v.Destination = tc.url
			if !taskCoordinatorTextV1(v.Destination) {
				t.Fatal("invalid synthetic control: raw guard unexpectedly detects")
			}
			if digest, e := taskCoordinatorReviewDigestV1(v); e == nil || digest != "" {
				t.Fatal("encoded credential-shaped destination accepted")
			}
		})
	}
}
