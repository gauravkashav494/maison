//go:build windows

package main

import (
	"encoding/binary"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var procGetExtendedTcpTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

// Where the shop software finds the agent's address (docs/LOCAL-API.md):
// HKEY_LOCAL_MACHINE\SOFTWARE\EcomVision\SyncAgent, value LocalApiUrl. Written in both the
// 64-bit and the 32-bit registry, because Windows shows a 32-bit program (most MS Access) the
// 32-bit one; any program may read it, only an administrator or the service may change it.
const (
	registryParent = `SOFTWARE\EcomVision`
	registryKey    = `SOFTWARE\EcomVision\SyncAgent`
	registryValue  = "LocalApiUrl"
)

var registryViews = []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY}

// publishLocalURL writes the address the shop software calls.
func publishLocalURL(url string) error {
	for _, view := range registryViews {
		key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, registryKey, registry.SET_VALUE|view)
		if err != nil {
			return fmt.Errorf("could not write the agent's address to the registry: %w", err)
		}
		err = key.SetStringValue(registryValue, url)
		key.Close()
		if err != nil {
			return fmt.Errorf("could not write the agent's address to the registry: %w", err)
		}
	}
	return nil
}

// publishedLocalURL is the address in the registry now, "" when there is none.
func publishedLocalURL() string {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, registryKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return ""
	}
	defer key.Close()
	url, _, _ := key.GetStringValue(registryValue)
	return url
}

// unpublishLocalURL removes it, on uninstall.
func unpublishLocalURL() {
	for _, view := range registryViews {
		// DeleteKey has no view of its own: open the parent in this view and delete under it.
		if parent, err := registry.OpenKey(registry.LOCAL_MACHINE, registryParent, registry.ALL_ACCESS|view); err == nil {
			_ = registry.DeleteKey(parent, "SyncAgent")
			parent.Close()
		}
		// The EcomVision key too, when nothing else of ours is under it.
		if root, err := registry.OpenKey(registry.LOCAL_MACHINE, "SOFTWARE", registry.ALL_ACCESS|view); err == nil {
			_ = registry.DeleteKey(root, "EcomVision") // fails, as it should, while it has subkeys
			root.Close()
		}
	}
}

// programOnPort names the program listening on an IPv4 TCP port ("xyz.exe"), or "" when Windows
// doesn't say. It is only used to tell the person what to close.
func programOnPort(port int) string {
	const tcpTableOwnerPIDListener = 3
	var size uint32
	procGetExtendedTcpTable.Call(0, uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, tcpTableOwnerPIDListener, 0)
	if size == 0 {
		return ""
	}
	table := make([]byte, size)
	if result, _, _ := procGetExtendedTcpTable.Call(uintptr(unsafe.Pointer(&table[0])), uintptr(unsafe.Pointer(&size)),
		0, windows.AF_INET, tcpTableOwnerPIDListener, 0); result != 0 || size < 4 {
		return ""
	}

	// MIB_TCPTABLE_OWNER_PID: a row count, then rows of six DWORDs: state, local address, local
	// port (network byte order in its low 16 bits), remote address, remote port, owning process.
	const rowSize = 24
	rows := binary.LittleEndian.Uint32(table[0:4])
	for i := 0; i < int(rows); i++ {
		start := 4 + i*rowSize
		if start+rowSize > len(table) {
			break
		}
		row := table[start : start+rowSize]
		if int(binary.BigEndian.Uint16(row[8:10])) == port {
			return processName(binary.LittleEndian.Uint32(row[20:24]))
		}
	}
	return ""
}

// callerProgram names the program on this PC that opened the connection from remote (the
// request's RemoteAddr, "127.0.0.1:51234" or "[::1]:51234"): "msaccess.exe", or "" when Windows
// doesn't say. Windows lists every TCP connection with the process that owns each end; the
// caller's end is the one whose local address and port are remote's.
func callerProgram(remote string) string {
	host, portText, err := net.SplitHostPort(remote)
	if err != nil {
		return ""
	}
	ip := net.ParseIP(host)
	port, err := strconv.Atoi(portText)
	if ip == nil || err != nil {
		return ""
	}

	const tcpTableOwnerPIDAll = 5
	family, rowSize := uint32(windows.AF_INET), 24
	if ip.To4() == nil {
		family, rowSize = windows.AF_INET6, 56
	}
	var size uint32
	procGetExtendedTcpTable.Call(0, uintptr(unsafe.Pointer(&size)), 0, uintptr(family), tcpTableOwnerPIDAll, 0)
	if size == 0 {
		return ""
	}
	table := make([]byte, size)
	if result, _, _ := procGetExtendedTcpTable.Call(uintptr(unsafe.Pointer(&table[0])), uintptr(unsafe.Pointer(&size)),
		0, uintptr(family), tcpTableOwnerPIDAll, 0); result != 0 || size < 4 {
		return ""
	}

	rows := binary.LittleEndian.Uint32(table[0:4])
	for i := 0; i < int(rows); i++ {
		start := 4 + i*rowSize
		if start+rowSize > len(table) {
			break
		}
		row := table[start : start+rowSize]
		var local net.IP
		var localPort int
		var pid uint32
		if rowSize == 24 {
			// MIB_TCPROW_OWNER_PID: state, local address, local port, remote address, remote
			// port, owning process.
			local = net.IP(row[4:8])
			localPort = int(binary.BigEndian.Uint16(row[8:10]))
			pid = binary.LittleEndian.Uint32(row[20:24])
		} else {
			// MIB_TCP6ROW_OWNER_PID: local address (16 bytes), scope, local port, remote address
			// (16), scope, remote port, state, owning process.
			local = net.IP(row[0:16])
			localPort = int(binary.BigEndian.Uint16(row[20:22]))
			pid = binary.LittleEndian.Uint32(row[52:56])
		}
		if localPort == port && local.Equal(ip) {
			return processName(pid)
		}
	}
	return ""
}

func processName(pid uint32) string {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return fmt.Sprintf("the program with process id %d", pid)
	}
	defer windows.CloseHandle(handle)
	name := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(name))
	if err := windows.QueryFullProcessImageName(handle, 0, &name[0], &size); err != nil {
		return fmt.Sprintf("the program with process id %d", pid)
	}
	return filepath.Base(windows.UTF16ToString(name[:size]))
}
