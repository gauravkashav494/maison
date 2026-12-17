//go:build windows

package main

import (
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The address reaches both the 64-bit and the 32-bit registry, so 32-bit MS Access reads it too,
// and uninstall removes it. Writing HKEY_LOCAL_MACHINE needs an administrator.
func TestTheAgentsAddressIsInBothRegistriesUntilUninstall(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs an administrator")
	}
	if publishedLocalURL() != "" {
		t.Skip("an agent is installed on this PC: not touching its address")
	}
	t.Cleanup(unpublishLocalURL)

	if err := publishLocalURL("http://127.0.0.1:8767/ecom/v1"); err != nil {
		t.Fatal(err)
	}
	for _, view := range registryViews {
		key, err := registry.OpenKey(registry.LOCAL_MACHINE, registryKey, registry.QUERY_VALUE|view)
		if err != nil {
			t.Fatalf("view %x: %v", view, err)
		}
		url, _, err := key.GetStringValue(registryValue)
		key.Close()
		if err != nil || url != "http://127.0.0.1:8767/ecom/v1" {
			t.Fatalf("view %x: %q %v", view, url, err)
		}
	}

	unpublishLocalURL()
	for _, view := range registryViews {
		if key, err := registry.OpenKey(registry.LOCAL_MACHINE, registryKey, registry.QUERY_VALUE|view); err == nil {
			key.Close()
			t.Fatalf("view %x: still there after uninstall", view)
		}
	}
}
