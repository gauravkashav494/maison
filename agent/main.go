// EcomVision sync agent: installed once on the shop PC that runs the billing software, which
// calls the agent there (docs/LOCAL-API.md); the agent syncs it with EcomVision.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// publicKeyBase64 is set at build time by build.sh.
var publicKeyBase64 string

type settings struct {
	// EcomVision, from the setup code. The shop software calls the agent itself, at its fixed
	// address (localserver.go), so it needs no key or address of its own. A local_port written
	// by agents 1.4.3 to 1.4.5 is ignored: the address no longer changes.
	APIURL string `json:"api_url"`
	Token  string `json:"token"`
}

func loadSettings(dir string) (*settings, error) {
	data, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		return nil, err
	}
	var loaded settings
	return &loaded, json.Unmarshal(data, &loaded)
}

// runOnce is what the worker does: one sync, then exit.
func runOnce() int {
	executable, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitSyncFailed
	}
	dir := filepath.Dir(executable)

	config, err := loadSettings(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "settings:", err)
		return exitSyncFailed
	}
	version, _ := sha256File(executable)
	engine := &Engine{
		API:       NewAPI(config.APIURL, config.Token),
		StatePath: filepath.Join(dir, "state.json"),
		Version:   version,
		LocalURL:  localURL(),
		Release:   releaseVersion,
		Build:     currentArch(),
	}

	if err := engine.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return exitSyncFailed
	}
	return 0
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "once" {
		os.Exit(runOnce())
	}
	if err := platformMain(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}
