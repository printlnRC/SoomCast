// Shared data types and address normalization for the SoomCast package.
package main

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// Target contains the connection details and selection state for a machine.
type Target struct {
	ID       uint64
	Name     string
	Addr     string
	User     string
	Password string
	KeyPath  string
	Selected bool
}

// CommandResult contains the output and status of a command run on a target.
type CommandResult struct {
	TargetID   uint64
	TargetName string
	Addr       string
	Stdout     string
	Stderr     string
	ExitCode   int
	Err        error
}

// FileWriteResult contains the outcome of writing a file to a target.
type FileWriteResult struct {
	TargetID   uint64
	TargetName string
	Addr       string
	Path       string
	Err        error
}

// ServerMetrics contains point-in-time system metrics and optional Docker status.
type ServerMetrics struct {
	TargetID        uint64
	TargetName      string
	Addr            string
	CPUPercent      float64
	MemoryPercent   float64
	MemoryUsedKB    uint64
	MemoryTotalKB   uint64
	DiskPercent     float64
	DiskUsedKB      uint64
	DiskTotalKB     uint64
	DockerTotal     uint64
	DockerRunning   uint64
	DockerCollected bool
	DockerErr       error
	CollectedAt     time.Time
	Err             error
}

func normalizeAddress(address string) (string, error) {
	address = strings.TrimSpace(address)
	if address == "" {
		return "", fmt.Errorf("l'adresse est obligatoire")
	}

	host, port, err := net.SplitHostPort(address)
	if err == nil {
		if host == "" {
			return "", fmt.Errorf("l'adresse doit contenir un hôte")
		}
		portNumber, parseErr := strconv.Atoi(port)
		if parseErr != nil || portNumber < 1 || portNumber > 65535 {
			return "", fmt.Errorf("port invalide %q", port)
		}
		return net.JoinHostPort(host, strconv.Itoa(portNumber)), nil
	}

	if strings.HasPrefix(address, "[") && strings.HasSuffix(address, "]") {
		host = strings.TrimSuffix(strings.TrimPrefix(address, "["), "]")
		if net.ParseIP(host) == nil {
			return "", fmt.Errorf("adresse IPv6 invalide %q", address)
		}
		return net.JoinHostPort(host, "22"), nil
	}
	if net.ParseIP(address) != nil {
		return net.JoinHostPort(address, "22"), nil
	}
	if strings.Contains(address, ":") {
		return "", fmt.Errorf("adresse ou port invalide %q", address)
	}

	return net.JoinHostPort(address, "22"), nil
}
