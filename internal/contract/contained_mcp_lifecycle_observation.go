package contract

import "github.com/fxbin/yifold/internal/domain"

// Re-export the single domain-owned closed JSON schema. Add host text redaction
// safety before emission (domain has no dependency on credentials or tools).
type ContainedMCPLifecycleFact = domain.ContainedMCPLifecycleFact
type ContainedMCPLifecycleObservation = domain.ContainedMCPLifecycleObservation

const ContainedMCPLifecycleObservationVersion = domain.ContainedMCPLifecycleObservationVersion
const ContainedMCPLifecycleObservedRunning = domain.ContainedMCPLifecycleObservedRunning
const ContainedMCPLifecycleObservedReaped = domain.ContainedMCPLifecycleObservedReaped
const MaxContainedMCPLifecycleFacts = domain.MaxContainedMCPLifecycleFacts

func ValidContainedMCPLifecycleDigest(value string) bool {
	return domain.ValidContainedMCPLifecycleDigest(value)
}
func ValidatedContainedMCPLifecycleObservation(name string, o *ContainedMCPLifecycleObservation) *ContainedMCPLifecycleObservation {
	if string(Redact([]byte(name))) != name {
		return nil
	}
	checked := o.ValidatedCloneForTool(name)
	if checked == nil {
		return nil
	}
	for _, f := range checked.Facts {
		if string(Redact([]byte(f.Server))) != f.Server {
			return nil
		}
	}
	return checked
}
