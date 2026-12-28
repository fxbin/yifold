package cli

import "testing"

func TestBuilderFiniteAutoJoinCLIExactConsentV1(t *testing.T) {
	preview := []string{"draft", "--revision", "1", "--preset", "local", "--launch-id", "launch", "--workspace", "/tmp/fixture-work", "--state-dir", "/tmp/fixture-state", "--config", "/tmp/fixture-config", "--json"}
	start := []string{"/tmp/fixture-review.json", "--confirm-digest", "sha256:fake-test", "--allow-original-root-answers", "--workspace", "/tmp/fixture-work", "--state-dir", "/tmp/fixture-state", "--config", "/tmp/fixture-config", "--json"}
	for _, tc := range []struct {
		action string
		args   []string
	}{{builderAutoJoinPreviewV1, preview}, {builderAutoJoinStartV1, start}} {
		if _, ok := parseBuilderAutoJoinArgsV1(tc.action, tc.args); !ok {
			t.Fatal("exact shape rejected", tc.action)
		}
	}
	noConsent := append(append([]string{}, start[:3]...), start[4:]...)
	for _, tc := range []struct {
		action string
		args   []string
	}{{builderAutoJoinStartV1, noConsent}, {builderAutoJoinStartV1, append(append([]string{}, start...), "--allow-original-root-answers")}, {builderAutoJoinStartV1, append(append([]string{}, start...), "--confirm-digest", "other")}, {builderAutoJoinPreviewV1, append(append([]string{}, preview...), "--allow-original-root-answers")}, {builderAutoJoinPreviewV1, append(append([]string{}, preview...), "--json")}, {builderAutoJoinStartV1, append(append([]string{}, start...), "--renew")}, {builderAutoJoinPreviewV1, append(append([]string{}, preview...), "--revision", "2")}} {
		if _, ok := parseBuilderAutoJoinArgsV1(tc.action, tc.args); ok {
			t.Fatal("wrong input accepted", tc.action, tc.args)
		}
	}
}
