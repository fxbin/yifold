//go:build !darwin && !linux

package app

import (
	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type goalDAGProgramApprovalOwnerV1 struct{}

func (*goalDAGProgramApprovalOwnerV1) openBootJournal(string, string, string, config.Config) (*journalsqlite.Journal, *lock.Lock, error) {
	return nil, nil, ErrWorkflowRunControlled
}
