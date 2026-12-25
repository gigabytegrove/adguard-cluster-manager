package platform

import (
	"runtime/debug"
)

// ArmLevel is the GOARM value this binary was built for: 5, 6 or 7.
func ArmLevel() string {
	if b, ok := debug.ReadBuildInfo(); ok {
		for _, s := range b.Settings {
			if s.Key == "GOARM" && s.Value != "" {
				return s.Value[:1]
			}
		}
	}
	return "7"
}
