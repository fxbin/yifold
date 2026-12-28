//go:build !darwin && !linux

package app

import (
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"os"
)

func builderParallelPhysicalIdentityV1(os.FileInfo) (string, error) { return "", workflow.ErrConflict }
