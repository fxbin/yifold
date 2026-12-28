//go:build !darwin && !linux

package app

import "os"

func builderJoinProgressHistoricalInfoV1(info os.FileInfo) bool { return false }
