// Package modules tells the versions of the libraries in this program
package modules

import "runtime/debug"

// Version of a DevLab RWA library, for example rwa-inspect
func Version(name string) string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, d := range info.Deps {
			if d.Path == "github.com/devlab-rwa/"+name {
				return d.Version
			}
		}
	}
	return "unknown"
}
