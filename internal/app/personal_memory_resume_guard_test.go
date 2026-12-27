package app

import (
	"encoding/json"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func TestPersonalMemoryContextGenericResumeGuard(t *testing.T) {
	for _, tc := range []struct {
		name, media string
		reject      bool
	}{{"old plain", "text/plain", false}, {"no context", "", false}, {"selected memory", contract.PersonalMemoryContextMediaType, true}} {
		t.Run(tc.name, func(t *testing.T) {
			created := domain.RunCreatedPayload{Task: "synthetic"}
			if tc.media != "" {
				raw, err := json.Marshal(contract.Ref{MediaType: tc.media})
				if err != nil {
					t.Fatal(err)
				}
				created.PriorContextRef = raw
			}
			raw, err := json.Marshal(created)
			if err != nil {
				t.Fatal(err)
			}
			err = rejectPersonalMemoryContextResume([]domain.Event{{Type: domain.EventRunCreated, Payload: raw}})
			if (err != nil) != tc.reject {
				t.Fatalf("media=%q err=%v", tc.media, err)
			}
		})
	}
}
