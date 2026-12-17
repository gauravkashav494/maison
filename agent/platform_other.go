//go:build !windows

package main

import "errors"

// programOnPort names the program on a port; only Windows can say.
func programOnPort(int) string { return "" }

// publishLocalURL tells the shop software the agent's address; the registry is Windows only.
func publishLocalURL(string) error { return nil }

func platformMain(args []string) error {
	return errors.New("the agent only installs on Windows")
}

// callerProgram names the program behind a local connection; only Windows can say.
func callerProgram(string) string { return "" }
