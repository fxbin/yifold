//go:build !darwin

package app

import "context"

// InspectResidentHostDispatchStatus does not inspect or create state on an unsupported platform.
func (Service) InspectResidentHostDispatchStatus(context.Context, string, string, string) (ResidentHostDispatchStatus, error) {
	return ResidentHostDispatchStatus{}, ErrResidentHostStatusScope
}
