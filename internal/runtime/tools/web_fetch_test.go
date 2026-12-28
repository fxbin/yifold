package tools

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/contract"
)

// 同一用例先运行旧生产源，仅访问隔离回环地址。
func TestWebFetchRejectsPrivateHTTPWithoutContact(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("synthetic private fixture"))
	}))
	defer server.Close()
	result := (WebFetch{}).Execute(t.Context(), json.RawMessage(`{"url":"`+server.URL+`"}`))
	if result.OK || hits.Load() != 0 {
		t.Fatalf("private HTTP executed: hits=%d ok=%t", hits.Load(), result.OK)
	}
}

func TestWebFetchRejectsNonHTTP(t *testing.T) {
	for _, raw := range []string{
		`{"url":"file:///etc/passwd"}`, `{"url":""}`, `{"url":"http://public.example/path"}`,
		`{"url":"https://127.0.0.1/path"}`, `{"url":"https://10.0.0.1/path"}`,
		`{"url":"https://169.254.169.254/latest"}`, `{"url":"https://[::1]/"}`,
		`{"url":"https://localhost/"}`, `{"url":"https://private@public.example/"}`,
		`{"url":"https://public.example:443/"}`, `{"url":"https://public.example/?key=fixture"}`,
		`{"url":"https://public.example/#fragment"}`, `{"url":"https://public.example/%73ecret"}`,
		`{"url":"https://public.example/sk-123456789012345678"}`,
		`{"url":"https://public.example/","url":"https://public.example/"}`, `{"URL":"https://public.example/"}`,
		`{"url":"https://public.example/","headers":{}}`, `{"url":null}`, `[]`, `null`, `{"url":"https://public.example/"}{}`,
	} {
		calls := 0
		result := executePublicWebFetch(t.Context(), json.RawMessage(raw), func(context.Context, string) ([]byte, error) {
			calls++
			return []byte("unexpected"), nil
		})
		if _, valid := WebFetchApprovalTarget(json.RawMessage(raw)); calls != 0 || result.OK || valid || len(result.Data) != 0 {
			t.Fatal("invalid public read reached reader")
		}
	}
}

func TestWebFetchBoundedDecodedText(t *testing.T) {
	q := json.RawMessage(`{"url":"https://public.example/help"}`)
	if address, valid := WebFetchApprovalTarget(q); !valid || address != "https://public.example/help" {
		t.Fatal("valid pure address rejected")
	}
	for _, n := range []int{WebFetchMaxBytes + 1, 1} {
		calls := 0
		result := executePublicWebFetch(t.Context(), q, func(_ context.Context, address string) ([]byte, error) {
			if address != "https://public.example/help" {
				t.Fatal("address changed")
			}
			calls++
			if n == 1 {
				return []byte{0xff}, nil
			}
			return []byte(strings.Repeat("a", n)), nil
		})
		if calls != 1 || result.OK || len(result.Data) != 0 {
			t.Fatal("invalid decoded text accepted")
		}
	}
	const secret = "sk-123456789012345678"
	body := []byte("Bearer fixturetoken12345\n" + secret + "\n" + strings.Repeat("一", 2000))
	calls := 0
	result := executePublicWebFetch(t.Context(), q, func(_ context.Context, address string) ([]byte, error) {
		calls++
		return body, nil
	})
	var data WebFetchResult
	if calls != 1 || !result.OK || !result.Truncated || json.Unmarshal(result.Data, &data) != nil ||
		data.URL != "https://public.example/help" || data.Status != 200 || data.Bytes != len(body) ||
		result.Bytes != int64(len(body)) || !data.Truncated || !utf8.ValidString(data.Preview) ||
		len(data.Preview) > WebFetchPreviewBytes || !strings.HasSuffix(data.Preview, "…") ||
		strings.Contains(data.Preview, secret) || strings.Contains(data.Preview, "fixturetoken12345") {
		t.Fatal("incorrect bounded/redacted public text projection")
	}
	result = executePublicWebFetch(t.Context(), q, func(context.Context, string) ([]byte, error) {
		return nil, errors.New("private synthetic internal URL")
	})
	if result.OK || strings.Contains(result.Preview, "private synthetic") || len(result.Data) != 0 {
		t.Fatal("raw read failure exposed")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result = executePublicWebFetch(ctx, q, func(context.Context, string) ([]byte, error) {
		t.Fatal("cancelled read started")
		return nil, nil
	})
	if result.OK || result.Code != "cancelled" {
		t.Fatal("cancellation misrepresented")
	}
}

func TestWebFetchSideEffectProcess(t *testing.T) {
	if got := (WebFetch{}).SideEffect(); got != contract.SideEffectProcess {
		t.Fatalf("side effect = %q", got)
	}
}

// 真实短值路径不能依赖现有长凭据正则，必须在建连前拒绝。
func TestWebFetchRejectsCredentialAssignmentPaths(t *testing.T) {
	for _, suffix := range []string{"password=hunter2", "api_key=abc", "token:xyz"} {
		t.Run(suffix, func(t *testing.T) {
			raw, _ := json.Marshal(map[string]string{"url": "https://public.example/" + suffix})
			address, valid := WebFetchApprovalTarget(raw)
			calls := 0
			result := executePublicWebFetch(t.Context(), raw, func(context.Context, string) ([]byte, error) {
				calls++
				return []byte("synthetic reader"), nil
			})
			if valid || address != "" || result.OK || calls != 0 || strings.Contains(result.Preview, suffix) || len(result.Data) != 0 {
				t.Fatalf("short assignment reached approval or reader: valid=%t calls=%d ok=%t", valid, calls, result.OK)
			}
		})
	}
}
