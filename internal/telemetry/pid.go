package telemetry

import "os"

func processID() int { return os.Getpid() }
